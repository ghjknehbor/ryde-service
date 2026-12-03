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

Known gaps (untested SQL, payout gateway, rate limiting, accepted security trade-offs): [docs/gaps.md](docs/gaps.md).

## Architecture: "MVC" in Go

A JSON API has no View, so this is a layered pattern: **handler → service → repository**, with shared domain types in `model`.

```
cmd/ryde-service/main.go   entry point and wiring (composition root)
internal/
  config/                  env-based configuration
  database/                pgx connection pool
  server/                  Gin engine, middleware, route registration
  handler/                 HTTP layer, one file per feature (passenger.go, ...)
  dto/                     request/response JSON shapes
  service/                 business logic
  repository/              SQL data access
  model/                   one struct per table (auth tables as views in auth.go), every DB enum, domain errors (the only model package)
  security/                Argon2id hashing, JWT, TOTP, AES-GCM field encryption, random codes
migrations/                ERD (database.dbml) and SQL migrations, append-only
test/                      tests, one folder per internal package (external <pkg>_test packages)
  integration/             repository SQL against PostgreSQL (-tags integration)
```

`internal/` is enforced by the Go compiler: nothing outside this module can import it.

### Coming from Spring Boot

| Spring Boot                  | Here                                                              |
| ---------------------------- | ----------------------------------------------------------------- |
| `@RestController`            | `handler/passenger.go`: bind → call service → write JSON          |
| `@Service`                   | `service/passenger.go`: business rules, no Gin, no SQL            |
| `@Repository` / JPA          | `repository/passenger.go`: plain SQL with pgx                     |
| `@Entity`                    | `model/passenger.go`: plain struct, no annotations                |
| DTO + `@Valid`               | `dto/passenger.go` with `binding:"..."` tags                      |
| `@ControllerAdvice`          | `writeError` in the handler maps `model.Err*` to status codes     |
| `@Autowired`, component scan | Constructors called by hand in `main.go`                          |
| `application.yml`            | `config.Load()` from env vars, `.env` loaded first for local runs |
| Mockito                      | Small hand-written fakes that satisfy an interface                |

Go idioms used:

- **Interfaces belong to the consumer.** `service.PassengerStore` is declared in the service package and `handler.PassengerUseCase` in the handler package. Implementations never say `implements`; any type with the right methods fits. That is how tests swap in fakes.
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
| Request bodies are capped at 64 KiB; validation errors name the JSON fields, never Go types                                                                                                                         | `handler/middleware.go`, `handler/errors.go`                                   |

### Adding a feature (e.g. booking)

1. Tables already exist in `0001_init_schema.sql`; schema changes go in a new `migrations/000N_xxx.sql`
2. The types already exist (`model/booking.go`, `model/offer.go`, enums in `model/enums.go`); add new errors in `model/errors.go`, mapped to a code in `handler/errors.go`. A new DB enum value goes in `enums.go` too: `test/model/enums_test.go` fails until both agree
3. `repository/booking.go`
4. `service/booking.go` with its `BookingStore` interface, plus `test/service/booking_test.go`
5. `dto/booking.go`, `handler/booking.go` with `RegisterRoutes`, plus `test/handler/booking_test.go`; protect routes with `handler.RequireAccessToken`
6. Add the handler to `server.Handlers` and wire it in `main.go`
