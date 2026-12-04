-- Ryde initial schema, generated from migrations/database.dbml.
--
-- Additions beyond the DBML (agreed with the team):
--   * CHECK constraints for rules the DBML keeps in notes
--     (exactly one owner, stars 1-5, seats per vehicle type, non-negative money).
--   * Indexes on foreign keys the DBML leaves unindexed:
--     bookings.vehicle_id, bookings.fare_setting_id, payment_webhook_events.payment_id,
--     refunds.payment_id, payouts.booking_id.
--   * Partial unique indexes ride_offers_pending_booking_idx and ride_offers_pending_driver_idx
--     (at most one pending offer per booking and per driver; the DBML states this in a note).
--
-- Money is whole rupiah (IDR) in BIGINT. Columns marked (enc) hold application-level
-- ciphertext (AES-256-GCM, base64). gen_random_uuid() is built into PostgreSQL 13+.
-- Append-only: never edit this file once applied; add 0002_... for changes.
BEGIN;

-- ============================================================ Enums
CREATE TYPE driver_status AS ENUM ('active', 'suspended');

CREATE TYPE vehicle_type AS ENUM ('car', 'motorbike');

CREATE TYPE driver_availability AS ENUM (
  'offline',
  'available',
  'offered',
  'awaiting_payment',
  'on_booking'
);

CREATE TYPE match_method AS ENUM ('automatic', 'manual');

CREATE TYPE match_result AS ENUM (
  'driver_rejected',
  'driver_no_response',
  'driver_cancelled',
  'payment_timeout'
);

CREATE TYPE offer_status AS ENUM ('pending', 'accepted', 'rejected', 'expired', 'withdrawn');

CREATE TYPE booking_status AS ENUM (
  'draft',
  'offering',
  'driver_accepted',
  'assigned',
  'arrived',
  'in_trip',
  'completed',
  'expired',
  'no_driver',
  'cancelled'
);

CREATE TYPE actor_type AS ENUM ('passenger', 'driver', 'system');

CREATE TYPE payment_gateway AS ENUM ('xendit', 'midtrans');

CREATE TYPE payment_status AS ENUM (
  'pending',
  'paid',
  'failed',
  'expired',
  'refunded',
  'partially_refunded'
);

CREATE TYPE payout_status AS ENUM ('pending', 'processing', 'paid', 'failed');

CREATE TYPE refund_status AS ENUM ('pending', 'succeeded', 'failed');

CREATE TYPE cancel_reason AS ENUM (
  'passenger_changed_mind',
  'driver_emergency',
  'vehicle_problem',
  'unsafe_situation',
  'passenger_no_show'
);

-- ============================================================ Accounts
-- Passenger (customer) accounts. JWT role PASSENGER.
CREATE TABLE passengers (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  email VARCHAR(150) NOT NULL UNIQUE,
  phone VARCHAR(30) NOT NULL UNIQUE, -- normalized +62
  full_name VARCHAR(150) NOT NULL,
  profile_photo_url VARCHAR(500),
  password_hash VARCHAR(255) NOT NULL, -- Argon2id encoded hash
  totp_secret VARCHAR(255), -- (enc)
  totp_enabled_at TIMESTAMPTZ,
  totp_failed_attempts SMALLINT NOT NULL DEFAULT 0, -- wrong codes while confirming setup; 5 means start setup again
  totp_last_used_step BIGINT, -- unix/30 of the last accepted code; this step or older is a replay
  biometric_public_key VARCHAR(512),
  biometric_registered_at TIMESTAMPTZ,
  device_id VARCHAR(120),
  rating_avg NUMERIC(3, 2),
  rating_count INTEGER NOT NULL DEFAULT 0,
  failed_login_count SMALLINT NOT NULL DEFAULT 0,
  locked_until TIMESTAMPTZ,
  consent_version VARCHAR(20) NOT NULL,
  consent_at TIMESTAMPTZ NOT NULL,
  last_login_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  deleted_at TIMESTAMPTZ -- soft delete
);

