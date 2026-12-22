# Meeting Room Booking Service (Go + PostgreSQL)

A modular monolith backend service in Go for meeting room discovery, single and recurring reservations, check-in enforcement, automatic unused-booking release, persistent notifications/reminders, booking history, and administrative utilization analytics.

---

## Table of Contents

1. [Features](#features)
2. [Architecture](#architecture)
3. [Tech Stack](#tech-stack)
4. [Database Design & Booking Integrity](#database-design--booking-integrity)
5. [Authentication & Authorization](#authentication--authorization)
6. [Auto-Release & Check-In Logic](#auto-release--check-in-logic)
7. [Notification & Reminder Design](#notification--reminder-design)
8. [Setup & Docker Instructions](#setup--docker-instructions)
9. [Environment Variables](#environment-variables)
10. [Seed Credentials (Development)](#seed-credentials-development)
11. [API Examples](#api-examples)
12. [Running Tests](#running-tests)
13. [Design Decisions & Known Limitations](#design-decisions--known-limitations)
14. [Additional Product Ideas](#additional-product-ideas)

---

## Features

- **Authentication & RBAC**: User registration (`user` role enforced server-side), login with `bcrypt` password verification, HS256 JWT bearer authentication, active-account verification, and `user` / `admin` authorization.
- **Room Discovery & Smart Search**: Filter active rooms by capacity, location, and amenities; search available rooms for a `[start_time, end_time)` window ordered by best-fit capacity ascending.
- **Bookings & Recurring Series**: Create, update/reschedule, and cancel single bookings; create `daily` or `weekly` recurring series (timezone/DST-aware, atomic all-or-nothing transaction) and cancel remaining future occurrences.
- **Database-Enforced Double-Booking Prevention**: PostgreSQL `EXCLUDE USING gist` constraint over `(room_id, tstzrange(start_time, end_time, '[)'))` for active statuses.
- **Check-In & Automatic Release**: Time-windowed check-in (`15m` before start through `10m` after start) and an automatic background scheduler that releases unchecked bookings once the grace period expires.
- **Persistent Notifications & Reminders**: Real database-backed notification inbox (`notifications` table) for lifecycle events and deduplicated pre-meeting reminders (`30m` before start).
- **Booking History & Audit Trail**: Append-only `booking_events` log for every state transition (`created`, `updated`, `cancelled`, `checked_in`, `auto_released`, `admin_cancelled`, `completed`).
- **Admin Operations**: Create/update/deactivate rooms (with safe handling of future bookings via `cancel_existing=true`), view all bookings, inspect system activity feeds, and view room utilization analytics.

---

## Architecture

The project is structured as a pragmatic layered modular monolith:

```text
backend/
├── cmd/api/main.go                 # Startup, migrations, seed, server, graceful shutdown
├── migrations/
│   ├── embed.go                    # Embeds SQL migrations into binary
│   └── 00001_initial_schema.sql    # Reversible PostgreSQL schema (goose)
├── docs/
│   ├── requirements.md             # Functional & non-functional analysis
│   ├── business-rules.md           # Lifecycle state machine & validation invariants
│   ├── architecture.md             # Concurrency, security, and schema decisions
│   └── api-design.md               # REST endpoint contracts
├── internal/
│   ├── config/                     # Typed environment config & validation
│   ├── database/                   # pgxpool setup, goose runner, idempotent seed
│   ├── model/                      # Domain entities, sentinel errors, DTOs
│   ├── repository/                 # Parameterized PostgreSQL queries (pgx)
│   ├── service/                    # Transaction boundaries, authz, business rules
│   ├── handler/                    # Gin HTTP handlers, DTO binding, error mapping
│   ├── middleware/                 # JWT auth, role guard, CORS, X-Request-ID
│   ├── routes/                     # HTTP route registration
│   ├── worker/                     # Background scheduler (auto-release, reminders, completion)
│   └── integration/                # End-to-end & concurrency tests against PostgreSQL
├── Dockerfile                      # Multi-stage static Go build, non-root Alpine image
└── docker-compose.yml              # PostgreSQL 16 + API container with health checks
```

---

## Tech Stack

- **Language**: Go (`1.26` in `go.mod`, standard library `context`, `log/slog`, `net/http`)
- **HTTP Framework**: `github.com/gin-gonic/gin`
- **Database**: PostgreSQL 16 with `btree_gist` extension
- **Driver**: `github.com/jackc/pgx/v5` (`pgxpool`)
- **Migrations**: `github.com/pressly/goose/v3` (embedded SQL files)
- **Auth & Security**: `github.com/golang-jwt/jwt/v5` (HS256), `golang.org/x/crypto/bcrypt` (cost 12)
- **IDs**: `github.com/google/uuid`

---

## Database Design & Booking Integrity

All timestamps are stored in UTC (`TIMESTAMPTZ`).

### Core Tables
1. `users`: Unique case-insensitive email (`uq_users_email_lower`), `role` (`user` | `admin`), `is_active`.
2. `rooms`: Unique case-insensitive trimmed name, `capacity > 0`, `amenities TEXT[]` (GIN indexed), `status` (`active` | `maintenance` | `inactive`).
3. `booking_series`: Recurring series metadata (`frequency`, `interval_count`, `days_of_week`, `timezone`, `until_at`, `occurrence_count`).
4. `bookings`: Concrete time slots (`[start_time, end_time)`), optional `series_id`, lifecycle timestamps (`checked_in_at`, `cancelled_at`, `released_at`, `reminder_sent_at`).
5. `booking_events`: Immutable audit log of every booking transition and actor (`user` | `admin` | `system`).
6. `notifications`: Persistent user inbox with partial unique index `(booking_id) WHERE type = 'booking_reminder'`.

### How Double Booking Is Prevented
Application-level `SELECT ... IF NOT EXISTS ... INSERT` checks are vulnerable to race conditions. Instead, integrity is enforced in PostgreSQL:

```sql
CONSTRAINT no_overlapping_active_bookings EXCLUDE USING gist (
    room_id WITH =,
    tstzrange(start_time, end_time, '[)') WITH &&
) WHERE (status IN ('confirmed', 'checked_in'))
```

- **Half-open ranges `[)`** allow adjacent back-to-back bookings (`10:00–11:00` and `11:00–12:00`) without false conflicts.
- **Partial predicate** excludes `cancelled`, `released`, and `completed` rows, immediately freeing cancelled or auto-released slots while preserving full history.
- **Recurring atomicity**: All occurrences in a series are inserted inside a single database transaction. If any occurrence triggers SQLSTATE `23P01` (exclusion violation), the entire transaction rolls back and returns `409 Conflict` with conflicting slot details.
- **Room deactivation race prevention**: Booking creation/reschedule locks the target room row with `SELECT ... FOR SHARE`, while admin room status changes lock it with `SELECT ... FOR UPDATE`. Strict lock ordering (`rooms` before `bookings`) prevents deadlocks.

---

## Authentication & Authorization

- `POST /api/v1/auth/register` hashes passwords with `bcrypt` (cost 12) and unconditionally assigns `role = 'user'`.
- `POST /api/v1/auth/login` validates credentials with uniform timing on missing emails and checks `is_active`.
- `AuthRequired` middleware verifies the HS256 JWT signature and loads the user from PostgreSQL on each request so deactivated accounts are rejected immediately.
- Booking endpoints enforce ownership (`booking.user_id == current_user.id`) unless the caller is an `admin`.
- `/api/v1/admin/*` routes are protected by `RequireRole("admin")`.

---

## Auto-Release & Check-In Logic

- **Minimum / Maximum Duration**: `15 minutes` to `12 hours` (configurable).
- **Check-In Window**: Opens `CHECKIN_EARLY_MINUTES` (`15m`) before `start_time` and closes `AUTO_RELEASE_GRACE_MINUTES` (`10m`) after `start_time` (or `end_time` if shorter).
- **Auto-Release**: The background scheduler polls every `WORKER_POLL_INTERVAL` (`30s`) and runs inside a transaction using `FOR UPDATE SKIP LOCKED` to claim `confirmed` bookings where `checked_in_at IS NULL` and `start_time <= NOW() - grace_period`.
- Claimed bookings transition to `released`, record a `system` `auto_released` event in `booking_events`, and insert a `booking_released` notification.
- **Check-In vs. Auto-Release Race**: Both operations acquire `FOR UPDATE` on the booking row inside a transaction; whichever commits first wins, and the other sees the updated status (`checked_in` or `released`).

---

## Notification & Reminder Design

- **Honest Delivery Model**: Notifications are persisted directly in the PostgreSQL `notifications` table (in-app inbox) rather than faking email/SMS delivery in logs.
- **Event Notifications**: Created atomically inside the same database transaction as booking creation, update, cancellation, auto-release, or room unavailability cancellation.
- **Reminders**: The background worker claims `confirmed` bookings with `reminder_sent_at IS NULL` entering `(NOW(), NOW() + REMINDER_LEAD_MINUTES]` using `FOR UPDATE SKIP LOCKED`, updates `reminder_sent_at`, and inserts a `booking_reminder` protected by a partial unique index. Cancelled bookings are never matched.

---

## Setup & Docker Instructions

### Prerequisites
- Docker & Docker Compose (or Go 1.26+ and PostgreSQL 16 for local runs)

### Start with Docker Compose (Single Command)

```bash
cd backend
docker compose up --build
```

This starts:
1. `postgres` (PostgreSQL 16 Alpine with persistent `pgdata` volume and `pg_isready` health check)
2. `api` (non-root Alpine container waiting for `postgres` health, automatically running embedded migrations and idempotent seed data)

Verify readiness:
```bash
curl http://localhost:8080/health
curl http://localhost:8080/ready
```

---

## Environment Variables

See [.env.example](file:///d:/Code/test-bakcend/backend/.env.example) for all variables:

| Variable | Default (Dev/Compose) | Description |
|---|---|---|
| `APP_ENV` | `development` | `development` or `production` |
| `PORT` | `8080` | HTTP listen port |
| `DATABASE_URL` | *(set in compose)* | PostgreSQL connection string |
| `JWT_SECRET` | *(dev fallback in compose)* | HS256 secret (min 32 chars; override in production) |
| `JWT_EXPIRES_IN` | `24h` | Access token lifetime |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:3000` | Comma-separated allowed CORS origins |
| `SEED_DATA` | `true` in compose (`false` default in binary) | Run idempotent seed on startup |
| `CHECKIN_EARLY_MINUTES` | `15` | Minutes before `start_time` check-in opens |
| `AUTO_RELEASE_GRACE_MINUTES` | `10` | Minutes after `start_time` before auto-release |
| `REMINDER_LEAD_MINUTES` | `30` | Minutes before `start_time` to send reminder |
| `WORKER_POLL_INTERVAL` | `30s` | Background scheduler poll interval |
| `MIN_BOOKING_DURATION_MINUTES` | `15` | Minimum booking length |
| `MAX_BOOKING_DURATION_MINUTES` | `720` | Maximum booking length |
| `MAX_BOOKING_ADVANCE_DAYS` | `180` | Max booking horizon |
| `BUSINESS_DAY_START_HOUR` | `8` | Utilization denominator start hour (UTC) |
| `BUSINESS_DAY_END_HOUR` | `18` | Utilization denominator end hour (UTC) |

---

## Seed Credentials (Development)

Seeded automatically when `SEED_DATA=true`:

| Role | Email | Password |
|---|---|---|
| `admin` | `admin@roombook.local` | `AdminPass123!` |
| `user` | `alice@roombook.local` | `UserPass123!` |
| `user` | `bob@roombook.local` | `UserPass123!` |

Seeded rooms: `Focus Pod A` (cap 4), `Collab Studio B` (cap 8), `Executive Boardroom` (cap 16), `Huddle Room C` (cap 6), `Innovation Lab` (cap 12, `maintenance`).

---

## API Examples

Full endpoint specification is in [docs/api-design.md](file:///d:/Code/test-bakcend/backend/docs/api-design.md).

### Login
```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"email":"alice@roombook.local","password":"UserPass123!"}'
```

### Search Available Rooms (Best-Fit Ranked)
```bash
curl -s "http://localhost:8080/api/v1/rooms/available?start_time=2026-12-25T10:00:00Z&end_time=2026-12-25T11:00:00Z&min_capacity=4&amenities=whiteboard" \
  -H "Authorization: Bearer $TOKEN"
```

### Create a Booking
```bash
curl -s -X POST http://localhost:8080/api/v1/bookings \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"room_id":"<ROOM_UUID>","title":"Sprint Planning","attendee_count":4,"start_time":"2026-12-25T10:00:00Z","end_time":"2026-12-25T11:00:00Z"}'
```

### Create a Recurring Weekly Series
```bash
curl -s -X POST http://localhost:8080/api/v1/bookings/recurring \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"room_id":"<ROOM_UUID>","title":"Team Sync","attendee_count":4,"start_time":"2026-12-28T09:00:00Z","end_time":"2026-12-28T09:45:00Z","timezone":"UTC","frequency":"weekly","interval":1,"days_of_week":[1,3],"occurrences":4}'
```

### Check In / Cancel / View Notifications / Admin Utilization
```bash
curl -s -X POST http://localhost:8080/api/v1/bookings/<BOOKING_UUID>/check-in -H "Authorization: Bearer $TOKEN"
curl -s -X POST http://localhost:8080/api/v1/bookings/<BOOKING_UUID>/cancel -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d '{"reason":"Moved online"}'
curl -s "http://localhost:8080/api/v1/notifications?unread=true" -H "Authorization: Bearer $TOKEN"
curl -s "http://localhost:8080/api/v1/admin/analytics/utilization" -H "Authorization: Bearer $ADMIN_TOKEN"
```

---

## Running Tests

### Unit Tests (No DB Required)
```bash
cd backend
go test -v ./internal/config ./internal/service
```

### Full Integration & Concurrency Tests (Requires PostgreSQL)
Start PostgreSQL (for example via `docker compose up -d postgres`), then run:
```bash
cd backend
set TEST_DATABASE_URL=postgres://postgres:postgres_dev_only@localhost:5432/room_booking?sslmode=disable
go test -v -race ./...
```
*(In PowerShell: `$env:TEST_DATABASE_URL="postgres://postgres:postgres_dev_only@localhost:5432/room_booking?sslmode=disable"; go test -v ./...`)*

---

## Design Decisions & Known Limitations

- **Modular Monolith vs. Microservices**: Keeps transactional integrity (`bookings` + `booking_events` + `notifications`) atomic in a single ACID commit without distributed sagas or message brokers.
- **No External Email/Push Provider**: Notifications are persisted to the PostgreSQL inbox rather than pretending external email delivery succeeded in logs. Adding SMTP or webhook dispatch later only requires reading pending notification rows or adding an outbox worker.
- **Single Access JWT**: Uses stateless HS256 JWTs with active-user DB lookup in middleware; refresh tokens and token revocation lists are not included in this scope.
- **In-Process Polling Scheduler**: Works across multiple API replicas via `FOR UPDATE SKIP LOCKED`, with latency bounded by `WORKER_POLL_INTERVAL` (default `30s`).
- **Utilization Calculation**: Assumes uniform daily business hours (`BUSINESS_DAY_END_HOUR - BUSINESS_DAY_START_HOUR`, default 10h/day) in UTC across the queried range rather than per-holiday calendars.

---

## Additional Product Ideas

Evaluated and selected for highest user/admin value with minimal added complexity:

1. **Room Utilization Analytics (`GET /api/v1/admin/analytics/utilization`) — Implemented**:
   - *Value*: Gives facilities/ops teams visibility into booked hours, check-in vs. auto-release (no-show) rates, and under/over-utilized rooms.
   - *Complexity & Risk*: Low — single SQL aggregation over `rooms` and `bookings` with zero extra tables or infrastructure.
2. **Smart Best-Fit Room Recommendation (`GET /api/v1/rooms/available`) — Implemented**:
   - *Value*: Ranks available rooms matching capacity and equipment by smallest sufficient capacity ascending, reducing wasted large conference rooms.
   - *Complexity & Risk*: Low — deterministic SQL ordering, zero extra state.

*(Deferred ideas such as Waitlist or Approval Workflows require extra state machines and notification flows and were intentionally left out to avoid scope bloat.)*
