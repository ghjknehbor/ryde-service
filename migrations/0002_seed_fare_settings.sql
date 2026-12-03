-- Seed the current fare settings, one row per vehicle type.
--
-- Car base, per-km, per-minute and booking-fee values are the placeholder fare settings of
-- api_contract/passenger/passenger_booking.yaml (base 8,000, 3,000 per km, 300 per minute,
-- booking fee 2,000). PLACEHOLDER: every value marked "TODO confirm" waits for the business to
-- confirm it; see README "Known gaps" G-6.
-- Fares change by inserting a new row and closing the old one (valid_to); never update a row
-- that bookings already reference.
--
-- Idempotent on the business key: a vehicle type that already has a current row
-- (valid_to IS NULL) is skipped.
BEGIN;

INSERT INTO
  fare_settings (
    vehicle_type,
    base_fare,
    per_km,
    per_min,
    min_fare,
    booking_fee,
    cancel_fee,
    commission_pct,
    valid_from
  )
SELECT
  seed.vehicle_type::vehicle_type,
  seed.base_fare,
  seed.per_km,
  seed.per_min,
  seed.min_fare,
  seed.booking_fee,
  seed.cancel_fee,
  seed.commission_pct,
  TIMESTAMPTZ '2026-01-01 00:00:00+07'
FROM
  (
    VALUES
      -- min_fare, cancel_fee, commission_pct: TODO confirm
      ('car', 8000, 3000, 300, 10000, 2000, 5000, 20.00),
      -- every motorbike value: TODO confirm
      ('motorbike', 4000, 2000, 150, 8000, 1000, 3000, 20.00)
  ) AS seed (
    vehicle_type,
    base_fare,
    per_km,
    per_min,
    min_fare,
    booking_fee,
    cancel_fee,
    commission_pct
  )
WHERE
  NOT EXISTS (
    SELECT
      1
    FROM
      fare_settings f
    WHERE
      f.vehicle_type = seed.vehicle_type::vehicle_type
      AND f.valid_to IS NULL
  );

COMMIT;