CREATE INDEX passengers_active_idx ON passengers (id, deleted_at);

-- Driver accounts. JWT role DRIVER.
CREATE TABLE drivers (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  email VARCHAR(150) NOT NULL UNIQUE,
  phone VARCHAR(30) NOT NULL UNIQUE,
  full_name VARCHAR(150) NOT NULL,
  profile_photo_url VARCHAR(500),
  password_hash VARCHAR(255) NOT NULL,
  totp_secret VARCHAR(255), -- (enc)
  totp_enabled_at TIMESTAMPTZ,
  totp_failed_attempts SMALLINT NOT NULL DEFAULT 0,
  totp_last_used_step BIGINT,
  biometric_public_key VARCHAR(512),
  biometric_registered_at TIMESTAMPTZ,
  device_id VARCHAR(120),
  licence_number VARCHAR(255) NOT NULL, -- (enc)
  status driver_status NOT NULL DEFAULT 'active', -- account status, not the offer state
  payout_account_ref VARCHAR(100),
  availability driver_availability NOT NULL DEFAULT 'offline', -- offer state machine (API field driver_status)
  availability_changed_at TIMESTAMPTZ,
  last_lat NUMERIC(9, 6),
  last_lng NUMERIC(9, 6),
  last_seen_at TIMESTAMPTZ,
  rating_avg NUMERIC(3, 2),
  rating_count INTEGER NOT NULL DEFAULT 0,
  failed_login_count SMALLINT NOT NULL DEFAULT 0,
  locked_until TIMESTAMPTZ,
  consent_version VARCHAR(20) NOT NULL,
  consent_at TIMESTAMPTZ NOT NULL,
  last_login_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  deleted_at TIMESTAMPTZ
);

CREATE INDEX drivers_matchable_idx ON drivers (status, availability);

CREATE INDEX drivers_active_idx ON drivers (id, deleted_at);

-- One vehicle per driver.
CREATE TABLE vehicles (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  driver_id UUID NOT NULL UNIQUE REFERENCES drivers (id),
  vehicle_type vehicle_type NOT NULL,
  make VARCHAR(60) NOT NULL,
  model VARCHAR(60) NOT NULL,
  colour VARCHAR(30) NOT NULL,
  year SMALLINT NOT NULL,
  plate_number VARCHAR(15) NOT NULL UNIQUE,
  seats SMALLINT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT vehicles_seats_chk CHECK (
    (
      vehicle_type = 'motorbike'
      AND seats = 1
    )
    OR (
      vehicle_type = 'car'
      AND seats BETWEEN 1 AND 6
    )
  )
);

-- 8 single-use backup codes issued after authenticator setup.
CREATE TABLE backup_codes (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  passenger_id UUID REFERENCES passengers (id),
  driver_id UUID REFERENCES drivers (id),
  code_hash VARCHAR(255) NOT NULL,
  used_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT backup_codes_one_owner_chk CHECK (num_nonnulls (passenger_id, driver_id) = 1)
);

CREATE INDEX backup_codes_passenger_id_idx ON backup_codes (passenger_id);

CREATE INDEX backup_codes_driver_id_idx ON backup_codes (driver_id);

-- Only token hashes are stored.
CREATE TABLE refresh_tokens (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  passenger_id UUID REFERENCES passengers (id),
  driver_id UUID REFERENCES drivers (id),
  token_hash VARCHAR(255) NOT NULL UNIQUE,
  device_id VARCHAR(120),
  expires_at TIMESTAMPTZ NOT NULL,
  revoked_at TIMESTAMPTZ,
  replaced_by UUID, -- next token in the rotation chain
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT refresh_tokens_one_owner_chk CHECK (num_nonnulls (passenger_id, driver_id) = 1)
);

CREATE INDEX refresh_tokens_passenger_id_idx ON refresh_tokens (passenger_id);

CREATE INDEX refresh_tokens_driver_id_idx ON refresh_tokens (driver_id);

