# Requirements Breakdown

## 1. Existing Project Inspection

Inspected `D:\Code\test-bakcend\backend`:
- **Module**: `backend` (`go 1.25.0` in `go.mod`; local toolchain `go1.27.5`).
- **Existing Dependencies**: `github.com/gin-gonic/gin v1.12.0` (includes `go-playground/validator/v10` and `golang.org/x/crypto` indirectly).
- **Existing Code**: `cmd/api/main.go` starts a Gin HTTP server on `:8080` with `GET /health`.
- **Existing Directories**: `cmd/api`, `docs`, `migrations`, `internal/{config,database,handler,middleware,model,repository,routes,service}` — all currently empty except `cmd/api/main.go`.
- **Sibling Workspace**: `D:\Code\test-bakcend\frontend` is a fresh Next.js 16 starter template with no backend API calls implemented yet.

## 2. Functional Requirements

### User Capabilities
1. **Authentication & Profile**: Register (`user` role only), log in, and inspect current authenticated user context.
2. **Room Discovery & Availability Search**: List rooms and search available rooms by time range (`start_time`, `end_time`), minimum capacity, location/floor, and required amenities/equipment.
3. **Single Booking Management**: Create, view, update (reschedule/resize/update title/attendees), and cancel own bookings.
4. **Recurring Bookings**: Create recurring booking series (`daily`, `weekly`, with interval, weekdays for weekly, and end date or occurrence count) and cancel remaining future occurrences in a series.
5. **Check-in**: Check in to an upcoming/starting confirmed booking within the allowed check-in window to prevent automatic release.
6. **Booking History**: View personal booking history (past, cancelled, auto-released, completed) and per-booking audit events.
7. **Notifications & Reminders**: View persistent in-app notifications for booking lifecycle events and pre-meeting reminders, and mark notifications as read.

### Admin Capabilities
1. **Room Management**: Create, update, deactivate/reactivate rooms, and manage operational status (`active`, `maintenance`, `inactive`).
2. **Booking Oversight**: View and filter all bookings across users/rooms, update or cancel any booking when operationally required.
3. **Utilization & Activity**: View per-room utilization metrics (booked hours, check-in vs. auto-release rates, booking counts) and system-wide booking activity logs.

### System Automation
1. **Auto-Release Worker**: Automatically release `confirmed` bookings that were not checked into before the grace period expires, freeing the room for other users.
2. **Reminder Worker**: Automatically emit pre-meeting reminder notifications once per confirmed booking before `start_time`.

## 3. Non-Functional Requirements

- **Database Integrity**: Prevent overlapping active bookings at the PostgreSQL level (GiST exclusion constraint), not via check-then-insert application code.
- **Multi-Instance Safety**: All concurrency controls and background jobs must rely on PostgreSQL transactions, row locking (`FOR UPDATE SKIP LOCKED`), and constraints rather than in-memory mutexes.
- **Security**: `bcrypt` password hashing, signed JWT authentication, server-side role and ownership enforcement, parameterized SQL queries, sanitized error responses, environment-driven secrets, and explicit CORS configuration.
- **Time Handling**: Persist all timestamps in UTC (`TIMESTAMPTZ`) and require RFC3339 timestamps with timezone offsets on API inputs.
- **Reproducibility**: Run the full stack (`postgres` + `api` with auto-migrations and deterministic seed data) via `docker compose up --build`.

## 4. Justified Dependencies

Standard library covers HTTP server lifecycle, `context`, JSON, `time`, `crypto/rand`, and `net/http/httptest`. External dependencies are restricted to concrete needs:
1. `github.com/gin-gonic/gin` (already installed): HTTP routing, middleware, JSON binding/validation.
2. `github.com/jackc/pgx/v5` + `pgxpool`: High-performance PostgreSQL driver with native `TIMESTAMPTZ`, `UUID`, `JSONB`, transaction helpers, and PostgreSQL error code inspection (`pgconn.PgError` SQLSTATE `23P01` exclusion violation).
3. `github.com/golang-jwt/jwt/v5`: Standard HS256 JWT signing and verification.
4. `golang.org/x/crypto` (promote from indirect to direct in `go.mod`): `bcrypt` password hashing.
5. `github.com/google/uuid`: UUID generation and parsing/validation for primary keys and API path parameters.
6. `github.com/golang-migrate/migrate/v4` (or embedded SQL runner using `pgx` + `schema_migrations` table): Using `golang-migrate/v4` (or a small deterministic embedded SQL migration runner) keeps schema changes versioned and repeatable. A tiny embedded SQL migration runner in `internal/database` avoids pulling dozens of indirect cloud/DB drivers that `golang-migrate` imports unless restricted via build tags; alternatively `golang-migrate/v4` with `pgx/v5` source/iofs driver. Decision: use `embed.FS` + a clean, checksummed `schema_migrations` runner in `internal/database` (or `pressly/goose/v3` which is lightweight). Let's prefer `github.com/pressly/goose/v3` (small, supports `embed.FS` and `database/sql` via `pgx/v5/stdlib`, reversible `-- +goose Up` / `-- +goose Down` SQL files).

## 5. Selected Product Enhancements (Scope-Aligned)

From the candidate ideas, two fit naturally with low complexity and high value:
1. **Room Utilization Analytics for Admins**: Aggregates booked hours, completed/checked-in ratio, and auto-release (no-show) rate over configurable date ranges (`GET /api/v1/admin/analytics/utilization`). Requires only SQL aggregation over existing `bookings` data.
2. **Smart Best-Fit Room Ranking**: When searching available rooms with a requested `capacity` and optional `amenities`, rank available rooms by smallest sufficient capacity first (best-fit) so small meetings do not consume large conference rooms unnecessarily.

## 6. Identified Ambiguities & Proposed Defaults

| Ambiguity | Proposed Default | Needs Confirmation? |
|---|---|---|
| Recurring booking conflict behavior | Atomic all-or-nothing: reject the entire series (`409 Conflict` with conflicting slots) if any occurrence conflicts. | Optional confirmation (could later support `skip_conflicts` flag). |
| Max recurring horizon / count | Max `52` occurrences or `180` days ahead per series to prevent unbounded table growth. | Documented assumption unless different limit preferred. |
| Check-in window & grace period | Check-in opens `15` minutes before `start_time`; auto-release triggers `15` minutes after `start_time` (`MIN_BOOKING_DURATION=15m`, recommended `>=30m` to yield usable released time, or `10m` grace). Let's propose `15m` early check-in, `10m` grace period, `15m` min duration. | Yes — confirm preferred grace period (`10m` vs `15m`). |
| Reminder lead time | `30` minutes before `start_time`. | Documented assumption (configurable via env). |
| Room status change with future bookings | Setting a room to `maintenance` or `inactive` fails with `409 Conflict` if future active bookings exist unless `cancel_existing=true` is explicitly passed (which cancels them and notifies owners atomically). | Yes — confirm if explicit opt-in cancellation is preferred over silent auto-cancel. |
| Notification delivery channel | Real persisted in-app inbox (`notifications` table) marked `delivered`; no fake email logging. Optional SMTP if configured via env. | Confirm in-app persistence satisfies notification requirement. |
| Completed booking status | Confirmed/checked-in bookings whose `end_time` has passed can be transitioned to `completed` lazily or via periodic job (optional) or treated as past; having a `completed` transition for `checked_in` bookings past `end_time` keeps analytics and status clear. | Documented assumption. |
