# ryde-service

Backend service for the Ryde ride-hailing app. Go + [Gin](https://gin-gonic.com) + PostgreSQL ([pgx v5](https://github.com/jackc/pgx)).

## Run locally

Requires Go 1.27+ and Docker.

```powershell
docker compose up -d                 # PostgreSQL on :5432, applies ./migrations on first start
$env:DATABASE_URL = "postgres://postgres:postgres@localhost:5432/ryde?sslmode=disable"
go run ./cmd/ryde-service            # http://localhost:8080
```

| Env var        | Default | Notes                          |
| -------------- | ------- | ------------------------------ |
| `DATABASE_URL` | —       | Required                       |
| `PORT`         | `8080`  |                                |
| `GIN_MODE`     | `debug` | `debug`, `release` or `test`   |

Try it:

```powershell
curl http://localhost:8080/health
curl -X POST http://localhost:8080/api/v1/riders -H "Content-Type: application/json" -d '{\"name\":\"Budi\",\"phone\":\"+628123456789\"}'
curl http://localhost:8080/api/v1/riders/<id>
```

New migration on an existing database: `docker compose exec -T postgres psql -U postgres -d ryde < migrations/000N_xxx.sql`.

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
  handler/                 HTTP layer, one file per feature (rider.go, ...)
  dto/                     request/response JSON shapes
  service/                 business logic
  repository/              SQL data access
  model/                   domain structs and domain errors
migrations/                SQL migrations, append-only
```

`internal/` is enforced by the Go compiler: nothing outside this module can import it.

### Coming from Spring Boot

| Spring Boot                      | Here                                                            |
| -------------------------------- | --------------------------------------------------------------- |
| `@RestController`                | `handler/rider.go`: bind → call service → write JSON            |
| `@Service`                       | `service/rider.go`: business rules, no Gin, no SQL              |
| `@Repository` / JPA              | `repository/rider.go`: plain SQL with pgx                       |
| `@Entity`                        | `model/rider.go`: plain struct, no annotations                  |
| DTO + `@Valid`                   | `dto/rider.go` with `binding:"..."` tags                        |
| `@ControllerAdvice`              | `writeError` in the handler maps `model.Err*` to status codes   |
| `@Autowired`, component scan     | Constructors called by hand in `main.go`                        |
| `application.yml`                | `config.Load()` from env vars                                   |
| Mockito                          | Small hand-written fakes that satisfy an interface              |

Go idioms used:

- **Interfaces belong to the consumer.** `service.RiderStore` is declared in the service package and `handler.RiderUseCase` in the handler package. Implementations never say `implements`; any type with the right methods fits. That is how tests swap in fakes.
- **Accept interfaces, return structs.** Constructors return concrete types (`*RiderService`).
- **Errors are values.** Domain errors are sentinel values checked with `errors.Is`; no exceptions.
- **`context.Context` flows from the request down to SQL**, so a cancelled request cancels its query.

### Adding a feature (e.g. driver)

1. `migrations/000N_create_drivers.sql`
2. `model/driver.go` (+ errors in `model/errors.go`)
3. `repository/driver.go`
4. `service/driver.go` with its `DriverStore` interface, plus `driver_test.go`
5. `dto/driver.go`, `handler/driver.go` with `RegisterRoutes`, plus `driver_test.go`
6. Add the handler to `server.Handlers` and wire it in `main.go`
