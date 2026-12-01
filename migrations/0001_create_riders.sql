-- Riders: passengers who request rides.
-- gen_random_uuid() is built into PostgreSQL 13+.
-- Append-only: never edit this file once applied; add 0002_... for changes.
CREATE TABLE IF NOT EXISTS riders (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       TEXT        NOT NULL,
    phone      TEXT        NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
