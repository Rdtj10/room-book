# API Design

Base path: `/api/v1` (plus `/health` and `/ready` at root for container health probes).

## 1. Conventions

- **Timestamps**: ISO 8601 / RFC3339 in UTC (`2026-12-23T09:00:00Z`). Offsets (e.g., `+07:00`) are accepted on input and normalized to UTC.
- **IDs**: UUID v4 strings.
- **Pagination**: Query params `page` (default `1`) and `limit` (default `20`, max `100`).
- **Response Envelope**:
  - Success (single resource):
    ```json
    {
      "data": { ... }
    }
    ```
  - Success (list):
    ```json
    {
      "data": [ ... ],
      "meta": {
        "page": 1,
        "limit": 20,
        "total": 42
      }
    }
    ```
  - Error:
    ```json
    {
      "error": {
        "code": "BOOKING_CONFLICT",
        "message": "Room is already booked for the requested time slot",
        "details": ...
      }
    }
    ```
- **HTTP Status Codes**:
  - `200 OK`, `201 Created`, `400 Bad Request` (malformed JSON/UUID), `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `409 Conflict` (overlapping slot, invalid state transition, duplicate email/room), `422 Unprocessable Entity` (semantic validation error, or `400` consistently — let's use `400` for syntax/missing fields and `422` for domain validation like `end_time <= start_time`, or unify cleanly; documented below).

## 2. Endpoints

### System
| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/health` | Public | Liveness probe (`200 OK`). |
| `GET` | `/ready` | Public | Readiness probe verifying PostgreSQL connectivity (`200 OK` or `503`). |

### Auth & Current User
| Method | Path | Auth | Description |
|---|---|---|---|
| `POST` | `/api/v1/auth/register` | Public | Register a new `user` (`email`, `full_name`, `password`). |
| `POST` | `/api/v1/auth/login` | Public | Authenticate and receive JWT access token + user profile. |
| `GET` | `/api/v1/auth/me` | Authenticated | Return current user's profile (`id`, `email`, `full_name`, `role`, `is_active`). |

### Rooms (User Discovery)
| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/api/v1/rooms` | Authenticated | List `active` rooms (filterable by `min_capacity`, `location`, `amenity`, `q`, paginated). |
| `GET` | `/api/v1/rooms/available` | Authenticated | Search available `active` rooms for `[start_time, end_time)` with optional `min_capacity`, `amenities`, `location`. Sorted by best-fit capacity ascending (smart recommendation), then name. |
| `GET` | `/api/v1/rooms/:id` | Authenticated | Get room details. |

### Bookings (User)
| Method | Path | Auth | Description |
|---|---|---|---|
| `POST` | `/api/v1/bookings` | Authenticated | Create a single booking (`room_id`, `title`, `description`, `attendee_count`, `start_time`, `end_time`). |
| `POST` | `/api/v1/bookings/recurring` | Authenticated | Create a recurring booking series (`room_id`, `title`, `description`, `attendee_count`, `start_time`, `end_time`, `timezone`, `frequency`, `interval`, `days_of_week`, `occurrences` or `until_date`). |
| `GET` | `/api/v1/bookings` | Authenticated | List current user's bookings (filterable by `status`, `from`, `to`, `room_id`, `upcoming=true`, paginated). |
| `GET` | `/api/v1/bookings/history` | Authenticated | List current user's historical/past/cancelled/released bookings with summary metadata. |
| `GET` | `/api/v1/bookings/:id` | Owner / Admin | Get single booking details. |
| `GET` | `/api/v1/bookings/:id/events` | Owner / Admin | Get audit/event history for a booking. |
| `PATCH` | `/api/v1/bookings/:id` | Owner / Admin | Update booking (`title`, `description`, `attendee_count`, `room_id`, `start_time`, `end_time`). |
| `POST` | `/api/v1/bookings/:id/cancel` | Owner / Admin | Cancel a `confirmed` booking (`reason` optional). |
| `POST` | `/api/v1/bookings/:id/check-in` | Owner / Admin | Check in to a `confirmed` booking within the check-in window. |
| `POST` | `/api/v1/booking-series/:id/cancel` | Owner / Admin | Cancel all future `confirmed` occurrences in a recurring series. |

### Notifications (User)
| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/api/v1/notifications` | Authenticated | List current user's notifications (filterable by `unread=true`, paginated, includes `unread_count` in meta). |
| `PATCH` | `/api/v1/notifications/:id/read` | Owner | Mark a single notification as read. |
| `POST` | `/api/v1/notifications/read-all` | Authenticated | Mark all current user's unread notifications as read. |

### Admin Operations
| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/api/v1/admin/rooms` | Admin | List all rooms including `maintenance` and `inactive`. |
| `POST` | `/api/v1/admin/rooms` | Admin | Create a new room. |
| `PATCH` | `/api/v1/admin/rooms/:id` | Admin | Update room details or operational `status` (`active`, `maintenance`, `inactive`; supports `cancel_existing=true`). |
| `DELETE` | `/api/v1/admin/rooms/:id` | Admin | Deactivate a room (`status = 'inactive'`; supports `cancel_existing=true`). |
| `GET` | `/api/v1/admin/bookings` | Admin | List and filter all bookings across all users and rooms. |
| `GET` | `/api/v1/admin/activity` | Admin | View chronological `booking_events` feed across the system (filterable by `event_type`, `room_id`, `user_id`, `from`, `to`). |
| `GET` | `/api/v1/admin/analytics/utilization` | Admin | Room utilization report (`from`, `to`, `room_id`): total booked hours, checked-in count, auto-released count, cancellation count, utilization percentage against configured daily business hours. |
