-- Passenger location sharing while waiting for pickup (passenger_tracking.yaml, plan T-13).
-- accuracy_m: accuracy reported by the phone (in the ERD, missing from 0001).
-- received_at: server time a point arrived. recorded_at is the phone's clock and cannot be trusted
-- for the "one passenger update per 5 s" limit, so the limit is checked against received_at.
-- trip_locations_trace_idx (ERD name) replaces the 0001 index: the latest point of one side of a
-- booking is read on every update.
BEGIN;

ALTER TABLE trip_locations
ADD COLUMN accuracy_m NUMERIC(6, 1),
ADD COLUMN received_at TIMESTAMPTZ NOT NULL DEFAULT now ();

DROP INDEX trip_locations_booking_id_recorded_at_idx;

CREATE INDEX trip_locations_trace_idx ON trip_locations (booking_id, actor_type, recorded_at);

COMMIT;
