# ryde-service

Backend service for the Ryde ride-hailing app. Go + [Gin](https://gin-gonic.com) + PostgreSQL ([pgx v5](https://github.com/jackc/pgx)).

## Run locally

Requires Go 1.27+ and Docker.

```powershell
docker compose up -d                 # PostgreSQL on :5432, applies ./migrations on first start
$env:DATABASE_URL = "postgres://postgres:postgres@localhost:5432/ryde?sslmode=disable"
go run ./cmd/ryde-service            # http://localhost:8080
```

| Env var        | Default | Notes                        |
| -------------- | ------- | ---------------------------- |
| `DATABASE_URL` | —       | Required                     |
| `PORT`         | `8080`  |                              |
| `GIN_MODE`     | `debug` | `debug`, `release` or `test` |

Try it (Windows PowerShell: `curl` is an alias there, so use `Invoke-RestMethod`):

```powershell
Invoke-RestMethod http://localhost:8080/health

$p = Invoke-RestMethod -Method Post http://localhost:8080/api/v1/passengers -ContentType "application/json" `
  -Body '{"email":"budi@example.com","phone":"0812-3456-789","fullName":"Budi","password":"s3cret-pass","consentVersion":"2026-12"}'
Invoke-RestMethod "http://localhost:8080/api/v1/passengers/$($p.id)"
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
```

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
  model/                   domain structs and domain errors
  security/                password hashing (Argon2id)
migrations/                ERD (database.dbml) and SQL migrations, append-only
```

`internal/` is enforced by the Go compiler: nothing outside this module can import it.

### Coming from Spring Boot

| Spring Boot                  | Here                                                          |
| ---------------------------- | ------------------------------------------------------------- |
| `@RestController`            | `handler/passenger.go`: bind → call service → write JSON      |
| `@Service`                   | `service/passenger.go`: business rules, no Gin, no SQL        |
| `@Repository` / JPA          | `repository/passenger.go`: plain SQL with pgx                 |
| `@Entity`                    | `model/passenger.go`: plain struct, no annotations            |
| DTO + `@Valid`               | `dto/passenger.go` with `binding:"..."` tags                  |
| `@ControllerAdvice`          | `writeError` in the handler maps `model.Err*` to status codes |
| `@Autowired`, component scan | Constructors called by hand in `main.go`                      |
| `application.yml`            | `config.Load()` from env vars                                 |
| Mockito                      | Small hand-written fakes that satisfy an interface            |

Go idioms used:

- **Interfaces belong to the consumer.** `service.PassengerStore` is declared in the service package and `handler.PassengerUseCase` in the handler package. Implementations never say `implements`; any type with the right methods fits. That is how tests swap in fakes.
- **Accept interfaces, return structs.** Constructors return concrete types (`*PassengerService`).
- **Errors are values.** Domain errors are sentinel values checked with `errors.Is`; no exceptions.
- **`context.Context` flows from the request down to SQL**, so a cancelled request cancels its query.

### Adding a feature (e.g. driver)

1. Tables already exist in `0001_init_schema.sql`; schema changes go in a new `migrations/000N_xxx.sql`
2. `model/driver.go` (+ errors in `model/errors.go`)
3. `repository/driver.go`
4. `service/driver.go` with its `DriverStore` interface, plus `driver_test.go`
5. `dto/driver.go`, `handler/driver.go` with `RegisterRoutes`, plus `driver_test.go`
6. Add the handler to `server.Handlers` and wire it in `main.go`
