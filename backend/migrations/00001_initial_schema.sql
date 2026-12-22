-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE users (
    id UUID PRIMARY KEY,
    email TEXT NOT NULL,
    full_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('user', 'admin')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_users_email_lower ON users (LOWER(email));

CREATE TABLE rooms (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    location TEXT NOT NULL,
    floor INTEGER NOT NULL DEFAULT 1,
    capacity INTEGER NOT NULL CHECK (capacity > 0),
    amenities TEXT[] NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'maintenance', 'inactive')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_rooms_name_lower ON rooms (LOWER(TRIM(name)));
CREATE INDEX idx_rooms_status_capacity ON rooms (status, capacity);
CREATE INDEX idx_rooms_amenities_gin ON rooms USING gin (amenities);

CREATE TABLE booking_series (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id),
    room_id UUID NOT NULL REFERENCES rooms(id),
    title TEXT NOT NULL,
    frequency TEXT NOT NULL CHECK (frequency IN ('daily', 'weekly')),
    interval_count INTEGER NOT NULL CHECK (interval_count >= 1 AND interval_count <= 12),
    days_of_week SMALLINT[] NOT NULL DEFAULT '{}',
    timezone TEXT NOT NULL DEFAULT 'UTC',
    starts_on TIMESTAMPTZ NOT NULL,
    until_at TIMESTAMPTZ NULL,
    occurrence_count INTEGER NOT NULL CHECK (occurrence_count >= 1 AND occurrence_count <= 52),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_booking_series_user_id ON booking_series (user_id);

CREATE TABLE bookings (
    id UUID PRIMARY KEY,
    series_id UUID NULL REFERENCES booking_series(id) ON DELETE SET NULL,
    user_id UUID NOT NULL REFERENCES users(id),
    room_id UUID NOT NULL REFERENCES rooms(id),
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    attendee_count INTEGER NOT NULL DEFAULT 1 CHECK (attendee_count > 0),
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'confirmed' CHECK (status IN ('confirmed', 'checked_in', 'cancelled', 'released', 'completed')),
    checked_in_at TIMESTAMPTZ NULL,
    cancelled_at TIMESTAMPTZ NULL,
    released_at TIMESTAMPTZ NULL,
    cancellation_reason TEXT NOT NULL DEFAULT '',
    reminder_sent_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_bookings_time_order CHECK (end_time > start_time),
    CONSTRAINT no_overlapping_active_bookings EXCLUDE USING gist (
        room_id WITH =,
        tstzrange(start_time, end_time, '[)') WITH &&
    ) WHERE (status IN ('confirmed', 'checked_in'))
);

CREATE INDEX idx_bookings_user_start ON bookings (user_id, start_time DESC);
CREATE INDEX idx_bookings_room_active_time ON bookings (room_id, start_time, end_time) WHERE status IN ('confirmed', 'checked_in');
CREATE INDEX idx_bookings_confirmed_start ON bookings (start_time) WHERE status = 'confirmed';
CREATE INDEX idx_bookings_checked_in_end ON bookings (end_time) WHERE status = 'checked_in';
CREATE INDEX idx_bookings_series_id ON bookings (series_id) WHERE series_id IS NOT NULL;

CREATE TABLE booking_events (
    id UUID PRIMARY KEY,
    booking_id UUID NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    actor_user_id UUID NULL REFERENCES users(id),
    actor_type TEXT NOT NULL CHECK (actor_type IN ('user', 'admin', 'system')),
    event_type TEXT NOT NULL CHECK (event_type IN ('created', 'updated', 'cancelled', 'checked_in', 'auto_released', 'admin_cancelled', 'completed')),
    previous_status TEXT NULL,
    new_status TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_booking_events_booking_created ON booking_events (booking_id, created_at ASC);
CREATE INDEX idx_booking_events_created_desc ON booking_events (created_at DESC);

CREATE TABLE notifications (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    booking_id UUID NULL REFERENCES bookings(id) ON DELETE CASCADE,
    type TEXT NOT NULL CHECK (type IN ('booking_confirmed', 'booking_updated', 'booking_cancelled', 'booking_released', 'booking_reminder', 'room_unavailable')),
    title TEXT NOT NULL,
    message TEXT NOT NULL,
    is_read BOOLEAN NOT NULL DEFAULT FALSE,
    read_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uq_notifications_reminder_booking
    ON notifications (booking_id)
    WHERE type = 'booking_reminder' AND booking_id IS NOT NULL;

CREATE INDEX idx_notifications_user_unread_created ON notifications (user_id, is_read, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS booking_events;
DROP TABLE IF EXISTS bookings;
DROP TABLE IF EXISTS booking_series;
DROP TABLE IF EXISTS rooms;
DROP TABLE IF EXISTS users;
-- +goose StatementEnd
