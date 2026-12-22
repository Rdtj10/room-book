# Business Rules

## 1. Users & Roles

- **Roles**: `user` and `admin`.
- **Self-Registration**: Public registration always creates a `user` with `is_active = true`. Any `role` field sent in registration payloads is ignored or rejected.
- **Deactivated Users**: Inactive users (`is_active = false`) cannot log in and are rejected (`401`/`403`) on authenticated requests.

## 2. Rooms & Operational Status

- **Statuses**:
  - `active`: Bookable and visible in availability search.
  - `maintenance`: Temporarily unavailable for new bookings; existing bookings remain unless explicitly cancelled by admin.
  - `inactive`: Deactivated (soft-retired) room; cannot be booked and is excluded from user availability search, while historical bookings remain intact.
- **Validation**:
  - `name` is required and unique (case-insensitive trimmed uniqueness on active/all rooms, or unique room code/name).
  - `capacity > 0`.
  - `amenities` is a normalized list of non-empty lowercase strings (e.g., `["projector", "whiteboard", "video_conference"]`).
- **Deactivation / Deletion Policy**:
  - `DELETE /api/v1/admin/rooms/:id` sets `status = 'inactive'` rather than physically deleting rows so booking history and audit logs remain intact.
  - Transitioning a room to `maintenance` or `inactive` when future `confirmed` bookings exist returns `409 Conflict` with the count of affected bookings unless `cancel_existing=true` is specified. When `cancel_existing=true`, future `confirmed` bookings are cancelled atomically, audit events are recorded, and affected users receive `room_unavailable` notifications.

## 3. Booking Lifecycle & State Machine

### Booking Statuses
- `confirmed`: Active reservation awaiting check-in. Occupies room time slot.
- `checked_in`: User checked in; room slot remains occupied and is immune to auto-release.
- `cancelled`: Cancelled by the booking owner or an admin before start/completion. Frees the time slot immediately.
- `released`: Automatically released by the system because check-in did not occur within the grace period. Frees the time slot immediately.
- `completed`: Checked-in booking whose `end_time` has passed (finalized by background maintenance or queryable as completed).

### Valid State Transitions
| From | To | Actor | Conditions |
|---|---|---|---|
| *(new)* | `confirmed` | `user`, `admin` | Room is `active`; `start_time >= now` (allow small 1m clock skew? No, `start_time > now - 1m` or strict future); `end_time > start_time`; duration within `[15m, 12h]`; no overlapping `confirmed`/`checked_in` booking on the room. |
| `confirmed` | `checked_in` | owner, `admin` | Current time is within `[start_time - 15m, start_time + 10m]` and `< end_time`. |
| `confirmed` | `cancelled` | owner, `admin` | `end_time > now` (cannot cancel an already ended booking; past bookings must not be retroactively cancelled). |
| `confirmed` | `released` | `system` | `now >= start_time + 10m` (configurable grace period) and `checked_in_at IS NULL`. |
| `checked_in` | `completed` | `system` | `now >= end_time`. |

Invalid transitions (e.g., checking in to a `cancelled` or `released` booking, or updating a `cancelled`/`released`/`completed` booking) return `409 Conflict`.

## 4. Booking Creation & Update Rules

- **Time Bounds**:
  - `start_time < end_time`.
  - Minimum duration: `15 minutes`.
  - Maximum duration: `12 hours` (`720 minutes`) per single booking.
  - Bookings cannot be created in the past (`start_time` must be `>= NOW() - 1 minute` to tolerate minor client clock skew, or strictly `>= NOW()`).
  - Maximum advance booking horizon: `180 days` from `NOW()`.
- **Half-Open Intervals**: Intervals are `[start_time, end_time)`. Adjacent bookings (`10:00–11:00` and `11:00–12:00`) do NOT overlap.
- **Updates**:
  - Only `confirmed` bookings whose `start_time > NOW()` can be rescheduled (`start_time`/`end_time`/`room_id` changed).
  - Title/description/attendee_count can be updated while `confirmed` or `checked_in` before `end_time`.
  - Changing `room_id` requires the target room to be `active` and `capacity >= attendee_count` (if `attendee_count` is specified).
  - Rescheduling resets `reminder_sent_at = NULL` if the new `start_time` is moved beyond the reminder window so the user receives an accurate reminder for the new time.

