package db

// SchemaDDLForTests is the throwaway-Postgres schema used by DB integration
// tests (this package's testStore harness and other packages' dbtest-tagged
// tests via store.ApplySchema). It is exported so there is a single source of
// truth — do not copy it. It mirrors the intranet changelogs
// (table/facilities/01,02,03; enum/08,09) plus the migration-05
// priority/reboks_activity columns. RLS/policy/grant/trigger statements are
// intentionally omitted: they reference internal.* helpers that do not exist in
// a bare Postgres and are irrelevant to the bot's owner-role connection (which
// bypasses RLS). It lives in a non-_test.go file so external test packages can
// reference it.
const SchemaDDLForTests = `
CREATE SCHEMA IF NOT EXISTS enum;

CREATE TYPE enum.facility_type AS ENUM ('sheares', 'reboks', 'nus', 'external');
CREATE TYPE enum.booking_status AS ENUM ('available', 'pending', 'conflicted', 'confirmed');

CREATE TABLE facilities (
    id SERIAL,
    venue TEXT NOT NULL,
    sub_venue TEXT NOT NULL,
    type enum.facility_type NOT NULL,
    active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT facilities_pkey PRIMARY KEY (id),
    CONSTRAINT facilities_venue_sub_venue_key UNIQUE (venue, sub_venue)
);

CREATE TABLE booking_schedules (
    id SERIAL,
    facility_id INTEGER NOT NULL,
    day_of_week SMALLINT NOT NULL,
    hour SMALLINT NOT NULL,
    priority SMALLINT NOT NULL DEFAULT 100,
    reboks_activity TEXT,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT booking_schedules_pkey PRIMARY KEY (id),
    CONSTRAINT booking_schedules_facility_id_fkey
        FOREIGN KEY (facility_id) REFERENCES facilities(id) ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT booking_schedules_day_of_week_check CHECK (day_of_week BETWEEN 0 AND 6),
    CONSTRAINT booking_schedules_hour_check CHECK (hour BETWEEN 0 AND 23),
    CONSTRAINT booking_schedules_facility_day_hour_key UNIQUE (facility_id, day_of_week, hour)
);
CREATE INDEX idx_booking_schedules_day_of_week ON booking_schedules(day_of_week);

CREATE TABLE facility_bookings (
    id SERIAL,
    facility_id INTEGER NOT NULL,
    booked_date DATE NOT NULL,
    hour SMALLINT NOT NULL,
    status enum.booking_status NOT NULL DEFAULT 'available',
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT facility_bookings_pkey PRIMARY KEY (id),
    CONSTRAINT facility_bookings_facility_id_fkey
        FOREIGN KEY (facility_id) REFERENCES facilities(id) ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT facility_bookings_hour_check CHECK (hour BETWEEN 0 AND 23),
    CONSTRAINT facility_bookings_facility_date_hour_key UNIQUE (facility_id, booked_date, hour)
);
CREATE INDEX idx_facility_bookings_date ON facility_bookings(booked_date);
CREATE INDEX idx_facility_bookings_facility_id ON facility_bookings(facility_id);
`
