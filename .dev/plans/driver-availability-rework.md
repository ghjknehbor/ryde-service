# Plan: rework of the driver availability endpoints

Source: `api_contract/driver/driver_availability.yaml` (v3.0.0). Rework of commit `f3a3405`.
Scope: `PUT /api/v1/drivers/me/availability`, `GET /api/v1/drivers/me/status`,
`POST /api/v1/drivers/me/location`. Nothing else.

## Decisions (agreed 2026-12-09)

| #   | Decision                                                                                                                                                                                                                                                         |
| --- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| D1  | `PUT /availability` sets the requested state; it does not toggle. A request for the state the driver is already in is a 200 no-op: `online: true` in `available`, `offered`, `awaiting_payment` or `on_booking`, and `online: false` in `offline`. It returns the current status and `since`. |
| D2  | `403 DRIVER_SUSPENDED` only when a suspended driver goes online. Going offline is always allowed from `available`.                                                                                                                                                |
| D3  | The automatic switch to `offline` after 2 min without a location is out of scope (gap G-AV-1). Matching already skips drivers whose `last_seen_at` is older than 2 min.                                                                                                 |
| D4  | `POST /location` is accepted in every status except `offline` (`409 DRIVER_OFFLINE`). It updates only `drivers.last_lat`, `last_lng` and `last_seen_at`; nothing is written to `trip_locations` (gap G-AV-2).                                                       |
| D5  | Rate limit and 200 km/h check use the server clock: the gap is `now - last_seen_at`. `drivers` has no column for the last device `recorded_at`, so the device gap is not used. `recorded_at` must lie in [now - 2 min, now + 1 min], like the passenger location. |
| D6  | Contract error codes are new: `DRIVER_SUSPENDED` (403), `PENDING_OFFER` (409), `ACTIVE_BOOKING` (409), `DRIVER_OFFLINE` (409). The existing `ACTIVE_BOOKING_EXISTS` belongs to the passenger and is not reused.                                                       |
| D7  | `GET /status` fills the optional fields by status, as the contract says. `offered`: `offer_id`, `offer_expires_at`. `awaiting_payment`: `offer_id`, `booking_id`, `payment_due_by`. `on_booking`: `booking_id`. Every other field is `null`, never left out.       |

## Design

Same layering as passenger tracking: controller → service → store interface → repository.
The rules are pure functions in `model`, so they are unit-tested without a database.

| Layer      | File                                                   | Content                                                                                                                                                                                                                                       |
| ---------- | ------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| model      | `internal/model/driver_availability.go` (new)          | `DriverLocationMinInterval = 2 s`; `DriverState` (account status, availability, since, last position, last seen); `DriverStatusView`; `NextAvailability` (D1, D2); `CheckDriverLocation` (D4, D5); `StatusView` filtering by status (D7).            |
| model      | `internal/model/errors.go`                             | Keep `ErrDriverNotFound`, `ErrDriverSuspended`, `ErrDriverOffline`, `ErrPendingOffer`, `ErrActiveBooking` with user-facing messages; drop the unused `ErrDriverInvalidStatus`.                                                                   |
| httperror  | `internal/httperror/httperror.go`                      | Map the new errors to their status and code (D6); `ErrDriverNotFound` → 404 `NOT_FOUND`. A deleted driver with a valid token cannot happen normally.                                                                                       |
| service    | `internal/service/driver_availability.go` (new)        | `DriverAvailabilityService` with its own `DriverAvailabilityStore` interface and clock. Validates input, passes the model rules to the store as callbacks that run under the row lock.                                                       |
| repository | `internal/repository/driver_availability.go` (new)     | On `DriverRepository`: `GetDriverStatus`, `UpdateAvailability(id, decide)`, `RecordDriverLocation(id, check, point)`. `pgx.BeginFunc` plus `SELECT ... FOR UPDATE` on the driver row; `deleted_at IS NULL`; `ErrNoRows` → `ErrDriverNotFound`. Returns `model` types, never DTOs. |
| dto        | `internal/dto/driver.go`                               | Contract DTOs with string times via `dto.FormatTime`/`OptionalTime`; nullable fields without `omitempty`; request pointers for required fields (`lat: 0` is valid). No `uuid` import.                                                      |
| controller | `internal/controller/driver/availability-controller.go` | Rewritten on the `TrackingController` pattern: auth passed in, `middleware.UserID(c)`, `httperror.Write`/`WriteBinding`, `c.Status(204)`.                                                                                                     |
| wiring     | `internal/server/router.go`, `cmd/ryde-service/main.go` | `DriverAvailability` controller field, route registration, construction with `driverAuth`.                                                                                                                                                    |
| cleanup    | `internal/service/driver.go`, `internal/repository/driver.go` | Remove the friend's `driverRepo` field, `ToggleAvail`, `GetStatus`, `PostLocation` and the `dto` import from the repository.                                                                                                             |

`PUT` is one transaction: lock the driver row, decide with `NextAvailability`, update
`availability`, `availability_changed_at` and `updated_at` only when the state changes.
`POST /location` is one transaction: lock the row, check with `CheckDriverLocation`, update
`last_lat`, `last_lng`, `last_seen_at = now`, `updated_at`. Locking serializes parallel updates,
so two requests within 2 s cannot both pass.

## Steps and verification

1. Model rules and errors, with unit tests in `test/model`. Run `go test ./test/model/...`.
2. Service with a fake store, with tests in `test/service`. Run `go test ./test/service/...`.
3. Repository, with integration tests in `test/integration` (status per state, set availability, location, lock). Run `go test -tags integration ./test/integration/...` against the docker-compose database.
4. DTOs, controller, httperror mapping, with tests in `test/controller/driver` (status codes, error envelope, 204, binding errors, token required). Run `go test ./test/controller/...`.
5. Wiring and cleanup of the old code. Run `go build ./...`, `go vet ./...`, `gofmt -l .` and `go test ./...`.

## Gaps (out of scope)

- G-AV-1: automatic switch to `offline` after 2 min without location, and expiry of the pending offer (D3).
- G-AV-2: driver GPS trace in `trip_locations` during a trip (D4).
- G-AV-3: the driver accept endpoint that sets `awaiting_payment` (`driver_trip.yaml`) is not built yet; `GET /status` for that state is tested with seeded rows.
