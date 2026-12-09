# Plan: driver trip endpoints (T-18)

Source: `api_contract/driver/driver_trip.yaml` (v3.1.0), the Driver Trip part. Read together with
`passenger_booking.yaml` (status machine, shared cancel), `passenger_tracking.yaml` (passenger location),
`passenger_payment.yaml` / webhook (paid re-match), `passenger_after_trip.yaml` (receipt, rating).

Scope: `GET /drivers/me/current-booking`, `GET /bookings/{id}/passenger-location`, `POST /bookings/{id}/arrived`,
`POST /bookings/{id}/start`, `POST /bookings/{id}/complete`, `POST /bookings/{id}/cancel` (driver side), plus the
side effects the passenger flow was waiting for. Not in scope: driver after trip (`driver_after_trip.yaml`, G-37),
FCM pushes (no push infrastructure exists, G-9), the expiry/timeout jobs of G-9.

## Flow (from the contracts)

```
driver_accepted ──payment──▶ assigned ──arrived (≤100 m)──▶ arrived ──start──▶ in_trip ──complete (≤300 m | got off early)──▶ completed
                                 │                            │                                    driver available, payout pending
                                 └──── driver cancel ─────────┘
driver cancel, driver_accepted (unpaid): automatic → offering (next driver), manual → draft (driver_cancelled)
driver cancel, assigned/arrived (paid):  → offering, automatic, rematching: true (nobody → no_driver + full refund, existing worker)
driver cancel, passenger_no_show:        arrived + 5 min only → cancelled, fee per decision Q1
```

The driver of every `{booking_id}` call is the booking's `driver_id`; any other booking (also one the driver
cancelled, since that clears `driver_id`) is `404 BOOKING_NOT_FOUND`.

## Decisions

| #   | Decision                                                                                                                                                                                                                                                                  | Status           |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------- |
| D1  | `passenger_no_show`: no fee. The booking is `cancelled` and a paid amount is refunded in full (refund reason `driver_cancel`).                                                                                                                                            | user, 2026-12-09 |
| D2  | No payouts for cancellation fees; only a completed trip creates a payout. G-16 stays open.                                                                                                                                                                                | user, 2026-12-09 |
| D3  | `passenger_got_off_early`: the fare is unchanged; the payout is on the full fare.                                                                                                                                                                                         | user, 2026-12-09 |
| D4  | Build the driver GPS trace: while the driver has a booking in `assigned`, `arrived` or `in_trip`, each accepted `POST /drivers/me/location` point is also written to `trip_locations` (`actor_type driver`, lat/lng encrypted, `received_at` = server time). Closes G-41. | user, 2026-12-09 |

## Assumptions (taken unless you object)

| #   | Assumption                                                                                                                                                                                                                                                                                                                                                                                                          |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A1  | `POST /bookings/{id}/cancel` stays one route: a new middleware accepts a passenger **or** driver access token and stores the role; a shared controller in `controller/booking/` dispatches to the passenger or driver use case. The route leaves `passenger.BookingController`. Passenger behaviour unchanged.                                                                                                      |
| A2  | Distance checks use the `lat`/`lng` of the request body (haversine, `model.DistanceKM`), not `drivers.last_*`. `distance_m` in `TOO_FAR_FROM_PICKUP` is rounded to whole metres.                                                                                                                                                                                                                                    |
| A3  | Driver cancel reasons: `driver_emergency`, `vehicle_problem`, `unsafe_situation`, `passenger_no_show` (enum `cancel_reason`). Missing/blank → `400 REASON_REQUIRED`; a passenger reason → `400 VALIDATION_ERROR`.                                                                                                                                                                                                   |
| A4  | `passenger_no_show` while `assigned` or `driver_accepted` (no arrival yet) → `409 INVALID_STATUS` (not in the contract). In `arrived` before `arrived_at + 5 min` → `422 NO_SHOW_TOO_EARLY` with `no_show_allowed_from`.                                                                                                                                                                                            |
| A5  | Driver cancel status errors: `in_trip`/`completed` → `409 CANNOT_CANCEL_IN_TRIP`; ended → `409 INVALID_STATUS` (as the passenger cancel).                                                                                                                                                                                                                                                                           |
| A6  | A driver cancel clears `driver_id`, `vehicle_id`, `driver_accepted_at`, `payment_due_by`, `assigned_at`, `arrived_at` (G-9 done-when), writes a `cancellations` row (`cancelled_by driver`), withdraws nothing (no pending offer exists then), sets the driver `available`. The driver is never offered this booking again (existing `eligibleDriversQuery` rule). A re-matched manual booking becomes `automatic`. |
| A7  | Payout on complete: `gross = fare_total`, `booking_fee = bookings.booking_fee`, `commission = round_half_up((gross − booking_fee) × commission_pct / 100)` of the booking's own fare setting, `net = gross − booking_fee − commission`; status `pending`. Nothing is sent anywhere (no payout account, G-2).                                                                                                        |
| A8  | `passenger-location`: latest passenger point whose `received_at` is within 60 s; `updated_at` = `received_at`; `distance_to_pickup_m` rounded. Otherwise `sharing: false` and the other fields `null`.                                                                                                                                                                                                              |
| A9  | `current-booking`: the driver's booking in `assigned`, `arrived` or `in_trip` (at most one: the driver is `on_booking` once). `pickup.place_name` and photo fields `null` as in the offer (G-45).                                                                                                                                                                                                                   |
| A10 | Each transition is one transaction: lock booking (by id **and** driver_id), then driver, then payment; a `booking_events` row with `actor_type driver`. Status checks run under the lock, so a parallel passenger cancel and driver start serialize.                                                                                                                                                                |
| A11 | Gap IDs of this work start at G-56.                                                                                                                                                                                                                                                                                                                                                                                 |

