-- Route polyline for the driver (driver_trip.yaml 3.2.0, GET /drivers/me/current-booking).
-- route_polyline: the encoded polyline (pickup to destination) of the route calculated when the
-- draft is created, the same route the passenger got from POST /bookings and the fare is based on.
-- Nullable, so adding it is backward compatible: bookings created before this migration have none.
BEGIN;

ALTER TABLE bookings
ADD COLUMN route_polyline TEXT;

COMMIT;