-- Firebase Cloud Messaging token of one app install.
CREATE TABLE device_tokens (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  passenger_id UUID REFERENCES passengers (id),
  driver_id UUID REFERENCES drivers (id),
  fcm_token VARCHAR(255) NOT NULL UNIQUE,
  platform VARCHAR(20) NOT NULL DEFAULT 'android',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  last_seen_at TIMESTAMPTZ,
  CONSTRAINT device_tokens_one_owner_chk CHECK (num_nonnulls (passenger_id, driver_id) = 1)
);

CREATE INDEX device_tokens_passenger_id_idx ON device_tokens (passenger_id);

CREATE INDEX device_tokens_driver_id_idx ON device_tokens (driver_id);

-- Hashed 6-digit reset codes, valid 10 minutes.
CREATE TABLE password_reset_codes (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  passenger_id UUID REFERENCES passengers (id),
  driver_id UUID REFERENCES drivers (id),
  code_hash VARCHAR(255) NOT NULL,
  expires_at TIMESTAMPTZ NOT NULL,
  used_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT password_reset_codes_one_owner_chk CHECK (num_nonnulls (passenger_id, driver_id) = 1)
);

CREATE INDEX password_reset_codes_passenger_id_idx ON password_reset_codes (passenger_id);

CREATE INDEX password_reset_codes_driver_id_idx ON password_reset_codes (driver_id);

-- ============================================================ Fare settings
-- Created before bookings, which reference it. Edited directly in the database;
-- new rows apply only to new bookings.
CREATE TABLE fare_settings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  vehicle_type vehicle_type NOT NULL,
  base_fare BIGINT NOT NULL,
  per_km BIGINT NOT NULL,
  per_min BIGINT NOT NULL,
  min_fare BIGINT NOT NULL,
  booking_fee BIGINT NOT NULL,
  cancel_fee BIGINT NOT NULL,
  commission_pct NUMERIC(5, 2) NOT NULL,
  valid_from TIMESTAMPTZ NOT NULL,
  valid_to TIMESTAMPTZ, -- null = current
  CONSTRAINT fare_settings_amounts_chk CHECK (
    base_fare >= 0
    AND per_km >= 0
    AND per_min >= 0
    AND min_fare >= 0
    AND booking_fee >= 0
    AND cancel_fee >= 0
  ),
  CONSTRAINT fare_settings_commission_chk CHECK (commission_pct BETWEEN 0 AND 100)
);

CREATE INDEX fare_settings_vehicle_type_valid_from_idx ON fare_settings (vehicle_type, valid_from);

-- ============================================================ Bookings
-- One ride, from the draft to completion or cancellation. Status changes only on the server.
CREATE TABLE bookings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  passenger_id UUID NOT NULL REFERENCES passengers (id),
  driver_id UUID REFERENCES drivers (id),
  vehicle_id UUID REFERENCES vehicles (id),
  vehicle_type vehicle_type NOT NULL,
  passenger_count SMALLINT NOT NULL,
  match_method match_method, -- null until the passenger starts matching
  match_last_result match_result, -- why the booking went back to draft; null otherwise
  status booking_status NOT NULL DEFAULT 'draft',
  pickup_place_id VARCHAR(255),
  pickup_point_label VARCHAR(150),
  pickup_lat NUMERIC(9, 6) NOT NULL,
  pickup_lng NUMERIC(9, 6) NOT NULL,
  pickup_note VARCHAR(200),
  dest_place_id VARCHAR(255),
  dest_label VARCHAR(255),
  dest_lat NUMERIC(9, 6) NOT NULL,
  dest_lng NUMERIC(9, 6) NOT NULL,
  distance_km NUMERIC(7, 2) NOT NULL,
  duration_min INTEGER NOT NULL,
  fare_setting_id UUID NOT NULL REFERENCES fare_settings (id),
  fare_base BIGINT NOT NULL,
  fare_distance BIGINT NOT NULL,
  fare_time BIGINT NOT NULL,
  booking_fee BIGINT NOT NULL,
  fare_total BIGINT NOT NULL,
  driver_accepted_at TIMESTAMPTZ,
  payment_due_by TIMESTAMPTZ, -- 3 min after the driver accepted
  expires_at TIMESTAMPTZ,
  paid_at TIMESTAMPTZ,
  assigned_at TIMESTAMPTZ,
  arrived_at TIMESTAMPTZ,
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  cancelled_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT bookings_passenger_count_chk CHECK (passenger_count >= 1),
  CONSTRAINT bookings_amounts_chk CHECK (
    fare_base >= 0
    AND fare_distance >= 0
    AND fare_time >= 0
    AND booking_fee >= 0
    AND fare_total >= 0
  )
);

