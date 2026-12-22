# Meeting Room Booking System

Full-stack meeting room booking technical assessment consisting of a **Go + PostgreSQL** modular-monolith backend (`backend/`) and an optional lightweight **Next.js App Router** frontend (`frontend/`).

---

## Repository Structure

```text
.
├── backend/                  # Go + PostgreSQL REST API, migrations, scheduler, Docker Compose
│   ├── cmd/api/main.go       # Server entrypoint, migrations, seed, background worker
│   ├── docs/                 # Phase 1 analysis (requirements, architecture, business-rules, api-design)
│   ├── internal/             # config, database, model, repository, service, handler, middleware, routes, worker, integration
│   ├── migrations/           # Embedded PostgreSQL SQL migrations (goose)
│   ├── Dockerfile
│   ├── docker-compose.yml
│   ├── README.md             # Backend-specific technical documentation
│   └── PROJECT_SUMMARY.md    # Backend operations & setup summary
└── frontend/                 # Lightweight Next.js + TypeScript + Tailwind CSS UI
    ├── app/
    │   ├── login/page.tsx        # Sign in & registration
    │   ├── rooms/page.tsx        # Room availability search & booking creation (single + recurring)
    │   ├── bookings/page.tsx     # My bookings, history, audit events, check-in, notifications
    │   └── admin/rooms/page.tsx  # Admin room management
    ├── components/
    │   ├── AuthProvider.tsx      # Session state & /api/v1/auth/me verification
    │   ├── AppShell.tsx          # Navigation bar & route guards
    │   └── StatusBadge.tsx
    ├── lib/
    │   ├── api.ts                # Centralized fetch client & error handling
    │   └── types.ts              # DTOs matching backend contracts
    ├── .env.example
    └── .env.local                # NEXT_PUBLIC_API_BASE_URL=http://localhost:8080
```

---

## Quick Start

### 1. Start the Backend (PostgreSQL + Go API)

Ensure **Docker Desktop** is running, then from `backend/`:

```powershell
cd backend
docker-compose up --build
```
*(Or `docker compose up --build` if using Docker Compose v2 plugin.)*

This automatically:
1. Starts PostgreSQL 16 (`localhost:5432`) with a persistent `pgdata` volume.
2. Builds and starts the non-root Go API server (`localhost:8080`).
3. Applies embedded SQL migrations (`migrations/00001_initial_schema.sql`).
4. Seeds demo users and rooms (`SEED_DATA=true`).
5. Starts the background scheduler for auto-release and reminders.

Verify health:
```powershell
curl.exe http://localhost:8080/health
curl.exe http://localhost:8080/ready
```

### 2. Start the Optional Frontend

In a second terminal, from `frontend/`:

```powershell
cd frontend
bun install   # if dependencies are not already installed
bun run dev
```

Open `http://localhost:3000`.

The frontend reads `NEXT_PUBLIC_API_BASE_URL=http://localhost:8080` from [frontend/.env.local](frontend/.env.local) (see [frontend/.env.example](frontend/.env.example)). Backend CORS defaults to allowing `http://localhost:3000`.

---

## Development Seed Accounts

When `SEED_DATA=true` (enabled by default in [backend/docker-compose.yml](backend/docker-compose.yml)):

| Role | Email | Password |
|---|---|---|
| `admin` | `admin@roombook.local` | `AdminPass123!` |
| `user` | `alice@roombook.local` | `UserPass123!` |
| `user` | `bob@roombook.local` | `UserPass123!` |

---

## Key Architecture & Design Principles

### Backend (`backend/`)
- **Database-Enforced Double-Booking Prevention**: PostgreSQL `EXCLUDE USING gist (room_id WITH =, tstzrange(start_time, end_time, '[)') WITH &&) WHERE (status IN ('confirmed', 'checked_in'))`.
- **Atomic Recurring Series**: Daily/weekly recurring bookings insert all occurrences inside one transaction and roll back completely on any conflict (`409 Conflict`).
- **Concurrency & Multi-Instance Safety**: Room locking (`FOR SHARE` on booking vs `FOR UPDATE` on admin room status updates) and `FOR UPDATE SKIP LOCKED` in background workers (`ProcessAutoReleases`, `ProcessReminders`, `ProcessCompletedBookings`).
- **Real Persisted Notifications**: Lifecycle events and deduplicated pre-meeting reminders (`30m` lead) are persisted in PostgreSQL `notifications`.
- **Auto-Release**: Bookings still `confirmed` after `10m` past `start_time` without check-in are automatically released and logged in `booking_events`.
- **Admin Utilization Analytics & Best-Fit Search**: Rooms are ranked by smallest sufficient capacity first on availability search, and admins can query utilization metrics at `GET /api/v1/admin/analytics/utilization`.