## Design

Same layering as the offer work (T-16): controller → service (with its store interface, clock) → repository,
rules as pure functions in `model`.

| Layer          | File                                                                                        | Content                                                                                                                                                                                                                                                                                                                                                                                            |
| -------------- | ------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| model          | `model/trip.go` (new)                                                                       | `ArrivalRadiusM = 100`, `CompletionRadiusM = 300`, `NoShowWait = 5 min`, `PassengerSharingFresh = 60 s`; `CheckArrival`, `CheckStart`, `CheckCompletion`, `CheckDriverCancel` (status + no-show rules), `DriverCancelOutcome` (draft / offering / cancelled, rematching), `CalculatePayout`; `CurrentBooking`, `TripStep` result types; error types carrying `distance_m` / `no_show_allowed_from` |
| model          | `model/errors.go`                                                                           | `ErrTooFarFromPickup`, `ErrTooFarFromDestination`, `ErrNoShowTooEarly`, `ErrReasonRequired`                                                                                                                                                                                                                                                                                                        |
| httperror, dto | `httperror.go`, `dto/error.go`                                                              | new codes; `distance_m`, `no_show_allowed_from` in `ErrorBody` (omitempty)                                                                                                                                                                                                                                                                                                                         |
| middleware     | `middleware.go`                                                                             | `RequireAnyAccessToken(map[Role]Authenticator)`, `Role(c)`                                                                                                                                                                                                                                                                                                                                         |
| repository     | `repository/driver_trip.go` (new)                                                           | `DriverTripRepository`: `CurrentBooking`, `PassengerLocation` (latest point), `Arrive`, `Start`, `Complete` (+ payout, driver available), `Cancel` (three outcomes). Reuses `releaseDriver`, `insertEvent`, `backToDraft`-like helpers, `paidPayment`, `insertRefund`, `latestTripLocation`                                                                                                        |
| service        | `service/driver_trip.go` (new)                                                              | `DriverTripService`: id/reason/coordinate validation, decrypts the passenger point (shared with `TrackingService`), builds the decisions run under the lock                                                                                                                                                                                                                                        |
| controller     | `controller/driver/trip-controller.go` (new), `controller/booking/cancel-endpoint.go` (new) | routes; cancel dispatch by role                                                                                                                                                                                                                                                                                                                                                                    |
| wiring         | `server/router.go`, `main.go`                                                               | new controllers                                                                                                                                                                                                                                                                                                                                                                                    |

## Steps and verification

1. Model rules + unit tests (`go test ./test/model/...`).
2. Repository + integration tests per transition and per cancel outcome (`go test -tags integration ./test/integration/`).
3. Service + fake-store tests (`go test ./test/service/...`).
4. Middleware, DTOs, controllers + controller tests (`go test ./test/controller/... ./test/server/...`).
5. **Full-flow test** (priority): HTTP over the real routers and DB — passenger creates and matches, driver accepts,
   payment webhook (stub gateway) assigns, driver current-booking → passenger shares location → driver reads it →
   arrived → start → complete; then passenger tracking, receipt and rating. Plus flows for each driver cancel:
   before payment (auto/manual), after payment (re-match by the worker, then a second driver finishes the trip, and
   the no-driver refund), no-show (too early, then allowed).
6. `go build ./...`, `go vet ./...`, `staticcheck ./...`, `go test ./...`, the integration suite; a boot run against
   `go run ./cmd/ryde-service`. README sections and gap register updated. Changes staged, not committed.

## Outcome (2026-12-09)

All six steps done. Deviations from the design above:

- The shared cancel controller is `controller/booking/cancel-controller.go` (`booking.CancelController`), named like
  the other controller files, not `cancel-endpoint.go`.
- The passenger-point decryption and the coordinate encryption moved from `TrackingService` methods to package
  functions in `service/tracking.go` (`decryptTripLocation`, `encryptPosition`), so the driver trip and the driver
  trace use the same code. `NewDriverAvailabilityService` takes the field cipher (D4).
- The passenger cancel tests moved from `test/controller/passenger/booking-controller_test.go` to
  `test/controller/booking/cancel-controller_test.go`, with the route.

New gaps G-56 (contract codes), G-57 (payouts never sent), G-58 (no pushes / arrival notice), G-59 (trusted driver
coordinates). G-41 closed; G-9 and G-27 no longer list the trip endpoints.
