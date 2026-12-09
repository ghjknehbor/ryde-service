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

| Env var                         | Default   | Notes                                                                                                                                    |
| ------------------------------- | --------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `DATABASE_URL`                  | —         | Required                                                                                                                                 |
| `JWT_SECRET`                    | —         | Required, 32+ characters; HMAC key of all tokens                                                                                         |
| `DATA_ENCRYPTION_KEY`           | —         | Required, base64 of 32 bytes; AES-256-GCM key of `totp_secret`, `licence_number`. Rotating it invalidates every authenticator setup      |
| `GOOGLE_MAPS_API_KEY`           | —         | Required; Google key with Routes API, Places API (New) and Geocoding API (booking routes, place search, entrances). Sent in a header, never logged |
| `GOOGLE_STREETVIEW_API_KEY`        | —         | Optional, set together with the next one; a **separate** key restricted to the Street View Static API. It is put into entrance photo links the app loads. In the Cloud console also set the quota "Unsigned requests (if URL signing secret is defined) per day" to 0 (otherwise Google does not enforce signatures), a daily request cap and a budget alert. An Android/iOS app restriction does not work: image loaders do not send the app headers |
| `GOOGLE_STREETVIEW_SIGNING_SECRET` | —         | Optional; the Street View Static API URL signing secret (URL-safe base64, Google Cloud console). Neither set: entrances come without photos |
| `MIDTRANS_SERVER_KEY`           | —         | Required; Midtrans API key (Snap checkout, transaction status, refunds). Sent only in the `Authorization` header, never logged           |
| `MIDTRANS_SIGNATURE_SECRET_KEY` | —         | Required; checks the `signature_key` of Midtrans notifications (Midtrans moved signatures from the Server Key to this key on 2026-10-28) |
| `MIDTRANS_ENVIRONMENT`          | `sandbox` | `sandbox` or `production`: picks the Midtrans endpoints                                                                                  |
| `PORT`                          | `8080`    |                                                                                                                                          |
| `PROFILE_PHOTO_DIR`             | `data/profile-photos` | Directory of the uploaded profile photos (D1); created at startup. In Docker it is `/data/profile-photos`, the `ryde-photos` volume (see "Run in Docker"); with `go run` it is a folder on your disk |
| `PUBLIC_BASE_URL`               | `http://localhost:<PORT>` | URL the apps reach the service at, e.g. `https://api.ryde.example`; photo links are built from it and stored. **Required in release mode, and https there** |
| `GIN_MODE`                      | `debug`   | `debug`, `release` or `test`                                                                                                             |

### Run in Docker

The service also runs as a container next to PostgreSQL; profile photos are then kept in the named volume
`ryde-photos`, so they survive rebuilding or removing the container (D1):

```powershell
docker compose --profile app up -d --build   # PostgreSQL + ryde-service on http://localhost:8080
docker compose --profile app logs -f ryde-service
docker compose --profile app down            # volumes stay; add -v to delete database and photos
```

- Secrets come from `.env` as for `go run`; `DATABASE_URL`, `PORT` and `PROFILE_PHOTO_DIR` are set in
  `docker-compose.yml`, because inside Docker the database is `postgres:5432` and the photos are in the volume.
- Without `--profile app`, `docker compose up -d` starts only PostgreSQL, as before. Stop the container before a
  local `go run`, both use port 8080.
- The image (`Dockerfile`) is a static binary on distroless, running as a non-root user with a read-only root
  file system; the photo volume is the only place it writes.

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
    passenger/             after-trip-controller.go, auth-controller.go, booking-controller.go, payment-controller.go, places-controller.go, profile-controller.go, tracking-controller.go
    driver/                auth-controller.go, profile-controller.go
    profile/               profile endpoints both roles share (photo upload and removal, PATCH body mapping)
    system/                payment-webhook-controller.go (called by the gateway, no token), profile-photo-controller.go (public photo links)
  middleware/              access-token authentication, request body cap
  httperror/               domain and binding errors to the contract error envelope
  dto/                     request/response JSON shapes, WIB time formatting
  service/                 business logic
  repository/              SQL data access
  model/                   one struct per table (auth tables as views in auth.go), every DB enum, domain errors (the only model package)
  security/                Argon2id hashing, JWT, TOTP, AES-GCM field encryption, random codes
  media/                   profile photos: check and re-encode uploads (photo.go), keep them on the local disk (local_store.go)
  maps/                    Google clients: Routes (route distance, duration, polyline), Places and Geocoding destinations (search, entrances), signed Street View image links
  payment/                 Midtrans client (Snap checkout, transaction status, direct refund, signature check)
  httpclient/              the one home of outbound HTTP safety: timeout, no redirects, capped bodies (maps and payment use it)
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