CREATE INDEX bookings_passenger_history_idx ON bookings (passenger_id, created_at);

CREATE INDEX bookings_driver_history_idx ON bookings (driver_id, created_at);

CREATE INDEX bookings_status_idx ON bookings (status);

CREATE INDEX bookings_vehicle_id_idx ON bookings (vehicle_id);

-- FK index (addition)
CREATE INDEX bookings_fare_setting_id_idx ON bookings (fare_setting_id);

-- One row per offer of a booking to a driver. A driver has 60 s to accept or reject.
CREATE TABLE ride_offers (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  booking_id UUID NOT NULL REFERENCES bookings (id),
  driver_id UUID NOT NULL REFERENCES drivers (id),
  status offer_status NOT NULL DEFAULT 'pending',
  eta_to_pickup_min SMALLINT, -- ETA shown on the offer screen
  sent_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  expires_at TIMESTAMPTZ NOT NULL, -- sent_at + 60 s
  answered_at TIMESTAMPTZ, -- set on accept or reject
  reject_reason VARCHAR(100), -- optional reason given by the driver
  withdraw_reason VARCHAR(30) -- passenger_cancelled or booking_expired
);

-- A driver is never offered the same booking twice.
CREATE UNIQUE INDEX ride_offers_once_per_driver_idx ON ride_offers (booking_id, driver_id);

CREATE INDEX ride_offers_driver_pending_idx ON ride_offers (driver_id, status);

-- Partial unique indexes (addition): at most one pending offer per booking and per driver.
CREATE UNIQUE INDEX ride_offers_pending_booking_idx ON ride_offers (booking_id)
WHERE
  status = 'pending';

CREATE UNIQUE INDEX ride_offers_pending_driver_idx ON ride_offers (driver_id)
WHERE
  status = 'pending';

-- Append-only status history.
CREATE TABLE booking_events (
  id BIGSERIAL PRIMARY KEY,
  booking_id UUID NOT NULL REFERENCES bookings (id),
  from_status booking_status,
  to_status booking_status NOT NULL,
  actor_type actor_type NOT NULL,
  actor_id UUID, -- null for system
  created_at TIMESTAMPTZ NOT NULL DEFAULT now ()
);

CREATE INDEX booking_events_booking_id_idx ON booking_events (booking_id);

-- GPS trace of a trip, encrypted at rest. Deleted after 90 days.
CREATE TABLE trip_locations (
  id BIGSERIAL PRIMARY KEY,
  booking_id UUID NOT NULL REFERENCES bookings (id),
  actor_type actor_type NOT NULL,
  lat VARCHAR(255) NOT NULL, -- (enc)
  lng VARCHAR(255) NOT NULL, -- (enc)
  recorded_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX trip_locations_booking_id_recorded_at_idx ON trip_locations (booking_id, recorded_at);

-- Several rows per booking are possible when a driver cancels and the passenger is re-matched.
CREATE TABLE cancellations (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  booking_id UUID NOT NULL REFERENCES bookings (id),
  cancelled_by actor_type NOT NULL,
  actor_id UUID,
  reason cancel_reason NOT NULL,
  fee_amount BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT cancellations_fee_amount_chk CHECK (fee_amount >= 0)
);

CREATE INDEX cancellations_booking_id_idx ON cancellations (booking_id);

-- Passenger rates driver and driver rates passenger, once each per booking.
CREATE TABLE ratings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  booking_id UUID NOT NULL REFERENCES bookings (id),
  rater_type actor_type NOT NULL,
  stars SMALLINT NOT NULL,
  comment VARCHAR(300),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT ratings_stars_chk CHECK (stars BETWEEN 1 AND 5)
);