### Frontend (`frontend/`)
- **Strict Backend Source of Truth**: Uses native `fetch` in [frontend/lib/api.ts](frontend/lib/api.ts) directly against the Go API DTOs without duplicating booking conflict logic or mocking data.
- **Minimal Dependencies**: Next.js App Router, TypeScript, Tailwind CSS, and React state/context only (no Redux, Zustand, or React Query).
- **Pages Implemented**:
  - **Login (`/login`)**: Sign in & user registration via `/api/v1/auth/login` and `/api/v1/auth/register`.
  - **Room Availability & Create Booking (`/rooms`)**: Date, start/end time, min capacity, and facility search (`/api/v1/rooms/available`) paired with single and recurring reservation creation.
  - **My Bookings (`/bookings`)**: Upcoming bookings, history, audit events (`/api/v1/bookings/:id/events`), notifications (`/api/v1/notifications`), check-in, edit, and cancellation constrained to backend-allowed states.
  - **Admin Room Management (`/admin/rooms`)**: List, create, edit, deactivate rooms, and explicit confirmation flow when `409 ROOM_HAS_FUTURE_BOOKINGS` requires `cancel_existing=true`.

---

## Running Checks & Tests

### Backend Unit Tests
```powershell
cd backend
go vet ./...
go build ./...
go test -count=1 -v ./internal/config ./internal/service
```

### Backend PostgreSQL Integration & Concurrency Tests
Requires a running PostgreSQL instance (e.g. `docker-compose up -d postgres`):
```powershell
cd backend
$env:TEST_DATABASE_URL = "postgres://postgres:postgres_dev_only@localhost:5432/room_booking?sslmode=disable"
go test -count=1 -v ./internal/integration
```

### Frontend Typecheck, Lint & Build
```powershell
cd frontend
bun x tsc --noEmit
bun run lint
bun run build
```

---

## More Documentation
- Backend full guide: [backend/README.md](backend/README.md)
- Phase 1 specs: [backend/docs/requirements.md](backend/docs/requirements.md), [backend/docs/architecture.md](backend/docs/architecture.md), [backend/docs/business-rules.md](backend/docs/business-rules.md), [backend/docs/api-design.md](backend/docs/api-design.md)

## AI Assistance Disclosure
I used AI assistance to help generate the initial seed data and prepare project documentation, including the architecture overview, API design, business rules, requirements, and README.
Since I had limited time to complete this technical test, I prioritized building a functional MVP and focusing my development effort on implementing the core features and business logic.
The AI-generated documentation was intended to organize and describe the requirements and implementation of the application I had already developed, rather than replace the actual development work.
I reviewed the generated materials and used them as supporting documentation for the project.

## Open-Source Libraries

This project uses the following open-source libraries and frameworks.

### Backend

| Library | Version | Purpose |
|---|---|---|
| [Gin](https://github.com/gin-gonic/gin) | 1.12.0 | HTTP framework for REST API development and request handling |
| [go-playground/validator](https://github.com/go-playground/validator) | 10.30.1 | Request payload and input validation |
| [golang-jwt/jwt](https://github.com/golang-jwt/jwt) | 5.3.1 | JWT authentication and token validation |
| [Google UUID](https://github.com/google/uuid) | 1.6.0 | UUID generation and identifier handling |
| [pgx](https://github.com/jackc/pgx) | 5.13.0 | PostgreSQL driver and connection pool |
| [Goose](https://github.com/pressly/goose) | 3.30.2 | Database schema migration management |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | 0.62.0 | Cryptographic utilities, including bcrypt password hashing |

### Frontend

| Library | Version | Purpose |
|---|---|---|
| [Next.js](https://github.com/vercel/next.js) | 16.5.3 | React framework for routing and application structure |
| [React](https://github.com/facebook/react) | 19.3.1 | UI component library |
| [React DOM](https://github.com/facebook/react) | 19.3.0 | React rendering for the browser |
| [Tailwind CSS](https://github.com/tailwindlabs/tailwindcss) | 4.3.3 | Utility-first CSS styling |
| [TypeScript](https://github.com/microsoft/TypeScript) | 5.9.3 | Static typing for JavaScript |
| [ESLint](https://github.com/eslint/eslint) | 10.17.0 | Code linting and static analysis |
| [eslint-config-next](https://github.com/vercel/next.js) | 16.5.3 | Next.js-specific ESLint configuration |
| [@tailwindcss/turbopack](https://github.com/tailwindlabs/tailwindcss) | 4.3.3 | Tailwind CSS integration with Turbopack |

All listed libraries are open-source dependencies used by the project.