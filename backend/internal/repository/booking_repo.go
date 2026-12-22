package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type BookingRepository struct{}

func NewBookingRepository() *BookingRepository {
	return &BookingRepository{}
}

func (r *BookingRepository) CreateSeries(ctx context.Context, db DBTX, s model.BookingSeries) (model.BookingSeries, error) {
	const q = `
		INSERT INTO booking_series (
			id, user_id, room_id, title, frequency, interval_count, days_of_week, timezone, starts_on, until_at, occurrence_count
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, user_id, room_id, title, frequency, interval_count, days_of_week, timezone, starts_on, until_at, occurrence_count, created_at
	`
	var out model.BookingSeries
	err := db.QueryRow(ctx, q,
		s.ID, s.UserID, s.RoomID, s.Title, s.Frequency, s.IntervalCount,
		s.DaysOfWeek, s.Timezone, s.StartsOn.UTC(), s.UntilAt, s.OccurrenceCount,
	).Scan(
		&out.ID, &out.UserID, &out.RoomID, &out.Title, &out.Frequency, &out.IntervalCount,
		&out.DaysOfWeek, &out.Timezone, &out.StartsOn, &out.UntilAt, &out.OccurrenceCount, &out.CreatedAt,
	)
	if err != nil {
		return model.BookingSeries{}, fmt.Errorf("create booking series: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) GetSeriesByID(ctx context.Context, db DBTX, id uuid.UUID) (model.BookingSeries, error) {
	const q = `
		SELECT id, user_id, room_id, title, frequency, interval_count, days_of_week, timezone, starts_on, until_at, occurrence_count, created_at
		FROM booking_series
		WHERE id = $1
	`
	var out model.BookingSeries
	err := db.QueryRow(ctx, q, id).Scan(
		&out.ID, &out.UserID, &out.RoomID, &out.Title, &out.Frequency, &out.IntervalCount,
		&out.DaysOfWeek, &out.Timezone, &out.StartsOn, &out.UntilAt, &out.OccurrenceCount, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.BookingSeries{}, model.NewAppError(model.ErrNotFound, "SERIES_NOT_FOUND", "Booking series not found")
		}
		return model.BookingSeries{}, fmt.Errorf("get booking series: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) Create(ctx context.Context, db DBTX, b model.Booking) (model.Booking, error) {
	const q = `
		INSERT INTO bookings (
			id, series_id, user_id, room_id, title, description, attendee_count,
			start_time, end_time, status, reminder_sent_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, series_id, user_id, room_id, title, description, attendee_count,
		          start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		          cancellation_reason, reminder_sent_at, created_at, updated_at
	`
	out, err := scanBookingBase(db.QueryRow(ctx, q,
		b.ID, b.SeriesID, b.UserID, b.RoomID, b.Title, b.Description, b.AttendeeCount,
		b.StartTime.UTC(), b.EndTime.UTC(), b.Status, b.ReminderSentAt,
	))
	if err != nil {
		if IsExclusionViolation(err) {
			return model.Booking{}, model.NewAppError(model.ErrConflict, "BOOKING_CONFLICT", "Room is already booked for the requested time slot")
		}
		return model.Booking{}, fmt.Errorf("create booking: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) GetByID(ctx context.Context, db DBTX, id uuid.UUID) (model.Booking, error) {
	const q = `
		SELECT b.id, b.series_id, b.user_id, b.room_id, rm.name, rm.location, u.email, u.full_name,
		       b.title, b.description, b.attendee_count,
		       b.start_time, b.end_time, b.status, b.checked_in_at, b.cancelled_at, b.released_at,
		       b.cancellation_reason, b.reminder_sent_at, b.created_at, b.updated_at
		FROM bookings b
		JOIN rooms rm ON rm.id = b.room_id
		JOIN users u ON u.id = b.user_id
		WHERE b.id = $1
	`
	out, err := scanBookingRich(db.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, model.NewAppError(model.ErrNotFound, "BOOKING_NOT_FOUND", "Booking not found")
		}
		return model.Booking{}, fmt.Errorf("get booking: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (model.Booking, error) {
	const q = `
		SELECT id, series_id, user_id, room_id, title, description, attendee_count,
		       start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		       cancellation_reason, reminder_sent_at, created_at, updated_at
		FROM bookings
		WHERE id = $1
		FOR UPDATE
	`
	out, err := scanBookingBase(tx.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, model.NewAppError(model.ErrNotFound, "BOOKING_NOT_FOUND", "Booking not found")
		}
		return model.Booking{}, fmt.Errorf("lock booking for update: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) Update(ctx context.Context, db DBTX, b model.Booking) (model.Booking, error) {
	const q = `
		UPDATE bookings
		SET room_id = $2,
		    title = $3,
		    description = $4,
		    attendee_count = $5,
		    start_time = $6,
		    end_time = $7,
		    status = $8,
		    checked_in_at = $9,
		    cancelled_at = $10,
		    released_at = $11,
		    cancellation_reason = $12,
		    reminder_sent_at = $13,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, series_id, user_id, room_id, title, description, attendee_count,
		          start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		          cancellation_reason, reminder_sent_at, created_at, updated_at
	`
	out, err := scanBookingBase(db.QueryRow(ctx, q,
		b.ID, b.RoomID, b.Title, b.Description, b.AttendeeCount,
		b.StartTime.UTC(), b.EndTime.UTC(), b.Status, b.CheckedInAt, b.CancelledAt, b.ReleasedAt,
		b.CancellationReason, b.ReminderSentAt,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, model.NewAppError(model.ErrNotFound, "BOOKING_NOT_FOUND", "Booking not found")
		}
		if IsExclusionViolation(err) {
			return model.Booking{}, model.NewAppError(model.ErrConflict, "BOOKING_CONFLICT", "Room is already booked for the requested time slot")
		}
		return model.Booking{}, fmt.Errorf("update booking: %w", err)
	}
	return out, nil
}

func (r *BookingRepository) FindOverlappingSlots(ctx context.Context, db DBTX, roomID uuid.UUID, start, end time.Time, excludeBookingID *uuid.UUID) ([]model.TimeSlot, error) {
	var rows pgx.Rows
	var err error
	if excludeBookingID != nil {
		rows, err = db.Query(ctx, `
			SELECT start_time, end_time
			FROM bookings
			WHERE room_id = $1
			  AND id <> $2
			  AND status IN ('confirmed', 'checked_in')
			  AND tstzrange(start_time, end_time, '[)') && tstzrange($3, $4, '[)')
			ORDER BY start_time ASC
		`, roomID, *excludeBookingID, start.UTC(), end.UTC())
	} else {
		rows, err = db.Query(ctx, `
			SELECT start_time, end_time
			FROM bookings
			WHERE room_id = $1
			  AND status IN ('confirmed', 'checked_in')
			  AND tstzrange(start_time, end_time, '[)') && tstzrange($2, $3, '[)')
			ORDER BY start_time ASC
		`, roomID, start.UTC(), end.UTC())
	}
	if err != nil {
		return nil, fmt.Errorf("find overlapping slots: %w", err)
	}
	defer rows.Close()

	var slots []model.TimeSlot
	for rows.Next() {
		var slot model.TimeSlot
		if err := rows.Scan(&slot.StartTime, &slot.EndTime); err != nil {
			return nil, fmt.Errorf("scan overlapping slot: %w", err)
		}
		slots = append(slots, slot)
	}
	return slots, rows.Err()
}

func (r *BookingRepository) List(ctx context.Context, db DBTX, filter model.BookingFilter) ([]model.Booking, int64, error) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 6)

	if filter.UserID != nil {
		args = append(args, *filter.UserID)
		clauses = append(clauses, fmt.Sprintf("b.user_id = $%d", len(args)))
	}
	if filter.RoomID != nil {
		args = append(args, *filter.RoomID)
		clauses = append(clauses, fmt.Sprintf("b.room_id = $%d", len(args)))
	}
	if filter.Status != nil {
		args = append(args, *filter.Status)
		clauses = append(clauses, fmt.Sprintf("b.status = $%d", len(args)))
	}
	if filter.From != nil {
		args = append(args, filter.From.UTC())
		clauses = append(clauses, fmt.Sprintf("b.end_time > $%d", len(args)))
	}
	if filter.To != nil {
		args = append(args, filter.To.UTC())
		clauses = append(clauses, fmt.Sprintf("b.start_time < $%d", len(args)))
	}
	if filter.UpcomingOnly {
		args = append(args, filter.Now.UTC())
		clauses = append(clauses, fmt.Sprintf("b.end_time > $%d AND b.status IN ('confirmed', 'checked_in')", len(args)))
	}
	if filter.HistoryOnly {
		args = append(args, filter.Now.UTC())
		clauses = append(clauses, fmt.Sprintf("(b.end_time <= $%d OR b.status IN ('cancelled', 'released', 'completed'))", len(args)))
	}

	where := strings.Join(clauses, " AND ")
	var total int64
	if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM bookings b WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count bookings: %w", err)
	}

	orderBy := "b.start_time DESC"
	if filter.UpcomingOnly {
		orderBy = "b.start_time ASC"
	}

	limitArg := len(args) + 1
	offsetArg := len(args) + 2
	q := fmt.Sprintf(`
		SELECT b.id, b.series_id, b.user_id, b.room_id, rm.name, rm.location, u.email, u.full_name,
		       b.title, b.description, b.attendee_count,
		       b.start_time, b.end_time, b.status, b.checked_in_at, b.cancelled_at, b.released_at,
		       b.cancellation_reason, b.reminder_sent_at, b.created_at, b.updated_at
		FROM bookings b
		JOIN rooms rm ON rm.id = b.room_id
		JOIN users u ON u.id = b.user_id
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d
	`, where, orderBy, limitArg, offsetArg)

	rows, err := db.Query(ctx, q, append(args, filter.Pagination.Limit, filter.Pagination.Offset())...)
	if err != nil {
		return nil, 0, fmt.Errorf("list bookings: %w", err)
	}
	defer rows.Close()

	items := make([]model.Booking, 0)
	for rows.Next() {
		b, err := scanBookingRich(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan booking row: %w", err)
		}
		items = append(items, b)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate bookings: %w", err)
	}
	return items, total, nil
}

func (r *BookingRepository) CancelFutureSeriesOccurrences(ctx context.Context, tx pgx.Tx, seriesID uuid.UUID, now time.Time, reason string) ([]model.Booking, error) {
	const q = `
		UPDATE bookings
		SET status = 'cancelled',
		    cancelled_at = $3,
		    cancellation_reason = $4,
		    updated_at = NOW()
		WHERE id IN (
			SELECT id FROM bookings
			WHERE series_id = $1
			  AND status = 'confirmed'
			  AND start_time > $2
			FOR UPDATE
		)
		RETURNING id, series_id, user_id, room_id, title, description, attendee_count,
		          start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		          cancellation_reason, reminder_sent_at, created_at, updated_at
	`
	rows, err := tx.Query(ctx, q, seriesID, now.UTC(), now.UTC(), reason)
	if err != nil {
		return nil, fmt.Errorf("cancel future series occurrences: %w", err)
	}
	defer rows.Close()

	var updated []model.Booking
	for rows.Next() {
		b, err := scanBookingBase(rows)
		if err != nil {
			return nil, fmt.Errorf("scan cancelled series occurrence: %w", err)
		}
		updated = append(updated, b)
	}
	return updated, rows.Err()
}

func (r *BookingRepository) CountFutureConfirmedByRoom(ctx context.Context, tx pgx.Tx, roomID uuid.UUID, now time.Time) (int64, error) {
	var count int64
	err := tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM bookings
		WHERE room_id = $1 AND status = 'confirmed' AND start_time > $2
	`, roomID, now.UTC()).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count future confirmed bookings: %w", err)
	}
	return count, nil
}

func (r *BookingRepository) CancelFutureConfirmedByRoom(ctx context.Context, tx pgx.Tx, roomID, adminID uuid.UUID, now time.Time, reason string) (int64, error) {
	const q = `
		UPDATE bookings
		SET status = 'cancelled',
		    cancelled_at = $3,
		    cancellation_reason = $4,
		    updated_at = NOW()
		WHERE id IN (
			SELECT id FROM bookings
			WHERE room_id = $1
			  AND status = 'confirmed'
			  AND start_time > $2
			FOR UPDATE
		)
		RETURNING id, series_id, user_id, room_id, title, description, attendee_count,
		          start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		          cancellation_reason, reminder_sent_at, created_at, updated_at
	`
	rows, err := tx.Query(ctx, q, roomID, now.UTC(), now.UTC(), reason)
	if err != nil {
		return 0, fmt.Errorf("cancel future room bookings: %w", err)
	}
	var cancelled []model.Booking
	for rows.Next() {
		b, err := scanBookingBase(rows)
		if err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan cancelled room booking: %w", err)
		}
		cancelled = append(cancelled, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	prev := model.BookingStatusConfirmed
	for _, b := range cancelled {
		if err := r.InsertEvent(ctx, tx, model.BookingEvent{
			ID:             uuid.New(),
			BookingID:      b.ID,
			ActorUserID:    &adminID,
			ActorType:      model.ActorAdmin,
			EventType:      model.EventAdminCancelled,
			PreviousStatus: &prev,
			NewStatus:      model.BookingStatusCancelled,
			Metadata:       map[string]any{"reason": reason},
		}); err != nil {
			return 0, err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO notifications (id, user_id, booking_id, type, title, message)
			VALUES ($1, $2, $3, 'room_unavailable', $4, $5)
		`, uuid.New(), b.UserID, b.ID,
			"Booking cancelled due to room status change",
			fmt.Sprintf("Your booking %q (%s - %s UTC) was cancelled: %s.",
				b.Title, b.StartTime.UTC().Format("2006-01-02 15:04"), b.EndTime.UTC().Format("15:04"), reason),
		)
		if err != nil {
			return 0, fmt.Errorf("insert room unavailable notification: %w", err)
		}
	}

	return int64(len(cancelled)), nil
}

func (r *BookingRepository) InsertEvent(ctx context.Context, db DBTX, ev model.BookingEvent) error {
	metaBytes, err := json.Marshal(ev.Metadata)
	if err != nil {
		metaBytes = []byte("{}")
	}
	const q = `
		INSERT INTO booking_events (id, booking_id, actor_user_id, actor_type, event_type, previous_status, new_status, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
	`
	_, err = db.Exec(ctx, q,
		ev.ID, ev.BookingID, ev.ActorUserID, ev.ActorType, ev.EventType, ev.PreviousStatus, ev.NewStatus, string(metaBytes),
	)
	if err != nil {
		return fmt.Errorf("insert booking event: %w", err)
	}
	return nil
}

func (r *BookingRepository) ListEventsByBooking(ctx context.Context, db DBTX, bookingID uuid.UUID) ([]model.BookingEvent, error) {
	const q = `
		SELECT id, booking_id, actor_user_id, actor_type, event_type, previous_status, new_status, metadata, created_at
		FROM booking_events
		WHERE booking_id = $1
		ORDER BY created_at ASC
	`
	rows, err := db.Query(ctx, q, bookingID)
	if err != nil {
		return nil, fmt.Errorf("list booking events: %w", err)
	}
	defer rows.Close()

	return collectEvents(rows)
}

func (r *BookingRepository) ListActivity(ctx context.Context, db DBTX, filter model.ActivityFilter) ([]model.BookingEvent, int64, error) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 5)

	if filter.EventType != nil {
		args = append(args, *filter.EventType)
		clauses = append(clauses, fmt.Sprintf("e.event_type = $%d", len(args)))
	}
	if filter.RoomID != nil {
		args = append(args, *filter.RoomID)
		clauses = append(clauses, fmt.Sprintf("b.room_id = $%d", len(args)))
	}
	if filter.UserID != nil {
		args = append(args, *filter.UserID)
		clauses = append(clauses, fmt.Sprintf("b.user_id = $%d", len(args)))
	}
	if filter.From != nil {
		args = append(args, filter.From.UTC())
		clauses = append(clauses, fmt.Sprintf("e.created_at >= $%d", len(args)))
	}
	if filter.To != nil {
		args = append(args, filter.To.UTC())
		clauses = append(clauses, fmt.Sprintf("e.created_at <= $%d", len(args)))
	}

	where := strings.Join(clauses, " AND ")
	var total int64
	countQ := "SELECT COUNT(*) FROM booking_events e JOIN bookings b ON b.id = e.booking_id WHERE " + where
	if err := db.QueryRow(ctx, countQ, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count activity events: %w", err)
	}

	limitArg := len(args) + 1
	offsetArg := len(args) + 2
	q := fmt.Sprintf(`
		SELECT e.id, e.booking_id, e.actor_user_id, e.actor_type, e.event_type, e.previous_status, e.new_status, e.metadata, e.created_at
		FROM booking_events e
		JOIN bookings b ON b.id = e.booking_id
		WHERE %s
		ORDER BY e.created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, limitArg, offsetArg)

	rows, err := db.Query(ctx, q, append(args, filter.Pagination.Limit, filter.Pagination.Offset())...)
	if err != nil {
		return nil, 0, fmt.Errorf("list activity events: %w", err)
	}
	defer rows.Close()

	events, err := collectEvents(rows)
	if err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

// ClaimExpiredUncheckedBookings locks a batch of confirmed bookings past the auto-release deadline.
func (r *BookingRepository) ClaimExpiredUncheckedBookings(ctx context.Context, tx pgx.Tx, deadline time.Time, limit int) ([]model.Booking, error) {
	const q = `
		SELECT id, series_id, user_id, room_id, title, description, attendee_count,
		       start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		       cancellation_reason, reminder_sent_at, created_at, updated_at
		FROM bookings
		WHERE status = 'confirmed'
		  AND checked_in_at IS NULL
		  AND start_time <= $1
		ORDER BY start_time ASC
		FOR UPDATE SKIP LOCKED
		LIMIT $2
	`
	rows, err := tx.Query(ctx, q, deadline.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("claim expired bookings: %w", err)
	}
	defer rows.Close()

	var out []model.Booking
	for rows.Next() {
		b, err := scanBookingBase(rows)
		if err != nil {
			return nil, fmt.Errorf("scan expired booking: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ClaimBookingsDueForReminder locks a batch of confirmed bookings inside the pre-meeting reminder window.
func (r *BookingRepository) ClaimBookingsDueForReminder(ctx context.Context, tx pgx.Tx, now, windowEnd time.Time, limit int) ([]model.Booking, error) {
	const q = `
		SELECT id, series_id, user_id, room_id, title, description, attendee_count,
		       start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		       cancellation_reason, reminder_sent_at, created_at, updated_at
		FROM bookings
		WHERE status = 'confirmed'
		  AND reminder_sent_at IS NULL
		  AND start_time > $1
		  AND start_time <= $2
		ORDER BY start_time ASC
		FOR UPDATE SKIP LOCKED
		LIMIT $3
	`
	rows, err := tx.Query(ctx, q, now.UTC(), windowEnd.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("claim reminder bookings: %w", err)
	}
	defer rows.Close()

	var out []model.Booking
	for rows.Next() {
		b, err := scanBookingBase(rows)
		if err != nil {
			return nil, fmt.Errorf("scan reminder booking: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ClaimEndedCheckedInBookings locks checked-in bookings whose end_time has passed.
func (r *BookingRepository) ClaimEndedCheckedInBookings(ctx context.Context, tx pgx.Tx, now time.Time, limit int) ([]model.Booking, error) {
	const q = `
		SELECT id, series_id, user_id, room_id, title, description, attendee_count,
		       start_time, end_time, status, checked_in_at, cancelled_at, released_at,
		       cancellation_reason, reminder_sent_at, created_at, updated_at
		FROM bookings
		WHERE status = 'checked_in'
		  AND end_time <= $1
		ORDER BY end_time ASC
		FOR UPDATE SKIP LOCKED
		LIMIT $2
	`
	rows, err := tx.Query(ctx, q, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("claim ended checked-in bookings: %w", err)
	}
	defer rows.Close()

	var out []model.Booking
	for rows.Next() {
		b, err := scanBookingBase(rows)
		if err != nil {
			return nil, fmt.Errorf("scan ended booking: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *BookingRepository) GetRoomUtilization(ctx context.Context, db DBTX, from, to time.Time, roomID *uuid.UUID, dailyBusinessHours float64) ([]model.RoomUtilizationReport, error) {
	days := to.Sub(from).Hours() / 24.0
	if days < 1 {
		days = 1
	}
	availableHours := days * dailyBusinessHours

	args := []any{from.UTC(), to.UTC()}
	roomFilter := ""
	if roomID != nil {
		args = append(args, *roomID)
		roomFilter = "WHERE rm.id = $3"
	}

	q := fmt.Sprintf(`
		SELECT rm.id,
		       rm.name,
		       rm.location,
		       rm.capacity,
		       rm.status,
		       COUNT(b.id) AS total_bookings,
		       COUNT(b.id) FILTER (WHERE b.status IN ('checked_in', 'completed')) AS checked_in_count,
		       COUNT(b.id) FILTER (WHERE b.status = 'released') AS auto_released_count,
		       COUNT(b.id) FILTER (WHERE b.status = 'cancelled') AS cancelled_count,
		       COALESCE(SUM(
		           CASE
		               WHEN b.status IN ('confirmed', 'checked_in', 'completed') THEN
		                   EXTRACT(EPOCH FROM (LEAST(b.end_time, $2) - GREATEST(b.start_time, $1))) / 3600.0
		               ELSE 0
		           END
		       ), 0) AS booked_hours
		FROM rooms rm
		LEFT JOIN bookings b
		  ON b.room_id = rm.id
		 AND b.start_time < $2
		 AND b.end_time > $1
		%s
		GROUP BY rm.id, rm.name, rm.location, rm.capacity, rm.status
		ORDER BY booked_hours DESC, rm.name ASC
	`, roomFilter)

	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query room utilization: %w", err)
	}
	defer rows.Close()

	out := make([]model.RoomUtilizationReport, 0)
	for rows.Next() {
		var rep model.RoomUtilizationReport
		if err := rows.Scan(
			&rep.RoomID, &rep.RoomName, &rep.Location, &rep.Capacity, &rep.Status,
			&rep.TotalBookings, &rep.CheckedInCount, &rep.AutoReleasedCount, &rep.CancelledCount,
			&rep.BookedHours,
		); err != nil {
			return nil, fmt.Errorf("scan utilization row: %w", err)
		}
		rep.AvailableHours = availableHours
		if availableHours > 0 {
			pct := (rep.BookedHours / availableHours) * 100.0
			if pct > 100 {
				pct = 100
			}
			rep.UtilizationPercent = pct
		}
		out = append(out, rep)
	}
	return out, rows.Err()
}

func scanBookingBase(row pgx.Row) (model.Booking, error) {
	var b model.Booking
	err := row.Scan(
		&b.ID, &b.SeriesID, &b.UserID, &b.RoomID, &b.Title, &b.Description, &b.AttendeeCount,
		&b.StartTime, &b.EndTime, &b.Status, &b.CheckedInAt, &b.CancelledAt, &b.ReleasedAt,
		&b.CancellationReason, &b.ReminderSentAt, &b.CreatedAt, &b.UpdatedAt,
	)
	return b, err
}

func scanBookingRich(row pgx.Row) (model.Booking, error) {
	var b model.Booking
	err := row.Scan(
		&b.ID, &b.SeriesID, &b.UserID, &b.RoomID, &b.RoomName, &b.RoomLocation, &b.UserEmail, &b.UserFullName,
		&b.Title, &b.Description, &b.AttendeeCount,
		&b.StartTime, &b.EndTime, &b.Status, &b.CheckedInAt, &b.CancelledAt, &b.ReleasedAt,
		&b.CancellationReason, &b.ReminderSentAt, &b.CreatedAt, &b.UpdatedAt,
	)
	return b, err
}

func collectEvents(rows pgx.Rows) ([]model.BookingEvent, error) {
	events := make([]model.BookingEvent, 0)
	for rows.Next() {
		var ev model.BookingEvent
		var metaBytes []byte
		if err := rows.Scan(
			&ev.ID, &ev.BookingID, &ev.ActorUserID, &ev.ActorType, &ev.EventType,
			&ev.PreviousStatus, &ev.NewStatus, &metaBytes, &ev.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan booking event: %w", err)
		}
		if len(metaBytes) > 0 {
			_ = json.Unmarshal(metaBytes, &ev.Metadata)
		}
		if ev.Metadata == nil {
			ev.Metadata = map[string]any{}
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}