## 5. Recurring Bookings

- **Supported Frequencies**: `daily`, `weekly`.
- **Parameters**:
  - `frequency`: `daily` | `weekly`
  - `interval`: integer >= 1 (e.g., every 1 week or every 2 weeks), max 12.
  - `days_of_week`: required for `weekly` (array of ISO/Go weekdays `0..6` or `MO..SU`); defaults to the weekday of `start_time` if omitted.
  - Termination: either `occurrences` (`1..52`) or `until_date` (<= `180 days` from first occurrence). Exactly one must be provided.
- **Generation & Timezone Handling**:
  - Client supplies `start_time`, `end_time` (duration derived from `end_time - start_time`), and an optional IANA `timezone` (default `UTC`) so recurring wall-clock times (e.g., 09:00 `Asia/Jakarta` or `America/New_York` across DST) map cleanly to UTC instants before persistence.
- **Conflict Handling**:
  - All occurrences are generated and inserted inside one database transaction.
  - If any occurrence violates the PostgreSQL exclusion constraint (or room capacity/status), the entire transaction rolls back and returns `409 Conflict` listing the conflicting time ranges.
- **Series Cancellation**:
  - Cancelling a series cancels all `confirmed` occurrences with `start_time > NOW()` in that series atomically, records audit events, and creates one summary notification (or per-series notification).

## 6. Check-in & Auto-Release Rules

- **Check-in Window**: Opens `15 minutes` (`CHECKIN_EARLY_MINUTES`) before `start_time` and closes `10 minutes` (`AUTO_RELEASE_GRACE_MINUTES`) after `start_time`.
- **Auto-Release Eligibility**:
  - Status is `confirmed`
  - `checked_in_at IS NULL`
  - `NOW() >= start_time + AUTO_RELEASE_GRACE_MINUTES`
- **Auto-Release Effects**:
  - Status changes to `released`, `released_at = NOW()`.
  - `booking_events` records `auto_released` with `actor_type = 'system'`.
  - `notifications` records a `booking_released` notification for the booking owner.
  - Because `released` is outside the exclusion constraint `WHERE (status IN ('confirmed', 'checked_in'))`, the room immediately becomes available for new bookings.

## 7. Notifications & Reminders

- **Event Notifications** (created inside the same DB transaction as the triggering mutation):
  - `booking_confirmed`: on single or series creation.
  - `booking_updated`: on booking time/room change (or admin modification).
  - `booking_cancelled`: on cancellation by user or admin (including room maintenance/deactivation cancellation).
  - `booking_released`: when auto-release frees an unused booking.
- **Reminder Notifications**:
  - Triggered by the background reminder worker when `status = 'confirmed'`, `reminder_sent_at IS NULL`, and `start_time` is within `(NOW(), NOW() + REMINDER_LEAD_MINUTES]` (default `30 minutes`).
  - If a booking is created with `start_time` already inside the reminder window (e.g., 10 minutes from now), we either skip sending a redundant immediate reminder alongside `booking_confirmed` (recommended: set `reminder_sent_at = NOW()` on creation when `start_time <= NOW() + lead_time`, or send only if `> 5m` away). Marking `reminder_sent_at = NOW()` when created within the lead window avoids double-notifying the user within seconds of booking.
  - Enforced idempotency: `bookings.reminder_sent_at` + partial unique index on `notifications (booking_id) WHERE type = 'booking_reminder'`.

## 8. Authorization Rules

- **User**:
  - Can search/view `active` rooms (and view details of rooms referenced by their own historical bookings).
  - Can create bookings for themselves (`user_id` always taken from JWT subject).
  - Can view, update, cancel, check in to, and view history of **only their own** bookings (`booking.user_id == authUser.ID`).
  - Can view and mark read **only their own** notifications.
- **Admin**:
  - Can create, update, deactivate/reactivate rooms and change operational status.
  - Can view all bookings, all booking history/activity, and utilization analytics.
  - Can update or cancel any user's booking (with audit trail recording `actor_type = 'admin'`).
