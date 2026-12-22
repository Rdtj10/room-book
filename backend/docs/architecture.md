# Architecture & Design Decisions

## 1. High-Level Architecture

The service is a **pragmatic modular monolith** in Go using the existing `internal/` structure, backed by PostgreSQL:

```
cmd/api/main.go          -> Config loading, DB pool + migrations + seed, router & worker lifecycle, graceful shutdown
internal/
  config/                -> Typed env configuration with validation
  database/              -> pgxpool setup, embedded SQL migration runner (goose), deterministic dev seed
  model/                 -> Domain structs, enums, and DTOs (explicit separation from DB scan details where needed)
  repository/            -> Explicit SQL queries using pgx (user, room, booking, notification, analytics)
  service/               -> Business rules, authorization checks, transaction orchestration
  handler/               -> HTTP request parsing, DTO validation, response formatting, error mapping
  middleware/            -> JWT auth, role guard, CORS, request ID / structured logging, panic recovery
  routes/                -> Route wiring on *gin.Engine
  worker/                -> Background ticker jobs (auto-release, reminder dispatch, completed finalization)
migrations/              -> Versioned SQL migrations (embedded via go:embed)
```

### Why This Architecture
- **No unnecessary abstractions**: Repositories are concrete structs taking `*pgxpool.Pool` (or a small `DBTX` interface shared by `*pgxpool.Pool` and `pgx.Tx` so services can compose repository calls inside explicit transactions). No generic `BaseRepository[T]`, no per-struct interface ceremony unless a test genuinely needs a stub.
- **Transaction ownership in `service`**: Services own transaction boundaries (`pool.BeginTx`), calling repository methods with `tx` so booking mutations, audit event inserts, and notification inserts commit or roll back atomically.
- **Single binary + PostgreSQL**: Background workers run as goroutines inside the API process using `context.Context` for graceful shutdown, coordinated across multiple instances via PostgreSQL row locking (`FOR UPDATE SKIP LOCKED`) and unique constraints. No Redis, Kafka, or separate scheduler daemon needed.

## 2. Database Schema Proposal

Extensions:
- `btree_gist` (required for combining `UUID =` and `tstzrange &&` in one GiST exclusion constraint).

### Tables

1. **`users`**
   - `id UUID PRIMARY KEY`
   - `email TEXT NOT NULL UNIQUE` (stored lowercase)
   - `full_name TEXT NOT NULL`
   - `password_hash TEXT NOT NULL`
   - `role TEXT NOT NULL CHECK (role IN ('user', 'admin'))`
   - `is_active BOOLEAN NOT NULL DEFAULT TRUE`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`

2. **`rooms`**
   - `id UUID PRIMARY KEY`
   - `name TEXT NOT NULL`
   - `location TEXT NOT NULL`
   - `floor INTEGER NOT NULL DEFAULT 1`
   - `capacity INTEGER NOT NULL CHECK (capacity > 0)`
   - `amenities TEXT[] NOT NULL DEFAULT '{}'`
   - `status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'maintenance', 'inactive'))`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Unique index on `LOWER(TRIM(name))` to prevent duplicate room names.
   - Index on `(status, capacity)` and GIN index on `amenities` for availability filtering.

3. **`booking_series`** (recurring metadata)
   - `id UUID PRIMARY KEY`
   - `user_id UUID NOT NULL REFERENCES users(id)`
   - `room_id UUID NOT NULL REFERENCES rooms(id)`
   - `title TEXT NOT NULL`
   - `frequency TEXT NOT NULL CHECK (frequency IN ('daily', 'weekly'))`
   - `interval_count INTEGER NOT NULL CHECK (interval_count >= 1 AND interval_count <= 12)`
   - `days_of_week SMALLINT[] NOT NULL DEFAULT '{}'`
   - `timezone TEXT NOT NULL DEFAULT 'UTC'`
   - `starts_on TIMESTAMPTZ NOT NULL`
   - `until_at TIMESTAMPTZ NULL`
   - `occurrence_count INTEGER NOT NULL CHECK (occurrence_count >= 1 AND occurrence_count <= 52)`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`