Contract: `api_contract/passenger/passenger_booking.yaml`, all five endpoints, plus the offer timeout.
All routes need the passenger access token; a booking of another passenger answers `404 BOOKING_NOT_FOUND`.
Payment and refunds: see [Payment](#payment).

```
POST /bookings                         ─► draft: route from Google, fare from fare_settings, expires in 15 min
GET  /bookings/{id}/nearby-drivers     ─► manual mode: up to 10 drivers, 1 km widening to 5 km
POST /bookings/{id}/match  manual      ─► offering, offer to the picked driver only
                           automatic   ─► offering, offer to the nearest driver | 409 NO_DRIVER_AVAILABLE + no_driver
worker every 5 s, offer older than 60 s ─► manual: back to draft (driver_no_response)
                                           automatic: next nearest driver, or no_driver when nobody is left
GET  /bookings/{id}                    ─► the whole booking (poll every 2–3 s)
POST /bookings/{id}/cancel             ─► cancelled, with fee and refund; any status before in_trip
```

| Rule                                                                                                                                                                                                                                                                                                                                                                               | Where                                                              |
| ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------ |
| Fare: `distance = round(per_km × km)`, `time = per_min × min`, `ride = max(base + distance + time, min_fare)`, `total = ride + booking_fee`; a min-fare top-up goes into `base` (A3)                                                                                                                                                                                               | `service.CalculateFare`                                            |
| Fare row: current `fare_settings` row of the vehicle type (`valid_to IS NULL`); seeded by `0002` with placeholders marked `TODO confirm` (A1)                                                                                                                                                                                                                                      | `migrations/0002_seed_fare_settings.sql`                           |
| Route: Google Routes API, `DRIVE` for cars, `TWO_WHEELER` for motorbikes; km rounded to 2 decimals, minutes rounded up. No route → `422 NO_ROUTE`; Google down or key rejected → `503 MAPS_UNAVAILABLE` (A2: borrowed from the Places contract)                                                                                                                                    | `maps/routes.go`                                                   |
| Passengers: car ≤ 6, motorbike ≤ 1, else `400 TOO_MANY_PASSENGERS`                                                                                                                                                                                                                                                                                                                 | `service/booking.go`, `model.MaxCarSeats`                          |
| Eligible driver: active, `available`, location ≤ 2 min old, same vehicle type, enough seats, ≤ 5 km, never offered this booking                                                                                                                                                                                                                                                    | `repository/booking.go` `eligibleDriversQuery`                     |
| Distance: haversine in SQL; ETA = distance ÷ 20 km/h (car) or 25 km/h (motorbike), rounded up, at least 1 min (A4)                                                                                                                                                                                                                                                                 | `repository/booking.go`, `service.AverageSpeedKMH`                 |
| Radius: the smallest whole km (1–5) holding the nearest driver; nobody → `radius_km: 5`, empty list                                                                                                                                                                                                                                                                                | `service.WithinSmallestRadius`                                     |
| A match locks the booking, then the driver (`FOR UPDATE SKIP LOCKED`); parallel matches on one driver give one offer and `409 DRIVER_UNAVAILABLE` for the rest                                                                                                                                                                                                                     | `BookingRepository.StartMatch`                                     |
| Worker claims due offers with `SKIP LOCKED`, so several instances may run; each offer is one transaction; stopped with the server                                                                                                                                                                                                                                                  | `service/offer_worker.go`, `BookingRepository.ExpireDueOffers`     |
| Every status change appends a `booking_events` row (actor passenger, or system for the worker)                                                                                                                                                                                                                                                                                     | `repository/booking.go` `insertEvent`                              |
| One active booking per passenger (offering through in_trip): `match` on another booking answers `409 ACTIVE_BOOKING_EXISTS`; checked under the booking lock, guaranteed by `bookings_one_active_per_passenger_idx` (migration 0003)                                                                                                                                                | `repository/booking.go` `ensureNoOtherActiveBooking`               |
| A draft past `expires_at` cannot be listed or matched (`409 INVALID_STATUS`), checked again under the booking lock, until the expiry job sets it to `expired` (G-9)                                                                                                                                                                                                                | `model.Booking.Expired`                                            |
| Google errors: the client gets only "maps service unavailable"; the cause (network error, upstream status) is logged. Redirects are not followed, so the key is never forwarded                                                                                                                                                                                                    | `httperror/httperror.go` `upstreamErrors`, `maps/routes.go`        |
| `pickup.entrance_id` is accepted but not stored (no column); `pickup.label` goes to `pickup_point_label` (A5)                                                                                                                                                                                                                                                                      | `controller/passenger/booking-controller.go`                       |
| Cancel: `draft` to `arrived`. `in_trip`/`completed` → `409 CANNOT_CANCEL_IN_TRIP`; `cancelled`/`expired`/`no_driver` → `409 INVALID_STATUS` (not in the contract, G-14). One transaction: pending offer `withdrawn` (`passenger_cancelled`), driver back to `available` (from `offered`, `awaiting_payment` or `on_booking`), `cancellations` row, refund row, booking `cancelled` | `BookingRepository.Cancel`, `model.CheckCancellable`               |
| Cancel reason: optional; missing → `passenger_changed_mind`; a passenger may give `passenger_changed_mind` or `unsafe_situation`, the driver reasons answer `400 VALIDATION_ERROR`                                                                                                                                                                                                 | `service/booking.go` `passengerCancelReason`                       |
| Cancel fee: nothing paid → no fee, no refund. Paid → the fee applies only to `assigned`/`arrived` more than 2 min after assignment: `cancel_fee` of the booking's own fare setting, at most what was paid; the rest is refunded                                                                                                                                                    | `model.CancelCharge`, `repository/booking.go` `recordCancelCharge` |

A driver's location and availability are set by the Driver Availability API, which is not built yet; until then,
set them in the database to try matching:
`UPDATE drivers SET availability='available', last_lat=-6.3046, last_lng=106.6437, last_seen_at=now() WHERE email='...';`

## Passenger places

Contract: `api_contract/passenger/passenger_places.yaml`, both endpoints (plan T-12). Both need the passenger
access token. Nothing is stored: every answer comes fresh from Google.

```
GET /places/search?q=aeon bsd&lat=..&lng=..  ─► Places Text Search, up to 10 results, biased 20 km around lat/lng
GET /places/{place_id}/entrances              ─► Geocoding Search Destinations (v4alpha): entrances, preferred first
                                                no entrances ─► fallback: true, entrances: [] (the app asks for a pin and a note)
```

| Rule                                                                                                                                                                                                         | Where                                         |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------- |
| `q` is trimmed and needs 2+ characters (runes) → else `400 QUERY_TOO_SHORT`; at most 200 → else `400 VALIDATION_ERROR`. `lat` and `lng` go together (binding) and must be valid degrees (service, shared with booking), else `400 VALIDATION_ERROR` (G-23) | `service/places.go`, `dto/place.go`           |
| Every Google call asks for `regionCode=ID`, `languageCode=id`                                                                                                                                                | `maps/google.go`                              |
| Entrances: Google's `PREFERRED` entrances first, otherwise Google's order; `entrance_id` is `ent_1`, `ent_2`… by that order and valid only for that answer; `label` is Google's name, else `Entrance N` (G-23) | `PlaceService.Entrances`                      |
| Google returns no destination for the place (an area, a city) → one Place Details call for the name, then `fallback: true`                                                                                  | `PlaceService.Entrances`                      |
| `place_id` must match `[A-Za-z0-9_-]{1,255}`, else `404 PLACE_NOT_FOUND` without a Google call; it is path-escaped again in the client. Google 404, or 400 without an error reason → `404 PLACE_NOT_FOUND` (the 400 case is logged as a warning, in case Google stopped accepting our request); a 400 with a reason (bad key), other statuses or no answer → `502 MAPS_UNAVAILABLE`. The app gets only the plain message, never which Google API answered | `service/places.go`, `maps/places.go` `placeNotFoundOr` |
| `MAPS_UNAVAILABLE` is `502` here, as the places contract says; `POST /bookings` keeps `503` (G-8)                                                                                                           | `controller/passenger/places-controller.go`   |
| Entrance photo: Google's Street View thumbnail of the entrance, turned into a Street View Static image link signed with HMAC-SHA1, so a leaked link opens only that image once unsigned requests are set to 0 in the Cloud console (see the env table). Signed links do not expire and each load is billed: the daily cap limits replay. `photo_attribution` is `Photo: Google`. No thumbnail, no size, or no Street View settings → both fields left out; a side over 640 px is scaled down | `maps/streetview.go`, `service/places.go`     |

Each search is one billed Text Search (Pro) call; each entrances call is one Search Destinations call, plus one
Place Details call when there is no destination. Street View images are billed when the app loads them.

## Passenger tracking

Contract: `api_contract/passenger/passenger_tracking.yaml`, both endpoints (plan T-13). Both need the passenger
access token; a booking of another passenger is `404 BOOKING_NOT_FOUND`.

```
GET  /bookings/{id}/tracking           ─► status, eta_min, driver_location, driver (plate included); app polls every 3–5 s
POST /bookings/{id}/passenger-location ─► 204; app sends every 10 s while assigned or arrived (pickup only)
```

| Rule                                                                                                                                                                                                                                                | Where                                         |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- |
| Tracking is open from `assigned` to `completed` (completed lets the app move on to rating); `cancelled`, `expired`, `no_driver` → `409 TRACKING_CLOSED`; before assignment → `409 INVALID_STATUS` (G-24)                                              | `model.CheckTrackable`                        |
| `eta_min`: straight-line distance at the average speed (20/25 km/h), rounded up, at least 1: driver → pickup while `assigned`, driver → destination while `in_trip`; 0 when `arrived` or `completed`; left out while the driver has no position (G-26) | `service/tracking.go` `trackingETA`, `model.ETAMinutes` |
| `driver_location` is the driver's last position (`drivers.last_lat/last_lng`, `updated_at` = `last_seen_at`), left out until the driver sends one, and left out once the trip is `completed` (a former passenger must not follow the driver); `heading` is always `null` (G-25)                                                                 | `repository/tracking.go`, `dto/tracking.go`   |
| Passenger location only while `assigned` or `arrived`, else `409 LOCATION_SHARING_CLOSED` (also before assignment)                                                                                                                                  | `model.CheckLocationSharable`                 |
| One accepted point per booking per 5 s by server time (`received_at`) → else `429 TOO_MANY_REQUESTS`; a jump faster than 200 km/h (over the smaller of the phone gap and the server gap, so made-up timestamps cannot stretch it), or a `recorded_at` not after the last point's, → `422 IMPLAUSIBLE_LOCATION`, point ignored. Checked under the booking row lock, so parallel requests cannot both pass | `model.CheckPassengerLocation`, `TrackingRepository.RecordPassengerLocation` |
| `recorded_at` more than 1 min ahead of or 2 min behind server time (live points only), `accuracy_m` negative or over 99999.9, `lat`/`lng` out of range → `400 VALIDATION_ERROR`                                                                                                           | `service/tracking.go`, `dto/tracking.go`      |
| Points go to `trip_locations` (`actor_type = passenger`) with lat/lng encrypted (AES-256-GCM, `DATA_ENCRYPTION_KEY`), `accuracy_m` and `received_at` (migration 0004). Use `received_at`, not the phone's `recorded_at`, as the time of a point in a no-show dispute                                                                               | `TrackingService.SharePassengerLocation`      |

## Passenger after trip

Contract: `api_contract/passenger/passenger_after_trip.yaml`, all three endpoints (plan T-14). All need the passenger
access token; a booking of another passenger is `404 BOOKING_NOT_FOUND`. The rating and history paths are shared with
the Driver App (`driver_after_trip.yaml`); only the passenger side is built (G-37).

```
POST /bookings/{id}/rating   completed, within 24 h ─► 201; one rating per side, driver's rating_avg/rating_count updated
GET  /bookings/{id}/receipt  completed | cancelled  ─► fare, driver and vehicle, payment, refunds, total_paid
GET  /me/bookings            ?page&limit&status      ─► one page, newest first, with the total
```

| Rule | Where |
| ---- | ----- |
| Rating checks in this order, under the booking row lock: not `completed` → `409 BOOKING_NOT_COMPLETED`; rated before → `409 ALREADY_RATED`; 24 h or more after `completed_at` → `409 RATING_WINDOW_CLOSED`. Parallel ratings of one booking store one; `ratings_one_per_side_idx` is the last guard (A1, A2) | `model.CheckRatable`, `AfterTripRepository.CreatePassengerRating` |
| `stars` 1–5 and `comment` at most 300 characters (runes) → else `400 VALIDATION_ERROR`; the comment is trimmed and a blank one is stored as NULL (A4) | `service.validateRating` |
| The driver's `rating_avg`/`rating_count` are recomputed from all passenger ratings of their bookings in the same transaction, with the driver row locked, so rounding does not add up and two ratings at once cannot lose each other. A deviation from plan A3, which updated the stored average step by step (`(avg*count + stars)/(count+1)`): that rounds to 2 decimals on every rating and drifts | `refreshDriverRating` |
| Receipt only for `completed` and `cancelled`; every other status, also `expired` and `no_driver` → `409 RECEIPT_NOT_READY` (D2, as the contract says) | `model.CheckReceiptReady` |
| Receipt `date` is the WIB date of `completed_at`, or `cancelled_at`; `distance_km`/`duration_min` are the planned route. `driver_first_name` and `vehicle` (with plate) only when the booking was assigned, else `null`; `payment` is `null` when nothing was paid, `method` is Midtrans' payment type (A5) | `AfterTripService.Receipt`, `model.Receipt.Date` |
| `refunds[]` lists every refund of the payment as `{amount, status, reason, created_at}`, pending ones too; `total_paid` = amount paid minus **succeeded** refunds, 0 when never paid (D3, G-38) | `model.Receipt.TotalPaid` |
| History: newest first (`created_at`, then `id`), drafts included; `page` default 1, `limit` default 20, at most 50; `status` must be a booking status. Otherwise → `400 VALIDATION_ERROR` (not in the contract, G-38). A page past the end gives `items: []` with the real `total` (A6) | `service.historyQuery`, `AfterTripRepository.ListForPassenger` |

To try rating and receipt before the driver's complete endpoint exists, finish a paid booking by hand:
`UPDATE bookings SET status='completed', started_at=now()-interval '25 min', completed_at=now() WHERE id='<booking>';`

## Profile

Contracts: `api_contract/passenger/passenger_profile.yaml` and `api_contract/driver/driver_profile.yaml`
(plan T-17, `.dev/plans/profile.md`). Each role reads and changes only its own profile: the account comes from the
access token, never from the path. A token of the other role, a setup or MFA token, or a token whose account was
deleted is `401 UNAUTHORIZED`. Every change answers with the whole profile.

```
GET    /passengers/me | /drivers/me        profile (driver: with vehicle, last 4 of licence, payout_account_linked)
PATCH  /passengers/me | /drivers/me        full_name, email, phone, password (driver: licence_number); sent fields only
PUT    /passengers/me/photo | /drivers/me/photo   multipart field "photo": JPEG/PNG ≤ 5 MiB, ≤ 4000 × 4000 px
DELETE /passengers/me/photo | /drivers/me/photo   profile_photo_url becomes null
PUT    /drivers/me/vehicle                 all vehicle fields, rules of registration; 409 DRIVER_BUSY while promised
PUT    /drivers/me/payout-account          bank details, checked but not kept (G-2)
GET    /media/profile-photos/{file_name}   the photo, public, no token
```

Decisions (user, 2026-12-09): **D1** photos are files in the Docker volume `ryde-photos` of the service container, served by the service (with `go run`, in `PROFILE_PHOTO_DIR` on your disk); **D2** email, phone and
password change with the access token alone, no current password or code (G-46); **D3** drivers can change vehicle,
licence number and payout account; **D4** no account delete; **D5** built on its own branch from `main`.

| Rule | Where |
| ---- | ----- |
| A PATCH needs at least one field, else `400 VALIDATION_ERROR`; unknown fields are ignored. Email lower-cased, phone normalized to +62, name and licence trimmed and not blank, password at least 8 characters and not common (`400 WEAK_PASSWORD`), all as at registration. Email or phone of another account of the **same role** → `409 EMAIL_TAKEN` / `PHONE_TAKEN` | `service.ProfileService.UpdateAccount`, `ProfileRepository.UpdateAccount` |
| A new password revokes every refresh token of the account in the same transaction as the new hash (A1); if the update fails, the sessions stay. Access tokens already issued live until they expire (G-52) | `ProfileRepository.UpdateAccount`, `revokeAllRefreshTokens` |
| One home for both roles: `ProfileRepository` and `ProfileService` are bound to a role like the auth code; the licence number exists for drivers only | `repository/profile.go`, `service/profile.go` |
| Photos: the size is checked before decoding (a small file that declares a huge image is refused unread), then the pixels are re-encoded as JPEG, quality 85, transparent parts on white. EXIF, GPS and any other metadata are dropped; GIF, WebP, HEIC → `400 PHOTO_INVALID`; over 5 MiB → `413 PHOTO_TOO_LARGE` (A2). The photo route has a 5 MiB + 64 KiB body cap, every other route 64 KiB | `media.NormalizePhoto`, `middleware.LimitRequestBody`, `profile.PhotoBodyBytes` |
| Files get a random 128-bit name (`<32 hex>.jpg`), are written to a temporary file and renamed. `profile_photo_url` stores the full public link, so login, booking and tracking show it unchanged (A2). On replace or remove the old file is deleted after the database change; a file whose link was never stored is deleted at once (G-48) | `media.LocalPhotoStore`, `ProfileService.SetPhoto` |
| The public route serves only names of that exact form from the photo directory: anything else, path tricks included, is `404 NOT_FOUND`. Headers `Content-Type: image/jpeg`, `X-Content-Type-Options: nosniff`, cached for a year (A3, G-49) | `system.ProfilePhotoController`, `LocalPhotoStore.Path` |
| The vehicle is replaced in place, with the driver row locked: refused with `409 DRIVER_BUSY` while `offered`, `awaiting_payment` or `on_booking`, because the passenger was already shown it; `available` and `offline` may change it. Past bookings point to the same row (G-50) (A4) | `model.DriverAvailability.DriverBusy`, `DriverRepository.ReplaceVehicle` |
| The licence number is never sent back after registration: the profile has `licence_number_last4` (last 4 characters) (A5) | `DriverProfileService.Profile` |
| The payout account is checked with the rules of registration and not kept; `payout_account_linked` is true only once a gateway reference exists (A6, G-2) | `DriverProfileService.UpdatePayoutAccount` |
| `GET /passengers/:id` (G-5) stays; `/passengers/me` is matched first, so it never reaches the ID route (A7) | `passenger.ProfileController.RegisterRoutes` |

Assumptions (coordinator, for the user to accept):

| ID | Assumption |
| -- | ---------- |
| A1 | A password change revokes every refresh token in the same transaction; issued access tokens run out on their own (G-52) |
| A2 | Photos: JPEG or PNG, at most 5 MiB and 4000 × 4000 px, re-encoded as JPEG (metadata removed), random 128-bit file name, full public link stored in `profile_photo_url` |
| A3 | Photo links are public (image loaders send no token) and cannot be guessed (G-49) |
| A4 | The vehicle is replaced in place and refused while the driver is `offered`, `awaiting_payment` or `on_booking` (G-50) |
| A5 | The licence number is never sent back in full: `licence_number_last4` |
| A6 | The payout account is checked, not kept, until the gateway exists (G-2) |
| A7 | `GET /passengers/:id` (G-5) stays until the product owner removes it |
| A8 | Gap IDs of this work start at G-46: the open branch `feature/driver-availability` already uses G-40 to G-45 |

Smoke test (user step, needs the service running and a passenger logged in as in "Try it"):

```powershell
$me = "http://localhost:8080/api/v1/passengers/me"
$auth = @{ Authorization = "Bearer $($t.access_token)" }
Invoke-RestMethod $me -Headers $auth
Invoke-RestMethod -Method Patch $me -Headers $auth -ContentType "application/json" -Body '{"full_name":"Budi S"}'
curl.exe -X PUT $me/photo -H "Authorization: Bearer $($t.access_token)" -F "photo=@C:\path\to\me.jpg"
# open the returned profile_photo_url in a browser, then:
Invoke-RestMethod -Method Delete "$me/photo" -Headers $auth
```

## Payment

Contracts: `api_contract/passenger/passenger_payment.yaml`, `api_contract/system/system_payment_webhook.yaml`.
Gateway: Midtrans (Snap hosted checkout). Xendit is not built (G-15).

```
POST /bookings/{id}/payment  [passenger token]  driver_accepted ─► pending payment + Snap checkout_url, open until payment_due_by
POST /webhooks/payments/midtrans  [signature]   ─► paid: assigned (driver on_booking) | late: re-match | ended: full refund
refund worker every 30 s                         ─► pending refunds sent to Midtrans (direct refund)
```

| Rule                                                                                                                                                                                                                                                                                                                                                   | Where                                                              |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------ |
| Payable only in `driver_accepted` within `payment_due_by` (3 min) and before the booking's `expires_at`. `draft`/`offering` → `409 DRIVER_NOT_ACCEPTED`, `assigned` and later or already paid → `409 ALREADY_PAID`, ended → `409 INVALID_STATUS` (G-14)                                                                                                | `model.CheckPayable`                                               |
| After the 3 minutes the request itself releases the reservation (driver `available`, booking `draft` with `payment_timeout`, committed) and answers `409 RESERVATION_EXPIRED`, as the contract says; the 3-minute job is still missing (G-9)                                                                                                           | `repository/payment.go` `releaseUnpaidReservation`                 |
| One payments row per booking (plan D7): each checkout overwrites it with a new Midtrans order ID `<booking id>-<attempt>` in `gateway_ref`, because Midtrans takes an order ID only once                                                                                                                                                               | `model.NextOrderID`, `upsertPendingPayment`                        |
| The checkout closes at `payment_due_by` or `expires_at`, whichever comes first, rounded up to whole minutes; the gateway call runs outside the transaction; Midtrans down → `502 GATEWAY_UNAVAILABLE` (cause logged, not sent)                                                                                                                         | `PaymentService.CreatePayment`                                     |
| Snap offers only methods Midtrans refunds by API, partially too: card, GoPay, ShopeePay, DANA, other QRIS, Akulaku, Kredivo. Not bank transfer or stores (no API refund), not OVO (full refunds only)                                                                                                                                                  | `payment.RefundableMethods`                                        |
| Webhook: bad `signature_key` → `401 INVALID_SIGNATURE`, logged as a security event, nothing stored. The signature does not cover `transaction_status`, so the notification only names the order: status, amount and method come from `GET /v2/{order}/status`                                                                                          | `PaymentService.HandleMidtransNotification`                        |
| Each event (transaction ID + verified status) is applied once (`payment_webhook_events`); repeats answer 200. A superseded order, an unknown order or a wrong amount changes nothing and is logged; the last two that need a person are logged as errors                                                                                               | `PaymentRepository.ApplyPaymentEvent`                              |
| Paid: `driver_accepted` → `assigned` (vehicle kept, driver `on_booking`); `draft` after a timeout → automatic `offering` that the offer worker picks up (a deviation from plan A6, which placed the offer in the webhook; one home for matching); no driver → `no_driver` and full refund; booking past `expires_at`, cancelled or ended → full refund | `applyPaid`, `rematchLatePayment`, `OfferNextDriver`               |
| Refunds: cancel and the webhook only write a pending `refunds` row. The worker sends it with the refund ID as Midtrans `refund_key`; it takes no lock (the HTTP call must not run inside a transaction), so two instances may send the same refund: the refund key makes the second a no-op and only the first result is recorded                      | `service/refund_worker.go`, `PendingRefunds`, `RecordRefundResult` |
| Refund refused for good (method, window, amount) → `failed` and an error log to refund by hand; network or 5xx → stays pending for the next sweep. Success → payment `refunded`, or `partially_refunded` when a fee was kept                                                                                                                           | `RefundWorker.Sweep`, `MidtransClient.DirectRefund`                |

To try a payment before driver accept exists, put a booking into `driver_accepted` by hand:
`UPDATE bookings SET status='driver_accepted', driver_id='<driver>', driver_accepted_at=now(), payment_due_by=now()+interval '3 min' WHERE id='<booking>';`
and set that driver's `availability` to `awaiting_payment`. Midtrans must reach the webhook, for example through a tunnel
to `/api/v1/webhooks/payments/midtrans` set as the notification URL in the Midtrans dashboard.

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
G-20 (T-11 SQL never run against PostgreSQL) is closed: the 15 cancel, payment, webhook and refund integration tests pass on a fresh database (2026-12-06).

| ID   | Kind        | What                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | Owner                          | Done when                                                                                                                                                                           |
| ---- | ----------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| G-2  | placeholder | Driver registration and `PUT /drivers/me/payout-account` validate the bank details but send them nowhere; `payout_account_ref` stays NULL, `PAYOUT_ACCOUNT_INVALID` is never returned                                                                                                                                                                                                                                                                                                                                              | Product owner (gateway choice) | The gateway client registers the account and the reference is stored; 422 mapped                                                                                                    |
| G-3  | decision    | No rate limiting (password spraying across accounts, lockout of a known email); every login costs one Argon2id hash. Places: any passenger can loop `/places/search` and `/places/{id}/entrances`, each a billed Google call (stopgap: per-API daily quotas and a budget alert on the Maps key's project; the app should debounce search-as-you-type). The payment webhook needs no token: unsigned requests each write a security log line (log flooding) and each signed one costs a Midtrans status call                                                                                                                                                                                                                     | Product owner / ops            | Limits decided (gateway or in-app) and added to register, login, login/2fa, totp/verify, refresh, bookings (incl. `GET .../tracking` and `POST .../passenger-location`, whose every call locks the booking row), places, webhooks (or the webhook restricted to Midtrans source IPs at the edge); also `POST /bookings/{id}/rating` (locks the booking and the driver row: matching skips that driver while it is locked), `GET /bookings/{id}/receipt` and `GET /me/bookings` (T-14 security review) |
| G-4  | decision    | Auth security minors accepted for now (MFA token reusable within 5 min, access token valid 15 min after logout, no maximum session age, AES-GCM without key version, `ACCOUNT_LOCKED` reveals accounts)                                                                                                                                                                                                                                                                                       | Product owner                  | Each item accepted in writing or built                                                                                                                                              |
| G-5  | decision    | `GET /api/v1/passengers/:id` is in no contract, needs no token and returns email and phone; since T-17 `GET /passengers/me` (`passenger_profile.yaml`, behind the token) replaces it, so it can be removed                                                                                                                                                                                                                                                                                                                                                                                                    | Product owner                  | Removed, or added to a contract behind `RequireAccessToken`                                                                                                                         |
| G-6  | placeholder | Fare seed `0002`: `min_fare`, `cancel_fee`, `commission_pct` and every motorbike value are placeholders (A1)                                                                                                                                                                                                                                                                                                                                                                                  | Product owner                  | Confirmed values in a new migration that closes the seeded rows (`valid_to`) and inserts the real ones                                                                              |
| G-7  | untested    | Never run against the real Google Routes API: no key was available when booking was built (2026-12-03). The client is tested against a stub server, the whole flow with a stub planner                                                                                                                                                                                                                                                                                                        | Developer of booking           | `POST /bookings` returns a route and fare with a real `GOOGLE_MAPS_API_KEY`, also for `TWO_WHEELER` in Indonesia                                                                    |
| G-8  | decision    | `503 MAPS_UNAVAILABLE` on `POST /bookings` is not in the booking contract (A2); ETA speeds 20/25 km/h are assumptions (A4)                                                                                                                                                                                                                                                                                                                                                                    | Product owner                  | Contract lists the 503, speeds confirmed or replaced by a traffic-aware ETA                                                                                                         |
| G-9  | deferred    | Booking flow beyond matching: driver accept/reject (with direct assignment of a booking already paid, no second payment), driver location updates and the 2-minute auto-offline, the 3-minute payment timeout job (reuse `releaseUnpaidReservation`), the 15-minute booking expiry (until then a `driver_accepted` booking paid after `expires_at` is refunded but its driver stays `awaiting_payment`), FCM pushes (`ride_offer`, `offer_withdrawn`, `booking_released`, `booking_assigned`) | Developer of booking           | Each endpoint or job built with its tests; every path that clears or replaces `driver_id` also clears `assigned_at` and `vehicle_id`, so a receipt never shows a driver the passenger did not get (T-14 security review) |
| G-10 | decision    | Driver search has no spatial index (haversine over all `available` drivers of the vehicle type)                                                                                                                                                                                                                                                                                                                                                                                               | Developer / ops                | Measured with production-like driver counts; PostGIS or a geo index added if needed                                                                                                 |
| G-11 | contract    | One active booking per passenger is built (`409 ACTIVE_BOOKING_EXISTS`, migration 0003), but the code is not yet in `passenger_booking.yaml`; drafts are not capped, so each one is still a billed Google call (security review T-7 I-2)                                                                                                                                                                                                                                                      | Product owner                  | Contract lists `ACTIVE_BOOKING_EXISTS` on `match`; a draft cap is decided together with G-3 rate limits                                                                             |
| G-12 | decision    | Privacy by repetition: stable driver IDs and 1-minute ETAs from several pickup points let a caller narrow down a driver's position; manual `match` accepts any driver ID and reveals availability (T-7 M-3, M-6)                                                                                                                                                                                                                                                                              | Product owner                  | Accepted in writing, or per-booking driver IDs / coarser ETAs, together with G-3 rate limits                                                                                        |
| G-13 | decision    | No service-area check: any coordinates are accepted and sent to Google; a route too long for `distance_km` gives `400 VALIDATION_ERROR` (T-7 M-4)                                                                                                                                                                                                                                                                                                                                             | Product owner                  | Service area (bounding box or region list) and a maximum route distance decided and checked before calling Google                                                                   |
| G-14 | contract | `409 INVALID_STATUS` on cancel (booking already `cancelled`, `expired` or `no_driver`) and on payment (ended booking) is not in `passenger_booking.yaml` / `passenger_payment.yaml` (T-11 D2, A2) | Product owner | Both contracts list `INVALID_STATUS` |
| G-15 | deferred | Xendit: `POST /webhooks/payments/xendit` answers `404 NOT_FOUND`; only Midtrans is built (T-11 A9) | Product owner | Xendit chosen and built, or removed from `system_payment_webhook.yaml` and `passenger_payment.yaml` |
| G-16 | deferred | The cancellation fee kept from a paid booking is not paid out to the driver (`payouts` is unused) | Developer of payouts | Payout built with the trip payout on `POST /bookings/{id}/complete`, including cancellation fees |
| G-17 | risk | An old Snap checkout stays open: when a new checkout overwrites the payment (D7) or the passenger cancels before paying. Paying the old order after a new one exists is only logged for a refund by hand (paying after cancel is refunded automatically) | Developer of payment | `PreparePayment` and `Cancel` expire the previous Snap order (`POST /v2/{order_id}/expire`, after commit), or refunds carry their own order ID so a superseded order is refunded automatically |
| G-18 | decision | `return_url` accepts any URI and goes to Snap as the page after checkout: a passenger can send a checkout link of their own booking that ends on a page of their choice (T-11 security review, Minor) | Product owner | The app's return URL schemes or hosts decided and enforced (`400 VALIDATION_ERROR` otherwise) |
| G-19 | untested | Midtrans was never called for real: client tested against a stub server only, from the Midtrans docs. Open for the sandbox: refund answer `406` read as "this refund key was refunded before" (treated as success), webhook delivery, the status answer per method | User (has the sandbox keys) | Sandbox run of plan D8: checkout paid → `assigned`; cancel after 2 min → partial refund `succeeded`; repeated refund key answers `406` |
| G-21 | untested | Places never called for real: Text Search, Place Details, Search Destinations (v4alpha) and Street View Static links are tested against stub servers built from the Google docs (2026-12-06) only. Open: whether Google answers 400 without an error reason for a malformed place ID (read as `PLACE_NOT_FOUND`) | User (has the Google demo project) | Both endpoints answer with a real `GOOGLE_MAPS_API_KEY` for a mall in BSD, and a `photo_url` loads with the Street View key and signing secret |
| G-22 | risk | Entrances use the Experimental `v4alpha` Search Destinations channel, the only one with Street View thumbnails; Google may change or drop it without notice | Developer of places | Thumbnails reach `/v4/` (switch `maps.DefaultDestinationsEndpoint`) or the photo source is replaced |
| G-23 | contract | Not in `passenger_places.yaml`: `400 VALIDATION_ERROR` for a bad `lat`/`lng` (one without the other, not a number, out of range) or `q` over 200 characters. Assumptions of plan T-12 to confirm: A1 20 km bias, 10 results; A4 malformed `place_id` → `404 PLACE_NOT_FOUND`; A5 entrance order, IDs and `Entrance N` labels; A6 `Photo: Google` attribution; A7 5 s timeout per Google call | Product owner | Contract lists the 400 (or the rules are dropped) and A1, A4–A7 are confirmed or replaced |
| G-24 | contract | `409 INVALID_STATUS` on `GET /bookings/{id}/tracking` before assignment (`draft`, `offering`, `driver_accepted`) is not in `passenger_tracking.yaml` (T-13 D1) | Product owner | The contract lists it |
| G-25 | deferred | `driver_location.heading` is always `null`: the driver location API (which sends `heading`) is not built and `drivers` has no column for it (T-13 D2) | Developer of driver availability | `POST /drivers/me/location` stores heading and tracking returns it |
| G-26 | decision | Tracking `eta_min` is straight-line distance at 20/25 km/h, not a road route; good enough while polling every 3–5 s would make a Routes call per poll too costly (T-13 A2, with G-8) | Product owner | Accepted, or a traffic-aware ETA cached per driver position |
| G-27 | deferred | Not built from `passenger_tracking.yaml` / the ERD: the WebSocket `/ws/bookings/{id}`, the Redis copy of the latest point of each side, the 90-day deletion of `trip_locations` (NFR-12), and the driver's `GET /bookings/{id}/passenger-location` (T-13 A7) | Developer of booking | Each built with its tests (the 90-day job before go-live) |
| G-29 | risk | `FieldCipher` encrypts without associated data: someone with write access to the database can swap `lat`/`lng` ciphertexts between rows or columns and they still decrypt, which weakens passenger points as no-show evidence (T-13 security review) | Developer of security | AES-GCM with associated data (table, column and row key), existing rows re-encrypted |
| G-30 | decision | Booking driver and vehicle are joined by `vehicles.driver_id`, not `bookings.vehicle_id` (`repository/booking.go` `bookingDriverFrom`); the same row today, since paid assignment sets `vehicle_id` from that join and a driver has one vehicle (T-10 review, accepted) | Developer of booking | The join uses `bookings.vehicle_id`, or before a driver can change vehicle. T-17 lets drivers change the vehicle, but in place (same row, A4), so both joins still give the same row; what changes is the row's content, see G-50 |
| G-31 | risk | The 6 `TestApplyPaymentEvent_*` integration tests use fixed transaction IDs and fail on a second run against the same database (event already recorded); only a fresh database gives a true result | Developer of payment | The tests use unique transaction IDs and pass twice in a row on one database |
| G-32 | risk | A payment that arrives after the booking's `expires_at` gets a full refund, but the booking stays `driver_accepted`/`draft` and cancellable, so `POST .../cancel` records a second full refund (only Midtrans' refund cap stops the money; the rejected refund is then logged as "refund by hand"). No test covers it (T-11 security review I-1) | Developer of payment | The late-payment branch ends the booking as `expired` (event row, driver released) in the same transaction, every refund is capped at amount minus pending/succeeded refunds, and an integration test shows one refund row |
| G-33 | risk | T-11 security Minors (review 2026-12-06): refund answers 401/403/404 are treated as permanent rejections, so a wrong or rotated Server Key fails every pending refund; release mode silently uses the Midtrans sandbox when `MIDTRANS_ENVIRONMENT` is unset; the 10 s gateway timeout equals the 10 s server write timeout; a status API answer that lags the signed `status_code` 200 is stored as pending and acknowledged; `return_url` accepts any scheme (`javascript:`, `data:`; see G-18), and the app must read the result from `GET /bookings/{id}`, not from the unsigned query parameters Snap adds | Developer of payment | Each item fixed with a test, or accepted in writing |
| G-34 | decision | `database.dbml` lost `totp_failed_attempts` and `totp_last_used_step` on `passengers` and `drivers` in 43a98e6; both columns are in `0001` and used by `repository/auth.go` (T-11 standards review) | Developer of payment | The four lines are back in the dbml |
| G-35 | decision | The WIB zone is defined twice: `dto/time.go` and `payment/midtrans.go` (with raw literals in the second) (T-11 standards review) | Developer of payment | One exported WIB location used by both |
| G-36 | decision | Midtrans-specific code sits in `model` (`midtrans*` status constants, `MidtransOutcome`, `MidtransNotification`, `ParseGatewayAmount`); `model` should hold only `PaymentOutcome`/`PaymentEvent` (T-11 standards review, medium confidence) | Developer of payment | Moved into `internal/payment`, at the latest when a second gateway (G-15) is built |
| G-37 | deferred | `POST /bookings/{id}/rating` and `GET /me/bookings` are shared with the Driver App (`driver_after_trip.yaml`, role read from the token) but only the passenger side is built, behind the passenger token: a driver token gets `401`. Not built: rating the passenger (passengers' `rating_avg`), driver history with payouts (T-14 D1) | Developer of driver trip | One middleware accepts either role's token and stores the role; rating and history branch on it, with tests for both roles |
| G-38 | contract | Not in `passenger_after_trip.yaml`: the fields of a `refunds[]` item (built as `amount`, `status`, `reason`, `created_at`), whether `total_paid` is net of refunds (built: minus succeeded refunds), which timestamp `date` is (built: `completed_at` / `cancelled_at`, WIB), and `400 VALIDATION_ERROR` for a bad `page`, `limit` or `status` on `GET /me/bookings` (T-14 D3, A5, A6) | Product owner | The contract defines the four, or the built behaviour is accepted in writing |
| G-39 | decision | The opening of a passenger booking read (`readSnapshot` transaction, `bookingForPassengerQuery`, not found → `ErrBookingNotFound`) is in three places: `GetBookingDetail`, `GetTracking`, `GetReceipt`. Not extracted in T-14, because it changes committed code (refactor only on request); the ownership filter itself has one home in `bookingForPassengerQuery` (T-14 standards review) | Developer of booking | One helper (e.g. `passengerBookingSnapshot`) used by all three, or the copies accepted; a fourth copy is not added |
| G-46 | decision | Email, phone and password change with the access token alone (D2, user decision 2026-12-09): someone holding a stolen access token (15 min) can change the email and the password and take the account over; the owner learns nothing (no mail, no code). T-17 security review | Product owner | Changing email, phone or password asks for the current password and/or an authenticator code, or the risk is accepted in writing by the product owner |
| G-47 | deferred | Profile photos are files in one volume (`ryde-photos`, D1): a second service instance does not see the files of the first, and the volume is not backed up by anything in this repository | Developer of profile / operations | Photos in object storage behind `service.PhotoStorage` (S3-compatible), or a single-instance deployment whose photo volume is backed up, documented |
| G-48 | deferred | A photo file can be left behind: a crash between saving the file and storing the link, or a failed delete of the old file (logged as `profile photo file left behind`) | Developer of profile | A sweep deletes files in `PROFILE_PHOTO_DIR` that no account links to and that are older than an hour, with a test |
| G-49 | decision | Photo links are public and cached for a year (A3): a removed or replaced photo stays in app and proxy caches, and anyone with the link could load it while it existed | Product owner | Accepted, or signed links that expire |
| G-50 | decision | The vehicle is replaced in place (A4): receipts and booking details of past trips show the new make, colour and plate, because bookings point to the one vehicle row | Developer of booking | Bookings keep a copy of the vehicle they were assigned with (or vehicle rows are versioned), with a test that a receipt keeps the trip's plate after `PUT /drivers/me/vehicle` |
| G-51 | deferred | The server's 10 s read and write timeouts also apply to photo uploads: 5 MiB over a slow mobile link (about 1 Mbit/s takes 40 s) fails | Developer of profile | The photo route gets its own longer read deadline (`http.ResponseController`), or the apps resize before upload and that is written down, tested on a throttled link |
| G-52 | deferred | A password change ends the refresh tokens, not the access tokens already issued: they work up to 15 more minutes (stateless JWT, A1) | Developer of auth | Access tokens carry a session version that `Authenticate` checks, or accepted |
| G-53 | deferred | A new email or phone is not verified (no code sent to it): a typo removes that way of logging in, and someone can claim an address they do not own | Product owner | A verification code to the new email or phone before it is stored, or accepted |
| G-54 | deferred | Decoding a 4000 × 4000 photo takes about 100 MB of memory and uploads have no rate limit, so a few parallel uploads can exhaust the 512 MB a container might have | Developer of profile | A limit on parallel decodes and on uploads per account, or a smaller pixel limit, checked with a load test |