CREATE UNIQUE INDEX ratings_one_per_side_idx ON ratings (booking_id, rater_type);

-- ============================================================ Money
-- No card data stored.
CREATE TABLE payments (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  booking_id UUID NOT NULL UNIQUE REFERENCES bookings (id),
  gateway payment_gateway NOT NULL,
  gateway_ref VARCHAR(100) UNIQUE,
  method VARCHAR(30),
  amount BIGINT NOT NULL,
  status payment_status NOT NULL DEFAULT 'pending',
  paid_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT payments_amount_chk CHECK (amount >= 0)
);

-- Each gateway event is processed once.
CREATE TABLE payment_webhook_events (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  gateway payment_gateway NOT NULL,
  event_id VARCHAR(100) NOT NULL,
  payment_id UUID REFERENCES payments (id),
  payload_hash VARCHAR(64) NOT NULL,
  signature_ok BOOLEAN NOT NULL,
  received_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  processed_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX payment_webhook_events_gateway_event_id_idx ON payment_webhook_events (gateway, event_id);

CREATE INDEX payment_webhook_events_payment_id_idx ON payment_webhook_events (payment_id);

-- FK index (addition)
CREATE TABLE refunds (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  payment_id UUID NOT NULL REFERENCES payments (id),
  amount BIGINT NOT NULL,
  reason VARCHAR(50) NOT NULL, -- no_driver, passenger_cancel, driver_cancel
  gateway_ref VARCHAR(100),
  status refund_status NOT NULL DEFAULT 'pending',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT refunds_amount_chk CHECK (amount >= 0)
);

CREATE INDEX refunds_payment_id_idx ON refunds (payment_id);

-- FK index (addition)
-- Trip payout or cancellation-fee payout. Retried 3 times, then logged for the team.
CREATE TABLE payouts (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid (),
  booking_id UUID NOT NULL REFERENCES bookings (id),
  driver_id UUID NOT NULL REFERENCES drivers (id),
  gross_amount BIGINT NOT NULL,
  booking_fee BIGINT NOT NULL DEFAULT 0,
  commission_amount BIGINT NOT NULL,
  net_amount BIGINT NOT NULL, -- (gross - booking fee) x (1 - commission)
  gateway_ref VARCHAR(100),
  status payout_status NOT NULL DEFAULT 'pending',
  attempts SMALLINT NOT NULL DEFAULT 0,
  paid_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now (),
  CONSTRAINT payouts_amounts_chk CHECK (
    gross_amount >= 0
    AND booking_fee >= 0
    AND commission_amount >= 0
    AND net_amount >= 0
  )
);

CREATE INDEX payouts_driver_id_created_at_idx ON payouts (driver_id, created_at);

CREATE INDEX payouts_booking_id_idx ON payouts (booking_id);

-- FK index (addition)
-- ============================================================ Audit
-- Append-only. Never store passwords, tokens, TOTP secrets or codes here.
CREATE TABLE audit_logs (
  id BIGSERIAL PRIMARY KEY,
  actor_type actor_type NOT NULL,
  actor_id UUID,
  action VARCHAR(60) NOT NULL, -- e.g. payment.paid, auth.locked
  target_type VARCHAR(40),
  target_id UUID,
  ip_address INET,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now ()
);

CREATE INDEX audit_logs_target_idx ON audit_logs (target_type, target_id);

CREATE INDEX audit_logs_created_at_idx ON audit_logs (created_at);

COMMIT;