4. **`bookings`** (concrete reservable time slots, both single and recurring)
   - `id UUID PRIMARY KEY`
   - `series_id UUID NULL REFERENCES booking_series(id) ON DELETE SET NULL`
   - `user_id UUID NOT NULL REFERENCES users(id)`
   - `room_id UUID NOT NULL REFERENCES rooms(id)`
   - `title TEXT NOT NULL`
   - `description TEXT NOT NULL DEFAULT ''`
   - `attendee_count INTEGER NOT NULL DEFAULT 1 CHECK (attendee_count > 0)`
   - `start_time TIMESTAMPTZ NOT NULL`
   - `end_time TIMESTAMPTZ NOT NULL`
   - `status TEXT NOT NULL DEFAULT 'confirmed' CHECK (status IN ('confirmed', 'checked_in', 'cancelled', 'released', 'completed'))`
   - `checked_in_at TIMESTAMPTZ NULL`
   - `cancelled_at TIMESTAMPTZ NULL`
   - `released_at TIMESTAMPTZ NULL`
   - `cancellation_reason TEXT NOT NULL DEFAULT ''`
   - `reminder_sent_at TIMESTAMPTZ NULL`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - `updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - `CHECK (end_time > start_time)`
   - **Double-booking prevention**:
     ```sql
     CONSTRAINT no_overlapping_active_bookings
     EXCLUDE USING gist (
       room_id WITH =,
       tstzrange(start_time, end_time, '[)') WITH &&
     )
     WHERE (status IN ('confirmed', 'checked_in'))
     ```
   - Indexes:
     - `(user_id, start_time DESC)` for user booking lists and history.
     - `(room_id, start_time, end_time)` where `status IN ('confirmed', 'checked_in')` for availability queries.
     - `(status, start_time)` where `status = 'confirmed'` for reminder and auto-release workers.
     - `(series_id)` where `series_id IS NOT NULL` for series lookup/cancellation.

5. **`booking_events`** (immutable audit & booking history log)
   - `id UUID PRIMARY KEY`
   - `booking_id UUID NOT NULL REFERENCES bookings(id) ON DELETE CASCADE`
   - `actor_user_id UUID NULL REFERENCES users(id)`
   - `actor_type TEXT NOT NULL CHECK (actor_type IN ('user', 'admin', 'system'))`
   - `event_type TEXT NOT NULL CHECK (event_type IN ('created', 'updated', 'cancelled', 'checked_in', 'auto_released', 'admin_cancelled', 'completed'))`
   - `previous_status TEXT NULL`
   - `new_status TEXT NOT NULL`
   - `metadata JSONB NOT NULL DEFAULT '{}'::jsonb`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Index on `(booking_id, created_at ASC)` and `(created_at DESC)` for admin activity feeds.

6. **`notifications`** (persistent user inbox)
   - `id UUID PRIMARY KEY`
   - `user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE`
   - `booking_id UUID NULL REFERENCES bookings(id) ON DELETE CASCADE`
   - `type TEXT NOT NULL CHECK (type IN ('booking_confirmed', 'booking_updated', 'booking_cancelled', 'booking_released', 'booking_reminder', 'room_unavailable'))`
   - `title TEXT NOT NULL`
   - `message TEXT NOT NULL`
   - `is_read BOOLEAN NOT NULL DEFAULT FALSE`
   - `read_at TIMESTAMPTZ NULL`
   - `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - Partial unique index: `CREATE UNIQUE INDEX uq_notifications_reminder_booking ON notifications (booking_id) WHERE type = 'booking_reminder'` — guarantees at most one reminder per booking even under concurrent worker retries.
   - Index on `(user_id, is_read, created_at DESC)` for fast unread filtering and pagination.

## 3. Concurrency & Integrity Guarantees

