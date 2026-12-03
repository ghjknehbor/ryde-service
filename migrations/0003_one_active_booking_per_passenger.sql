-- A passenger has at most one active booking: from matching (offering) until the trip ends.
-- Drafts are not limited; matching a second booking while one is active is refused with
-- 409 ACTIVE_BOOKING_EXISTS. The service checks this under the booking lock; this index is the
-- database guarantee when two bookings of one passenger are matched at the same moment.
-- Security review T-7, finding I-2: stops one account from keeping every nearby driver offered.
BEGIN;

CREATE UNIQUE INDEX bookings_one_active_per_passenger_idx ON bookings (passenger_id)
WHERE
  status IN (
    'offering',
    'driver_accepted',
    'assigned',
    'arrived',
    'in_trip'
  );

COMMIT;
