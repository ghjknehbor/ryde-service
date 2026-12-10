# Plan: route polyline for the driver (T-19)

Source: `api_contract/driver/driver_trip.yaml` (v3.1.0) and `passenger_booking.yaml` (`RouteDto.polyline`).

Goal: the Driver App gets an encoded route polyline it can draw, like the passenger does after `POST /bookings`.

## Today

- The passenger gets the polyline once, in the `POST /bookings` response. `BookingService.CreateDraft` gets it
  from `maps.RoutesClient.ComputeRoute` (Google Routes API, pickup to destination, by vehicle type).
- The polyline is **not stored** (`model.Route.Polyline`: "returned on create only, never stored"). The booking keeps
  only `distance_km` and `duration_min`.
- `GET /drivers/me/current-booking` (`CurrentBookingResponseDto`) has no `route` at all.
  `GET /drivers/me/offers/current` has `route` (`RouteDto`: distance and duration only, "Pickup to destination").

## Endpoint: `GET /drivers/me/current-booking` is the right place

The app calls it after the `booking_assigned` push and whenever `GET /drivers/me/status` says `on_booking`
(for example after an app restart). It is the data for the trip screen, so the driver can always get the route
back from it. The offer endpoint is only for the 60-second accept/reject screen; adding the polyline there is
optional (see Q3).

## Design

1. **Store the polyline on the booking when the draft is created** (Q1 option A).
   - Migration `0005_booking_route_polyline.sql`: `ALTER TABLE bookings ADD COLUMN route_polyline TEXT;`
     (nullable: bookings made before this have none). Update `migrations/database.dbml`.
   - `model.Booking` gets `RoutePolyline *string`. `BookingService.CreateDraft` sets it from the route.
     `repository/booking.go` adds the column to the insert. Change the comments that say "never stored".
2. **Return it from current-booking.**
   - `repository/driver_trip.go` `CurrentBooking` selects `distance_km, duration_min, route_polyline`.
   - `dto.CurrentBookingResponse` gets `Route dto.RouteResponse` (`distance_km`, `duration_min`, `polyline`).
     The controller fills it from the booking.
3. **Contract.** `driver_trip.yaml` goes to 3.2.0: `CurrentBookingResponseDto.route` (new `TripRouteDto` with
   `polyline: [string, "null"]`, so the offer's `RouteDto` stays unchanged). Update the "returned by
   `POST /bookings` only" text in `passenger_booking.yaml` so it also mentions where the driver gets it.
4. **Tests** (no review agents):
   - `test/controller/driver/trip-controller_test.go`: 200 body with `route` and `polyline`, and with `polyline: null`.
   - `test/service/booking_test.go`: the draft keeps the planner's polyline on the booking.
   - `test/integration/trip_flow_test.go` (or `booking_flow_test.go`): create a booking, pay, assign, then
     `GET /drivers/me/current-booking` returns the same polyline as `POST /bookings`.
   - Run `go build ./...`, `go vet ./...` and `go test ./...` (integration tests as the project already runs them).

## Questions

- **Q1 Where the polyline comes from.** A: store it at draft creation (one Google call, the same route the
  passenger saw and the fare was based on, current-booking never fails because of Google). B: call the Routes API
  on every current-booking call (no migration, but a paid call each time and the endpoint fails or loses the
  route when Google is down).
- **Q2 Which route.** Pickup to destination only (like the passenger), or also driver location to pickup while
  the booking is `assigned` or `arrived` (that one needs a live Routes call, because the driver moves)?
- **Q3 Offer screen.** Also add the polyline to `GET /drivers/me/offers/current`, or current-booking only?

## Decisions

| #   | Decision                                                                              | Status           |
| --- | ------------------------------------------------------------------------------------- | ---------------- |
| D1  | Q1: store the polyline on the booking at draft creation (`bookings.route_polyline`). | user, 2026-12-10 |
| D2  | Q2: pickup to destination only.                                                       | user, 2026-12-10 |
| D3  | Q3: current-booking only; the offer is unchanged.                                     | user, 2026-12-10 |