| Scenario | Database & Transaction Mechanism | Resulting Behavior |
|---|---|---|
| Two users book same room & overlapping time | GiST `EXCLUDE` constraint on `bookings (room_id, tstzrange(start_time, end_time, '[)')) WHERE (status IN ('confirmed', 'checked_in'))`. | First commit succeeds; second fails with SQLSTATE `23P01` and returns `409 Conflict`. |
| Overlapping recurring series | All series occurrences inserted in a single transaction. | First transaction commits; conflicting transaction hits `23P01`, rolls back all occurrences, returns `409 Conflict`. |
| Update booking vs. new concurrent booking | Update runs inside a transaction updating `bookings`; GiST index validates the new range atomically against concurrent inserts. | One commits, the other gets `23P01` -> `409 Conflict`. |
| Check-in vs. auto-release race | Both lock the booking row (`SELECT ... FOR UPDATE` or conditional `UPDATE ... WHERE status = 'confirmed'`). | If check-in commits first, auto-release skips/sees `checked_in`. If auto-release commits first, check-in returns `409 Conflict` (`booking already released`). |
| Cancel booking vs. reminder worker | Reminder worker selects rows with `WHERE status = 'confirmed' AND reminder_sent_at IS NULL ... FOR UPDATE SKIP LOCKED`. Cancellation updates the row under lock. | Cancelled bookings cannot match `status = 'confirmed'` once committed; if worker locked first, cancellation waits briefly then succeeds without duplicate reminder harm (or checks before emitting). Even better: lock booking row in cancellation; worker sets `reminder_sent_at` and inserts notification inside the same tx. |
| Room set to `maintenance`/`inactive` while bookings exist | Admin updates room inside tx locking the room row (`SELECT ... FOR UPDATE`). New bookings lock/check room row (`SELECT status FROM rooms WHERE id = $1 FOR SHARE`!). | `FOR SHARE` on the room row during booking creation serializes against `FOR UPDATE` on room status changes—impossible to book a room simultaneously being deactivated! |
| Multiple API instances running workers | Workers query `FOR UPDATE SKIP LOCKED` in bounded batches inside transactions + unique partial index on reminder notifications. | Each instance processes disjoint rows; crashes roll back uncommitted batches; restarts resume cleanly from DB state. |

Notice that `SELECT status, capacity FROM rooms WHERE id = $1 FOR SHARE` during booking creation/reschedule closes the subtle race where a booking transaction reads `status = 'active'` right before an admin commits `status = 'maintenance'`.

## 4. Security Architecture

- **Password Hashing**: `bcrypt.GenerateFromPassword` with cost `12` (configurable in tests to `bcrypt.MinCost` for speed if needed, default `12` in app).
- **JWT Auth**: HS256 signed with `JWT_SECRET` (validated on startup: non-empty, >= 32 chars in non-test environments). Claims carry `sub` (`user_id`), `role`, `iat`, `exp`. Middleware re-checks `users.is_active` (or reads user from DB) so deactivated accounts lose access immediately.
- **Authorization**:
  - Role middleware enforces `admin` on `/api/v1/admin/*`.
  - Service layer enforces `booking.UserID == authUser.ID` unless `authUser.Role == admin`.
  - Registration endpoint ignores/rejects any role field; creates `user` only.
- **SQL Injection**: 100% parameterized `$1, $2...` queries via `pgx`; dynamic sorting/filtering uses allowlisted column maps only.
- **Error Handling**: Domain sentinel errors (`ErrNotFound`, `ErrConflict`, `ErrForbidden`, `ErrValidation`, `ErrUnauthorized`) map cleanly to HTTP `404`, `409`, `403`, `400`, `401`. Internal DB/system errors are logged server-side and return generic `500 Internal Server Error` without SQL details or stack traces.
- **CORS**: Explicit `CORS_ALLOWED_ORIGINS` env list (supporting local Next.js `http://localhost:3000` by default in dev).

## 5. Testing Strategy

1. **Unit Tests** (`go test ./internal/...`):
   - Domain validation (booking durations, time bounds, room capacity/amenities normalization).
   - Recurring occurrence generator (daily, weekly multi-day, DST transitions, max occurrence/horizon caps).
   - Check-in window & auto-release eligibility logic (pure time-based functions).
   - Authorization helpers and error mapping.
2. **Integration & Concurrency Tests** (against real PostgreSQL):
   - Migration up/down + deterministic seed verification.
   - Room CRUD, status transitions (`cancel_existing`), availability & best-fit search.
   - Concurrent double-booking tests (`errgroup` / goroutine barrier firing N parallel requests for overlapping slots -> exactly 1 succeeds, N-1 return `409 Conflict`).
   - Concurrent recurring booking conflicts (all-or-nothing rollback).
   - Concurrent check-in vs. auto-release execution on the same booking.
   - Concurrent booking creation vs. room deactivation (`FOR SHARE` vs `FOR UPDATE`).
   - Reminder worker idempotency (running twice or concurrently never duplicates reminders, and skips cancelled bookings).
