# ryde-service

Backend service for the Ryde ride-hailing app. Go + [Gin](https://gin-gonic.com) + PostgreSQL ([pgx v5](https://github.com/jackc/pgx)).

## Run locally

Requires Go 1.27+ and Docker.

```powershell
docker compose up -d                 # PostgreSQL on :5432, applies ./migrations on first start
go run ./cmd/ryde-service            # http://localhost:8080, reads .env from the working directory
```

Settings come from environment variables. For local runs the service first loads `.env` from the
working directory (the repo root for `go run`) with `godotenv`, the Go counterpart of `application.yml`:

- Create it once from `.env.example` and fill in the two secrets. It is git-ignored; never commit it.
  This writes random secrets without printing them:
  ```powershell
  $r = [Security.Cryptography.RandomNumberGenerator]::Create()
  $j = New-Object byte[] 48; $r.GetBytes($j); $k = New-Object byte[] 32; $r.GetBytes($k)
  (Get-Content .env.example) -replace '^JWT_SECRET=$', "JWT_SECRET=$([Convert]::ToBase64String($j))" `
    -replace '^DATA_ENCRYPTION_KEY=$', "DATA_ENCRYPTION_KEY=$([Convert]::ToBase64String($k))" | Set-Content .env
  ```
- A variable already set in the environment always wins over the file, even when it is set to an
  empty string (and an empty required value then fails at startup).
- No file is fine: deployments set real variables. The log line `loaded settings file` shows when one was read.
- **Production must set `GIN_MODE=release`** as a real variable. Then `.env` is never read, so a stray file next
  to the binary cannot supply secrets; if one is there, the log warns `settings file ignored in release mode`.
- Values that contain `$` must be single-quoted in `.env`, or godotenv expands `$NAME` inside them.
- A syntax error in `.env` stops startup with the file path only; the parser's message is dropped
  because it can quote values.

| Env var               | Default | Notes                                                                                                                               |
| --------------------- | ------- | ----------------------------------------------------------------------------------------------------------------------------------- |
| `DATABASE_URL`        | —       | Required                                                                                                                            |
| `JWT_SECRET`          | —       | Required, 32+ characters; HMAC key of all tokens                                                                                    |
| `DATA_ENCRYPTION_KEY` | —       | Required, base64 of 32 bytes; AES-256-GCM key of `totp_secret`, `licence_number`. Rotating it invalidates every authenticator setup |
| `GOOGLE_MAPS_API_KEY` | —       | Required; Google Routes API key for booking routes. Sent in a header, never logged                                                  |
| `PORT`                | `8080`  |                                                                                                                                     |
| `GIN_MODE`            | `debug` | `debug`, `release` or `test`                                                                                                        |

Try it (Windows PowerShell: `curl` is an alias there, so use `Invoke-RestMethod`):

```powershell
Invoke-RestMethod http://localhost:8080/health

$api = "http://localhost:8080/api/v1/passenger/auth"   # drivers: /api/v1/driver/auth

# 1. Register -> setup token
$r = Invoke-RestMethod -Method Post "$api/register" -ContentType "application/json" `
  -Body '{"email":"budi@example.com","phone":"0812-3456-789","full_name":"Budi","password":"S3cure-pass!x","consent_version":"2026-12"}'
$setup = @{ Authorization = "Bearer $($r.setup_token)" }

# 2. Start authenticator setup: add $s.secret (or open $s.otpauth_uri) in Google Authenticator
$s = Invoke-RestMethod -Method Post "$api/totp/setup" -Headers $setup
$s.secret

# 3. Confirm with the 6-digit code from the app -> 8 backup codes, no tokens
Invoke-RestMethod -Method Post "$api/totp/verify" -Headers $setup -ContentType "application/json" -Body '{"code":"123456"}'

# Log in (every login needs the authenticator; wait for the next code after step 3)
$m = Invoke-RestMethod -Method Post "$api/login" -ContentType "application/json" `
  -Body '{"identifier":"budi@example.com","password":"S3cure-pass!x"}'
$t = Invoke-RestMethod -Method Post "$api/login/2fa" -ContentType "application/json" `
  -Body (@{ mfa_token = $m.mfa_token; code = "654321" } | ConvertTo-Json)

$t = Invoke-RestMethod -Method Post "$api/refresh" -ContentType "application/json" -Body (@{ refresh_token = $t.refresh_token } | ConvertTo-Json)
Invoke-RestMethod -Method Post "$api/logout" -Headers @{ Authorization = "Bearer $($t.access_token)" } `
  -ContentType "application/json" -Body (@{ refresh_token = $t.refresh_token } | ConvertTo-Json)
```

## Database schema

`migrations/database.dbml` is the ERD and the source of truth. `migrations/0001_init_schema.sql` creates every table from it,
plus CHECK constraints for rules the ERD keeps in notes and indexes on unindexed foreign keys.

Migrations are append-only: never edit an applied file, add `000N_xxx.sql` instead.
Docker runs `./migrations/*.sql` only when the volume is first created. To apply a new file to an existing database:
`Get-Content migrations/000N_xxx.sql | docker compose exec -T postgres psql -U postgres -d ryde`.
To rebuild from scratch: `docker compose down -v; docker compose up -d`.

## Checks

```powershell
go build ./...
go vet ./...
staticcheck ./...
go test ./...

# Coverage of the code under internal/ (the tests live in test/, so name the measured packages)
go test -coverpkg=./internal/... -coverprofile=cover.out ./test/...
go tool cover -func=cover.out   # per function, total on the last line

# Repository SQL against a real PostgreSQL (needs docker compose up -d; not part of go test ./...)
$env:TEST_DATABASE_URL = "postgres://postgres:postgres@localhost:5432/ryde?sslmode=disable"
go test -tags integration -count=1 ./test/integration/
```

All tests live in `test/`, one folder per package under test (`test/service` tests `internal/service`),
and test only exported names (`package service_test`). `test/integration` holds the PostgreSQL tests.

Known gaps: see [Known gaps](#known-gaps) at the end of this file.

## Architecture: "MVC" in Go

A JSON API has no View, so this is a layered pattern: **controller → service → repository**, with shared domain types in `model`.

```
cmd/ryde-service/main.go   entry point and wiring (composition root)
internal/
  config/                  env-based configuration
  database/                pgx connection pool
  server/                  Gin engine, global middleware, route registration
  controller/              HTTP layer, one folder per role, one controller per contract file
    auth/                  auth endpoints both roles share (TOTP, login, 2FA, refresh, logout)
    passenger/             auth-controller.go, booking-controller.go, profile-controller.go
    driver/                auth-controller.go
  middleware/              access-token authentication, request body cap
  httperror/               domain and binding errors to the contract error envelope
  dto/                     request/response JSON shapes, WIB time formatting
  service/                 business logic
  repository/              SQL data access
  model/                   one struct per table (auth tables as views in auth.go), every DB enum, domain errors (the only model package)
  security/                Argon2id hashing, JWT, TOTP, AES-GCM field encryption, random codes
  maps/                    Google Routes API client (route distance, duration, polyline)
migrations/                ERD (database.dbml) and SQL migrations, append-only
test/                      tests, one folder per internal package (external <pkg>_test packages)
  controller/controllertest/  request helpers shared by the controller tests
  integration/             repository SQL against PostgreSQL (-tags integration)
```

`internal/` is enforced by the Go compiler: nothing outside this module can import it.

### Coming from Spring Boot

| Spring Boot                     | Here                                                                           |
| ------------------------------- | ------------------------------------------------------------------------------ |
| `@RestController`               | `controller/passenger/booking-controller.go`: bind → call service → write JSON |
| `@Service`                      | `service/passenger.go`: business rules, no Gin, no SQL                         |
| `@Repository` / JPA             | `repository/passenger.go`: plain SQL with pgx                                  |
| `@Entity`                       | `model/passenger.go`: plain struct, no annotations                             |
| DTO + `@Valid`                  | `dto/passenger.go` with `binding:"..."` tags                                   |
| `@ControllerAdvice`             | `httperror.Write` maps `model.Err*` to status codes                            |
| `Filter` / `HandlerInterceptor` | `middleware.RequireAccessToken`, `middleware.LimitRequestBody`                 |
| `@Autowired`, component scan    | Constructors called by hand in `main.go`                                       |
| `application.yml`               | `config.Load()` from env vars, `.env` loaded first for local runs              |
| Mockito                         | Small hand-written fakes that satisfy an interface                             |

Go idioms used:

- **Interfaces belong to the consumer.** `service.PassengerStore` is declared in the service package and `passenger.BookingUseCase` in the passenger controller package. Implementations never say `implements`; any type with the right methods fits. That is how tests swap in fakes.
- **Accept interfaces, return structs.** Constructors return concrete types (`*PassengerService`).
- **Errors are values.** Domain errors are sentinel values checked with `errors.Is`; no exceptions.
- **`context.Context` flows from the request down to SQL**, so a cancelled request cancels its query.

## Authentication

Contracts: `api_contract/passenger/passenger_auth.yaml`, `api_contract/driver/driver_auth.yaml`.
Passengers and drivers are separate accounts in separate tables; every route lives under a role prefix
(`/api/v1/passenger/auth/...`, `/api/v1/driver/auth/...`) and every token carries the role, so a passenger
token is rejected on a driver route.

```
register ─► setup_token (15 min)
totp/setup  [Bearer setup_token] ─► otpauth_uri + secret (Google Authenticator)
totp/verify [Bearer setup_token] + code ─► account active + 8 backup codes (no tokens: log in next)
login       identifier + password ─► mfa_token (5 min)  | 403 TOTP_SETUP_REQUIRED + new setup_token
login/2fa   mfa_token + code | backup_code ─► access token (15 min JWT) + refresh token
refresh     rotates the refresh token; reusing a revoked one revokes all sessions of the user
logout      [Bearer access token] revokes this device's refresh token
```

| Rule                                                                                                                                                                                                                | Where                                                                          |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| One `AuthService` per role, sharing all logic; only registration differs                                                                                                                                            | `service/auth.go`, `service/{passenger,driver}.go`                             |
| 5 wrong passwords **or wrong 2FA codes** lock the account 15 min; the count resets only after a full login. Each attempt is counted in one UPDATE _before_ it is checked, so parallel guesses cannot pass the limit | `AuthService.Login`, `LoginTwoFactor`, `AccountRepository.ReserveLoginAttempt` |
| Unknown identifier still runs one Argon2 verify, so timing does not reveal accounts                                                                                                                                 | `AuthService.Login`                                                            |
| TOTP: SHA-1, 6 digits, 30 s, ±1 step; a step already used is rejected (replay), including the setup code                                                                                                            | `security/totp.go`, `totp_last_used_step`                                      |
| 5 wrong codes during setup → `TOO_MANY_ATTEMPTS`; `totp/setup` again issues a new secret and resets                                                                                                                 | `totp_failed_attempts`                                                         |
| TOTP secret and licence number stored AES-256-GCM encrypted                                                                                                                                                         | `security/cipher.go`                                                           |
| Backup codes and passwords stored as Argon2id hashes; refresh tokens as SHA-256 (256-bit random)                                                                                                                    | `security/`                                                                    |
| Passwords: 8+ characters and not on the embedded common-password list (SecLists, MIT)                                                                                                                               | `security/common_passwords.txt`                                                |
| Refresh tokens live 30 days                                                                                                                                                                                         | `service/auth.go`                                                              |
| Driver payout account is validated but not sent anywhere yet: `payout_account_ref` stays NULL                                                                                                                       | `service/driver.go`, gap G-2                                                   |
| Request bodies are capped at 64 KiB; validation errors name the JSON fields, never Go types                                                                                                                         | `middleware/middleware.go`, `httperror/httperror.go`                           |

## Passenger booking

Contract: `api_contract/passenger/passenger_booking.yaml`. Built so far: steps 1–2 and the offer timeout.
All routes need the passenger access token; a booking of another passenger answers `404 BOOKING_NOT_FOUND`.

```
POST /bookings                         ─► draft: route from Google, fare from fare_settings, expires in 15 min
GET  /bookings/{id}/nearby-drivers     ─► manual mode: up to 10 drivers, 1 km widening to 5 km
POST /bookings/{id}/match  manual      ─► offering, offer to the picked driver only
                           automatic   ─► offering, offer to the nearest driver | 409 NO_DRIVER_AVAILABLE + no_driver
worker every 5 s, offer older than 60 s ─► manual: back to draft (driver_no_response)
                                           automatic: next nearest driver, or no_driver when nobody is left
```

| Rule                                                                                                                                                                                                                                            | Where                                                          |
| ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------- |
| Fare: `distance = round(per_km × km)`, `time = per_min × min`, `ride = max(base + distance + time, min_fare)`, `total = ride + booking_fee`; a min-fare top-up goes into `base` (A3)                                                            | `service.CalculateFare`                                        |
| Fare row: current `fare_settings` row of the vehicle type (`valid_to IS NULL`); seeded by `0002` with placeholders marked `TODO confirm` (A1)                                                                                                   | `migrations/0002_seed_fare_settings.sql`                       |
| Route: Google Routes API, `DRIVE` for cars, `TWO_WHEELER` for motorbikes; km rounded to 2 decimals, minutes rounded up. No route → `422 NO_ROUTE`; Google down or key rejected → `503 MAPS_UNAVAILABLE` (A2: borrowed from the Places contract) | `maps/routes.go`                                               |
| Passengers: car ≤ 6, motorbike ≤ 1, else `400 TOO_MANY_PASSENGERS`                                                                                                                                                                              | `service/booking.go`, `model.MaxCarSeats`                      |
| Eligible driver: active, `available`, location ≤ 2 min old, same vehicle type, enough seats, ≤ 5 km, never offered this booking                                                                                                                 | `repository/booking.go` `eligibleDriversQuery`                 |
| Distance: haversine in SQL; ETA = distance ÷ 20 km/h (car) or 25 km/h (motorbike), rounded up, at least 1 min (A4)                                                                                                                              | `repository/booking.go`, `service.AverageSpeedKMH`             |
| Radius: the smallest whole km (1–5) holding the nearest driver; nobody → `radius_km: 5`, empty list                                                                                                                                             | `service.WithinSmallestRadius`                                 |
| A match locks the booking, then the driver (`FOR UPDATE SKIP LOCKED`); parallel matches on one driver give one offer and `409 DRIVER_UNAVAILABLE` for the rest                                                                                  | `BookingRepository.StartMatch`                                 |
| Worker claims due offers with `SKIP LOCKED`, so several instances may run; each offer is one transaction; stopped with the server                                                                                                               | `service/offer_worker.go`, `BookingRepository.ExpireDueOffers` |
| Every status change appends a `booking_events` row (actor passenger, or system for the worker)                                                                                                                                                  | `repository/booking.go` `insertEvent`                          |
| One active booking per passenger (offering through in_trip): `match` on another booking answers `409 ACTIVE_BOOKING_EXISTS`; checked under the booking lock, guaranteed by `bookings_one_active_per_passenger_idx` (migration 0003)             | `repository/booking.go` `ensureNoOtherActiveBooking`           |
| A draft past `expires_at` cannot be listed or matched (`409 INVALID_STATUS`), checked again under the booking lock, until the expiry job sets it to `expired` (G-9)                                                                             | `model.Booking.Expired`                                        |
| Google errors: the client gets only "maps service unavailable"; the cause (network error, upstream status) is logged. Redirects are not followed, so the key is never forwarded                                                                 | `httperror/httperror.go` `upstreamErrors`, `maps/routes.go`    |
| `pickup.entrance_id` is accepted but not stored (no column); `pickup.label` goes to `pickup_point_label` (A5)                                                                                                                                   | `controller/passenger/booking-controller.go`                   |

A driver's location and availability are set by the Driver Availability API, which is not built yet; until then,
set them in the database to try matching:
`UPDATE drivers SET availability='available', last_lat=-6.3046, last_lng=106.6437, last_seen_at=now() WHERE email='...';`

### Adding a feature (booking is the worked example)

1. Tables already exist in `0001_init_schema.sql`; schema changes go in a new `migrations/000N_xxx.sql`
2. The types already exist (`model/booking.go`, `model/offer.go`, enums in `model/enums.go`); add new errors in `model/errors.go`, mapped to a code in `httperror/httperror.go`. A new DB enum value goes in `enums.go` too: `test/model/enums_test.go` fails until both agree
3. `repository/booking.go`
4. `service/booking.go` with its `BookingStore` interface, plus `test/service/booking_test.go`
5. `dto/booking.go`, `controller/passenger/booking-controller.go` (`passenger.BookingController`) with `RegisterRoutes`, plus `test/controller/passenger/booking-controller_test.go`; protect routes with `middleware.RequireAccessToken`. Controller file names are kebab-case; one controller per contract file, in the folder of its role
6. Add the controller to `server.Controllers` and wire it in `main.go`

## Known gaps

What is known to be missing, untested or deferred. A row closes only when its "Done when" holds.
G-1 (auth SQL never run against PostgreSQL) is closed: the integration suite passes on a fresh `docker compose` database.

| ID   | Kind        | What                                                                                                                                                                                                                                     | Owner                          | Done when                                                                                                         |
| ---- | ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------ | ----------------------------------------------------------------------------------------------------------------- |
| G-2  | placeholder | Driver registration validates `payout_account` but sends it nowhere; `payout_account_ref` stays NULL, `PAYOUT_ACCOUNT_INVALID` is never returned                                                                                         | Product owner (gateway choice) | The gateway client registers the account and the reference is stored; 422 mapped                                  |
| G-3  | decision    | No rate limiting (password spraying across accounts, lockout of a known email); every login costs one Argon2id hash                                                                                                                      | Product owner / ops            | Limits decided (gateway or in-app) and added to register, login, login/2fa, totp/verify, refresh, bookings        |
| G-4  | decision    | Auth security minors accepted for now (MFA token reusable within 5 min, access token valid 15 min after logout, no maximum session age, AES-GCM without key version, `ACCOUNT_LOCKED` reveals accounts)                                  | Product owner                  | Each item accepted in writing or built                                                                            |
| G-5  | decision    | `GET /api/v1/passengers/:id` is in no contract, needs no token and returns email and phone                                                                                                                                               | Product owner                  | Removed, or added to a contract behind `RequireAccessToken`                                                       |
| G-6  | placeholder | Fare seed `0002`: `min_fare`, `cancel_fee`, `commission_pct` and every motorbike value are placeholders (A1)                                                                                                                             | Product owner                  | Confirmed values in a new migration that closes the seeded rows (`valid_to`) and inserts the real ones            |
| G-7  | untested    | Never run against the real Google Routes API: no key was available when booking was built (2026-12-03). The client is tested against a stub server, the whole flow with a stub planner                                                   | Developer of booking           | `POST /bookings` returns a route and fare with a real `GOOGLE_MAPS_API_KEY`, also for `TWO_WHEELER` in Indonesia  |
| G-8  | decision    | `503 MAPS_UNAVAILABLE` on `POST /bookings` is not in the booking contract (A2); ETA speeds 20/25 km/h are assumptions (A4)                                                                                                               | Product owner                  | Contract lists the 503, speeds confirmed or replaced by a traffic-aware ETA                                       |
| G-9  | deferred    | Booking flow beyond matching: `GET /bookings/{id}`, cancel, driver accept/reject, driver location updates and the 2-minute auto-offline, the 15-minute booking expiry, FCM push to the offered driver                                    | Developer of booking           | Each endpoint or job built with its tests                                                                         |
| G-10 | decision    | Driver search has no spatial index (haversine over all `available` drivers of the vehicle type)                                                                                                                                          | Developer / ops                | Measured with production-like driver counts; PostGIS or a geo index added if needed                               |
| G-11 | contract    | One active booking per passenger is built (`409 ACTIVE_BOOKING_EXISTS`, migration 0003), but the code is not yet in `passenger_booking.yaml`; drafts are not capped, so each one is still a billed Google call (security review T-7 I-2) | Product owner                  | Contract lists `ACTIVE_BOOKING_EXISTS` on `match`; a draft cap is decided together with G-3 rate limits           |
| G-12 | decision    | Privacy by repetition: stable driver IDs and 1-minute ETAs from several pickup points let a caller narrow down a driver's position; manual `match` accepts any driver ID and reveals availability (T-7 M-3, M-6)                         | Product owner                  | Accepted in writing, or per-booking driver IDs / coarser ETAs, together with G-3 rate limits                      |
| G-13 | decision    | No service-area check: any coordinates are accepted and sent to Google; a route too long for `distance_km` gives `400 VALIDATION_ERROR` (T-7 M-4)                                                                                        | Product owner                  | Service area (bounding box or region list) and a maximum route distance decided and checked before calling Google |
