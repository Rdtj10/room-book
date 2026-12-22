package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/internal/model"
	"backend/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type BookingServiceConfig struct {
	CheckinEarlyMinutes       int
	AutoReleaseGraceMinutes   int
	ReminderLeadMinutes       int
	MinBookingDurationMinutes int
	MaxBookingDurationMinutes int
	MaxBookingAdvanceDays     int
	BusinessDayStartHour      int
	BusinessDayEndHour        int
}

type BookingService struct {
	pool             *pgxpool.Pool
	bookings         *repository.BookingRepository
	rooms            *repository.RoomRepository
	notifications    *repository.NotificationRepository
	checkinEarly     time.Duration
	autoReleaseGrace time.Duration
	reminderLead     time.Duration
	minDuration      time.Duration
	maxDuration      time.Duration
	maxAdvanceDays   int
	dailyBizHours    float64
	nowFn            func() time.Time
}

func NewBookingService(
	pool *pgxpool.Pool,
	bookings *repository.BookingRepository,
	rooms *repository.RoomRepository,
	notifications *repository.NotificationRepository,
	cfg BookingServiceConfig,
) *BookingService {
	return &BookingService{
		pool:             pool,
		bookings:         bookings,
		rooms:            rooms,
		notifications:    notifications,
		checkinEarly:     time.Duration(cfg.CheckinEarlyMinutes) * time.Minute,
		autoReleaseGrace: time.Duration(cfg.AutoReleaseGraceMinutes) * time.Minute,
		reminderLead:     time.Duration(cfg.ReminderLeadMinutes) * time.Minute,
		minDuration:      time.Duration(cfg.MinBookingDurationMinutes) * time.Minute,
		maxDuration:      time.Duration(cfg.MaxBookingDurationMinutes) * time.Minute,
		maxAdvanceDays:   cfg.MaxBookingAdvanceDays,
		dailyBizHours:    float64(cfg.BusinessDayEndHour - cfg.BusinessDayStartHour),
		nowFn:            func() time.Time { return time.Now().UTC() },
	}
}

func (s *BookingService) CreateBooking(ctx context.Context, actor model.AuthUser, req model.CreateBookingRequest) (model.Booking, error) {
	title := strings.TrimSpace(req.Title)
	if len(title) < 2 {
		return model.Booking{}, model.NewAppError(model.ErrValidation, "INVALID_TITLE", "Booking title must be at least 2 characters")
	}
	attendees := req.AttendeeCount
	if attendees == 0 {
		attendees = 1
	}

	now := s.nowFn()
	start := req.StartTime.UTC()
	end := req.EndTime.UTC()
	if err := s.validateBookingTimes(start, end, now); err != nil {
		return model.Booking{}, err
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.Booking{}, fmt.Errorf("begin create booking tx: %w", err)
	}
	defer tx.Rollback(ctx)

	room, err := s.rooms.GetByIDForShare(ctx, tx, req.RoomID)
	if err != nil {
		return model.Booking{}, err
	}
	if err := ensureRoomBookable(room, attendees); err != nil {
		return model.Booking{}, err
	}

	var reminderSentAt *time.Time
	if !start.After(now.Add(s.reminderLead)) {
		reminderSentAt = &now
	}

	booking := model.Booking{
		ID:             uuid.New(),
		UserID:         actor.ID,
		RoomID:         req.RoomID,
		Title:          title,
		Description:    strings.TrimSpace(req.Description),
		AttendeeCount:  attendees,
		StartTime:      start,
		EndTime:        end,
		Status:         model.BookingStatusConfirmed,
		ReminderSentAt: reminderSentAt,
	}

	created, err := s.bookings.Create(ctx, tx, booking)
	if err != nil {
		if errors.Is(err, model.ErrConflict) {
			_ = tx.Rollback(ctx)
			conflicts, _ := s.bookings.FindOverlappingSlots(ctx, s.pool, req.RoomID, start, end, nil)
			return model.Booking{}, model.NewAppErrorWithDetails(
				model.ErrConflict,
				"BOOKING_CONFLICT",
				"Room is already booked for the requested time slot",
				map[string]any{"conflicting_slots": conflicts},
			)
		}
		return model.Booking{}, err
	}

	if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
		ID:          uuid.New(),
		BookingID:   created.ID,
		ActorUserID: &actor.ID,
		ActorType:   actorTypeForRole(actor.Role),
		EventType:   model.EventCreated,
		NewStatus:   model.BookingStatusConfirmed,
		Metadata:    map[string]any{"room_id": room.ID, "start_time": start, "end_time": end},
	}); err != nil {
		return model.Booking{}, err
	}

	if _, err := s.notifications.Create(ctx, tx, model.Notification{
		ID:        uuid.New(),
		UserID:    actor.ID,
		BookingID: &created.ID,
		Type:      model.NotificationBookingConfirmed,
		Title:     "Booking confirmed",
		Message:   fmt.Sprintf("Your booking %q in %s is confirmed for %s - %s UTC.", created.Title, room.Name, start.Format("2006-01-02 15:04"), end.Format("15:04")),
	}); err != nil {
		return model.Booking{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Booking{}, fmt.Errorf("commit create booking tx: %w", err)
	}

	created.RoomName = room.Name
	created.RoomLocation = room.Location
	return created, nil
}

func (s *BookingService) CreateRecurringBookings(ctx context.Context, actor model.AuthUser, req model.CreateRecurringBookingRequest) (model.RecurringBookingResponse, error) {
	title := strings.TrimSpace(req.Title)
	if len(title) < 2 {
		return model.RecurringBookingResponse{}, model.NewAppError(model.ErrValidation, "INVALID_TITLE", "Booking title must be at least 2 characters")
	}
	attendees := req.AttendeeCount
	if attendees == 0 {
		attendees = 1
	}

	now := s.nowFn()
	spec, err := GenerateRecurringSlots(req, now, s.minDuration, s.maxDuration, s.maxAdvanceDays)
	if err != nil {
		return model.RecurringBookingResponse{}, err
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.RecurringBookingResponse{}, fmt.Errorf("begin recurring booking tx: %w", err)
	}
	defer tx.Rollback(ctx)

	room, err := s.rooms.GetByIDForShare(ctx, tx, req.RoomID)
	if err != nil {
		return model.RecurringBookingResponse{}, err
	}
	if err := ensureRoomBookable(room, attendees); err != nil {
		return model.RecurringBookingResponse{}, err
	}

	series, err := s.bookings.CreateSeries(ctx, tx, model.BookingSeries{
		ID:              uuid.New(),
		UserID:          actor.ID,
		RoomID:          req.RoomID,
		Title:           title,
		Frequency:       req.Frequency,
		IntervalCount:   spec.Interval,
		DaysOfWeek:      spec.DaysOfWeek,
		Timezone:        spec.Timezone,
		StartsOn:        spec.Slots[0].StartTime,
		UntilAt:         spec.UntilAt,
		OccurrenceCount: len(spec.Slots),
	})
	if err != nil {
		return model.RecurringBookingResponse{}, err
	}

	createdBookings := make([]model.Booking, 0, len(spec.Slots))
	desc := strings.TrimSpace(req.Description)
	for _, slot := range spec.Slots {
		var reminderSentAt *time.Time
		if !slot.StartTime.After(now.Add(s.reminderLead)) {
			reminderSentAt = &now
		}

		b, err := s.bookings.Create(ctx, tx, model.Booking{
			ID:             uuid.New(),
			SeriesID:       &series.ID,
			UserID:         actor.ID,
			RoomID:         req.RoomID,
			Title:          title,
			Description:    desc,
			AttendeeCount:  attendees,
			StartTime:      slot.StartTime,
			EndTime:        slot.EndTime,
			Status:         model.BookingStatusConfirmed,
			ReminderSentAt: reminderSentAt,
		})
		if err != nil {
			if errors.Is(err, model.ErrConflict) {
				_ = tx.Rollback(ctx)
				conflicts, _ := s.bookings.FindOverlappingSlots(ctx, s.pool, req.RoomID, slot.StartTime, slot.EndTime, nil)
				return model.RecurringBookingResponse{}, model.NewAppErrorWithDetails(
					model.ErrConflict,
					"RECURRING_BOOKING_CONFLICT",
					"Recurring series conflicts with an existing booking; no occurrences were created",
					map[string]any{
						"conflicting_occurrence": slot,
						"existing_conflicts":     conflicts,
					},
				)
			}
			return model.RecurringBookingResponse{}, err
		}

		if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
			ID:          uuid.New(),
			BookingID:   b.ID,
			ActorUserID: &actor.ID,
			ActorType:   actorTypeForRole(actor.Role),
			EventType:   model.EventCreated,
			NewStatus:   model.BookingStatusConfirmed,
			Metadata:    map[string]any{"series_id": series.ID},
		}); err != nil {
			return model.RecurringBookingResponse{}, err
		}

		b.RoomName = room.Name
		b.RoomLocation = room.Location
		createdBookings = append(createdBookings, b)
	}

	firstID := createdBookings[0].ID
	if _, err := s.notifications.Create(ctx, tx, model.Notification{
		ID:        uuid.New(),
		UserID:    actor.ID,
		BookingID: &firstID,
		Type:      model.NotificationBookingConfirmed,
		Title:     "Recurring booking series confirmed",
		Message:   fmt.Sprintf("Confirmed %d occurrences of %q in %s starting %s UTC.", len(createdBookings), title, room.Name, spec.Slots[0].StartTime.Format("2006-01-02 15:04")),
	}); err != nil {
		return model.RecurringBookingResponse{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.RecurringBookingResponse{}, fmt.Errorf("commit recurring booking tx: %w", err)
	}

	return model.RecurringBookingResponse{
		Series:   series,
		Bookings: createdBookings,
	}, nil
}

func (s *BookingService) GetBooking(ctx context.Context, actor model.AuthUser, bookingID uuid.UUID) (model.Booking, error) {
	b, err := s.bookings.GetByID(ctx, s.pool, bookingID)
	if err != nil {
		return model.Booking{}, err
	}
	if !CanAccessBooking(actor, b) {
		return model.Booking{}, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have access to this booking")
	}
	return b, nil
}

func (s *BookingService) ListBookings(ctx context.Context, filter model.BookingFilter) ([]model.Booking, int64, error) {
	filter.Now = s.nowFn()
	filter.Pagination = model.NormalizePagination(filter.Pagination.Page, filter.Pagination.Limit)
	return s.bookings.List(ctx, s.pool, filter)
}

func (s *BookingService) GetBookingEvents(ctx context.Context, actor model.AuthUser, bookingID uuid.UUID) ([]model.BookingEvent, error) {
	b, err := s.bookings.GetByID(ctx, s.pool, bookingID)
	if err != nil {
		return nil, err
	}
	if !CanAccessBooking(actor, b) {
		return nil, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have access to this booking's events")
	}
	return s.bookings.ListEventsByBooking(ctx, s.pool, bookingID)
}

func (s *BookingService) UpdateBooking(ctx context.Context, actor model.AuthUser, bookingID uuid.UUID, req model.UpdateBookingRequest) (model.Booking, error) {
	// Read non-locking first to determine the target room ID and enforce strict rooms -> bookings lock ordering.
	snapshot, err := s.bookings.GetByID(ctx, s.pool, bookingID)
	if err != nil {
		return model.Booking{}, err
	}
	if !CanAccessBooking(actor, snapshot) {
		return model.Booking{}, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have permission to update this booking")
	}

	targetRoomID := snapshot.RoomID
	if req.RoomID != nil {
		targetRoomID = *req.RoomID
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.Booking{}, fmt.Errorf("begin update booking tx: %w", err)
	}
	defer tx.Rollback(ctx)

	room, err := s.rooms.GetByIDForShare(ctx, tx, targetRoomID)
	if err != nil {
		return model.Booking{}, err
	}

	existing, err := s.bookings.GetByIDForUpdate(ctx, tx, bookingID)
	if err != nil {
		return model.Booking{}, err
	}
	if req.RoomID == nil && existing.RoomID != targetRoomID {
		return model.Booking{}, model.NewAppError(model.ErrConflict, "CONCURRENT_MODIFICATION", "Booking room was modified concurrently; please retry")
	}
	if !CanAccessBooking(actor, existing) {
		return model.Booking{}, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have permission to update this booking")
	}

	now := s.nowFn()
	newRoomID := existing.RoomID
	if req.RoomID != nil {
		newRoomID = *req.RoomID
	}
	newStart := existing.StartTime
	if req.StartTime != nil {
		newStart = req.StartTime.UTC()
	}
	newEnd := existing.EndTime
	if req.EndTime != nil {
		newEnd = req.EndTime.UTC()
	}

	rescheduled := newRoomID != existing.RoomID || !newStart.Equal(existing.StartTime) || !newEnd.Equal(existing.EndTime)
	if rescheduled {
		if existing.Status != model.BookingStatusConfirmed {
			return model.Booking{}, model.NewAppError(model.ErrConflict, "INVALID_BOOKING_STATE", fmt.Sprintf("Cannot reschedule a booking with status %s", existing.Status))
		}
		if !existing.StartTime.After(now) {
			return model.Booking{}, model.NewAppError(model.ErrConflict, "BOOKING_ALREADY_STARTED", "Cannot reschedule a booking that has already started")
		}
		if err := s.validateBookingTimes(newStart, newEnd, now); err != nil {
			return model.Booking{}, err
		}
		if room.Status != model.RoomStatusActive {
			return model.Booking{}, model.NewAppError(model.ErrRoomUnavailable, "ROOM_UNAVAILABLE", "Target room is not available for booking")
		}
		if newStart.After(now.Add(s.reminderLead)) {
			existing.ReminderSentAt = nil
		} else {
			existing.ReminderSentAt = &now
		}
	} else {
		if (existing.Status != model.BookingStatusConfirmed && existing.Status != model.BookingStatusCheckedIn) || !existing.EndTime.After(now) {
			return model.Booking{}, model.NewAppError(model.ErrConflict, "INVALID_BOOKING_STATE", "Cannot update a completed, cancelled, or released booking")
		}
	}

	if req.Title != nil {
		trimmed := strings.TrimSpace(*req.Title)
		if len(trimmed) < 2 {
			return model.Booking{}, model.NewAppError(model.ErrValidation, "INVALID_TITLE", "Booking title must be at least 2 characters")
		}
		existing.Title = trimmed
	}
	if req.Description != nil {
		existing.Description = strings.TrimSpace(*req.Description)
	}
	if req.AttendeeCount != nil {
		if *req.AttendeeCount <= 0 {
			return model.Booking{}, model.NewAppError(model.ErrValidation, "INVALID_ATTENDEE_COUNT", "attendee_count must be positive")
		}
		existing.AttendeeCount = *req.AttendeeCount
	}
	if existing.AttendeeCount > room.Capacity {
		return model.Booking{}, model.NewAppError(model.ErrValidation, "CAPACITY_EXCEEDED", fmt.Sprintf("Room capacity (%d) is smaller than attendee_count (%d)", room.Capacity, existing.AttendeeCount))
	}

	prevRoomID := existing.RoomID
	prevStart := existing.StartTime
	prevEnd := existing.EndTime

	existing.RoomID = newRoomID
	existing.StartTime = newStart
	existing.EndTime = newEnd

	updated, err := s.bookings.Update(ctx, tx, existing)
	if err != nil {
		if errors.Is(err, model.ErrConflict) {
			_ = tx.Rollback(ctx)
			conflicts, _ := s.bookings.FindOverlappingSlots(ctx, s.pool, newRoomID, newStart, newEnd, &bookingID)
			return model.Booking{}, model.NewAppErrorWithDetails(
				model.ErrConflict,
				"BOOKING_CONFLICT",
				"Room is already booked for the requested time slot",
				map[string]any{"conflicting_slots": conflicts},
			)
		}
		return model.Booking{}, err
	}

	prevStatus := existing.Status
	if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
		ID:             uuid.New(),
		BookingID:      updated.ID,
		ActorUserID:    &actor.ID,
		ActorType:      actorTypeForRole(actor.Role),
		EventType:      model.EventUpdated,
		PreviousStatus: &prevStatus,
		NewStatus:      updated.Status,
		Metadata: map[string]any{
			"rescheduled":    rescheduled,
			"previous_room":  prevRoomID,
			"previous_start": prevStart,
			"previous_end":   prevEnd,
			"new_room":       updated.RoomID,
			"new_start":      updated.StartTime,
			"new_end":        updated.EndTime,
		},
	}); err != nil {
		return model.Booking{}, err
	}

	if _, err := s.notifications.Create(ctx, tx, model.Notification{
		ID:        uuid.New(),
		UserID:    updated.UserID,
		BookingID: &updated.ID,
		Type:      model.NotificationBookingUpdated,
		Title:     "Booking updated",
		Message:   fmt.Sprintf("Booking %q in %s was updated (%s - %s UTC).", updated.Title, room.Name, updated.StartTime.Format("2006-01-02 15:04"), updated.EndTime.Format("15:04")),
	}); err != nil {
		return model.Booking{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Booking{}, fmt.Errorf("commit update booking tx: %w", err)
	}

	updated.RoomName = room.Name
	updated.RoomLocation = room.Location
	return updated, nil
}

func (s *BookingService) CancelBooking(ctx context.Context, actor model.AuthUser, bookingID uuid.UUID, reason string) (model.Booking, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.Booking{}, fmt.Errorf("begin cancel booking tx: %w", err)
	}
	defer tx.Rollback(ctx)

	existing, err := s.bookings.GetByIDForUpdate(ctx, tx, bookingID)
	if err != nil {
		return model.Booking{}, err
	}
	if !CanAccessBooking(actor, existing) {
		return model.Booking{}, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have permission to cancel this booking")
	}

	now := s.nowFn()
	if err := CanCancelBooking(existing, now); err != nil {
		return model.Booking{}, err
	}

	prevStatus := existing.Status
	existing.Status = model.BookingStatusCancelled
	existing.CancelledAt = &now
	existing.CancellationReason = strings.TrimSpace(reason)

	updated, err := s.bookings.Update(ctx, tx, existing)
	if err != nil {
		return model.Booking{}, err
	}

	evType := model.EventCancelled
	if actor.Role == model.RoleAdmin && actor.ID != existing.UserID {
		evType = model.EventAdminCancelled
	}
	if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
		ID:             uuid.New(),
		BookingID:      updated.ID,
		ActorUserID:    &actor.ID,
		ActorType:      actorTypeForRole(actor.Role),
		EventType:      evType,
		PreviousStatus: &prevStatus,
		NewStatus:      model.BookingStatusCancelled,
		Metadata:       map[string]any{"reason": updated.CancellationReason},
	}); err != nil {
		return model.Booking{}, err
	}

	if _, err := s.notifications.Create(ctx, tx, model.Notification{
		ID:        uuid.New(),
		UserID:    updated.UserID,
		BookingID: &updated.ID,
		Type:      model.NotificationBookingCancelled,
		Title:     "Booking cancelled",
		Message:   fmt.Sprintf("Your booking %q scheduled for %s - %s UTC has been cancelled.", updated.Title, updated.StartTime.Format("2006-01-02 15:04"), updated.EndTime.Format("15:04")),
	}); err != nil {
		return model.Booking{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Booking{}, fmt.Errorf("commit cancel booking tx: %w", err)
	}
	return updated, nil
}

func (s *BookingService) CancelSeriesFuture(ctx context.Context, actor model.AuthUser, seriesID uuid.UUID, reason string) (int64, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin cancel series tx: %w", err)
	}
	defer tx.Rollback(ctx)

	series, err := s.bookings.GetSeriesByID(ctx, tx, seriesID)
	if err != nil {
		return 0, err
	}
	if actor.Role != model.RoleAdmin && series.UserID != actor.ID {
		return 0, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have permission to cancel this booking series")
	}

	now := s.nowFn()
	cleanReason := strings.TrimSpace(reason)
	cancelled, err := s.bookings.CancelFutureSeriesOccurrences(ctx, tx, seriesID, now, cleanReason)
	if err != nil {
		return 0, err
	}

	evType := model.EventCancelled
	if actor.Role == model.RoleAdmin && actor.ID != series.UserID {
		evType = model.EventAdminCancelled
	}
	prev := model.BookingStatusConfirmed
	for _, b := range cancelled {
		if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
			ID:             uuid.New(),
			BookingID:      b.ID,
			ActorUserID:    &actor.ID,
			ActorType:      actorTypeForRole(actor.Role),
			EventType:      evType,
			PreviousStatus: &prev,
			NewStatus:      model.BookingStatusCancelled,
			Metadata:       map[string]any{"series_id": seriesID, "reason": cleanReason},
		}); err != nil {
			return 0, err
		}
	}

	if len(cancelled) > 0 {
		firstID := cancelled[0].ID
		if _, err := s.notifications.Create(ctx, tx, model.Notification{
			ID:        uuid.New(),
			UserID:    series.UserID,
			BookingID: &firstID,
			Type:      model.NotificationBookingCancelled,
			Title:     "Recurring bookings cancelled",
			Message:   fmt.Sprintf("Cancelled %d upcoming occurrences of %q.", len(cancelled), series.Title),
		}); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit cancel series tx: %w", err)
	}
	return int64(len(cancelled)), nil
}

func (s *BookingService) CheckIn(ctx context.Context, actor model.AuthUser, bookingID uuid.UUID) (model.Booking, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.Booking{}, fmt.Errorf("begin check-in tx: %w", err)
	}
	defer tx.Rollback(ctx)

	existing, err := s.bookings.GetByIDForUpdate(ctx, tx, bookingID)
	if err != nil {
		return model.Booking{}, err
	}
	if !CanAccessBooking(actor, existing) {
		return model.Booking{}, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "You do not have permission to check in to this booking")
	}

	now := s.nowFn()
	if err := CanCheckIn(existing, now, s.checkinEarly, s.autoReleaseGrace); err != nil {
		return model.Booking{}, err
	}

	prevStatus := existing.Status
	existing.Status = model.BookingStatusCheckedIn
	existing.CheckedInAt = &now

	updated, err := s.bookings.Update(ctx, tx, existing)
	if err != nil {
		return model.Booking{}, err
	}

	if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
		ID:             uuid.New(),
		BookingID:      updated.ID,
		ActorUserID:    &actor.ID,
		ActorType:      actorTypeForRole(actor.Role),
		EventType:      model.EventCheckedIn,
		PreviousStatus: &prevStatus,
		NewStatus:      model.BookingStatusCheckedIn,
		Metadata:       map[string]any{"checked_in_at": now},
	}); err != nil {
		return model.Booking{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Booking{}, fmt.Errorf("commit check-in tx: %w", err)
	}
	return updated, nil
}

// ProcessAutoReleases releases confirmed bookings whose check-in grace period expired.
// Safe across concurrent workers via FOR UPDATE SKIP LOCKED.
func (s *BookingService) ProcessAutoReleases(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 100
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin auto-release tx: %w", err)
	}
	defer tx.Rollback(ctx)

	now := s.nowFn()
	deadline := now.Add(-s.autoReleaseGrace)
	claimed, err := s.bookings.ClaimExpiredUncheckedBookings(ctx, tx, deadline, batchSize)
	if err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}

	releasedCount := 0
	for _, b := range claimed {
		if !IsEligibleForAutoRelease(b, now, s.autoReleaseGrace) {
			continue
		}
		prevStatus := b.Status
		b.Status = model.BookingStatusReleased
		b.ReleasedAt = &now

		if _, err := s.bookings.Update(ctx, tx, b); err != nil {
			return 0, err
		}

		if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
			ID:             uuid.New(),
			BookingID:      b.ID,
			ActorType:      model.ActorSystem,
			EventType:      model.EventAutoReleased,
			PreviousStatus: &prevStatus,
			NewStatus:      model.BookingStatusReleased,
			Metadata:       map[string]any{"released_at": now, "grace_minutes": int(s.autoReleaseGrace.Minutes())},
		}); err != nil {
			return 0, err
		}

		if _, err := s.notifications.Create(ctx, tx, model.Notification{
			ID:        uuid.New(),
			UserID:    b.UserID,
			BookingID: &b.ID,
			Type:      model.NotificationBookingReleased,
			Title:     "Booking automatically released",
			Message:   fmt.Sprintf("Your booking %q (%s - %s UTC) was released because check-in was not completed within %d minutes of start time.", b.Title, b.StartTime.Format("2006-01-02 15:04"), b.EndTime.Format("15:04"), int(s.autoReleaseGrace.Minutes())),
		}); err != nil {
			return 0, err
		}
		releasedCount++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit auto-release tx: %w", err)
	}
	return releasedCount, nil
}

// ProcessReminders sends one pre-meeting reminder per confirmed booking entering the lead window.
func (s *BookingService) ProcessReminders(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 100
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin reminder tx: %w", err)
	}
	defer tx.Rollback(ctx)

	now := s.nowFn()
	windowEnd := now.Add(s.reminderLead)
	claimed, err := s.bookings.ClaimBookingsDueForReminder(ctx, tx, now, windowEnd, batchSize)
	if err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}

	sentCount := 0
	for _, b := range claimed {
		b.ReminderSentAt = &now
		if _, err := s.bookings.Update(ctx, tx, b); err != nil {
			return 0, err
		}

		inserted, err := s.notifications.CreateReminderIdempotent(ctx, tx, model.Notification{
			ID:        uuid.New(),
			UserID:    b.UserID,
			BookingID: &b.ID,
			Type:      model.NotificationBookingReminder,
			Title:     "Upcoming meeting reminder",
			Message:   fmt.Sprintf("Reminder: %q starts at %s UTC. Check in up to %d minutes before start to keep your room.", b.Title, b.StartTime.Format("2006-01-02 15:04"), int(s.checkinEarly.Minutes())),
		})
		if err != nil {
			return 0, err
		}
		if inserted {
			sentCount++
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit reminder tx: %w", err)
	}
	return sentCount, nil
}

// ProcessCompletedBookings marks ended checked-in bookings as completed.
func (s *BookingService) ProcessCompletedBookings(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 100
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin completed tx: %w", err)
	}
	defer tx.Rollback(ctx)

	now := s.nowFn()
	claimed, err := s.bookings.ClaimEndedCheckedInBookings(ctx, tx, now, batchSize)
	if err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}

	for _, b := range claimed {
		prevStatus := b.Status
		b.Status = model.BookingStatusCompleted
		if _, err := s.bookings.Update(ctx, tx, b); err != nil {
			return 0, err
		}
		if err := s.bookings.InsertEvent(ctx, tx, model.BookingEvent{
			ID:             uuid.New(),
			BookingID:      b.ID,
			ActorType:      model.ActorSystem,
			EventType:      model.EventCompleted,
			PreviousStatus: &prevStatus,
			NewStatus:      model.BookingStatusCompleted,
			Metadata:       map[string]any{"completed_at": now},
		}); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit completed tx: %w", err)
	}
	return len(claimed), nil
}

func (s *BookingService) ListActivity(ctx context.Context, filter model.ActivityFilter) ([]model.BookingEvent, int64, error) {
	filter.Pagination = model.NormalizePagination(filter.Pagination.Page, filter.Pagination.Limit)
	return s.bookings.ListActivity(ctx, s.pool, filter)
}

func (s *BookingService) GetRoomUtilization(ctx context.Context, from, to time.Time, roomID *uuid.UUID) ([]model.RoomUtilizationReport, error) {
	if !to.After(from) {
		return nil, model.NewAppError(model.ErrValidation, "INVALID_TIME_RANGE", "to must be after from")
	}
	return s.bookings.GetRoomUtilization(ctx, s.pool, from, to, roomID, s.dailyBizHours)
}

func (s *BookingService) validateBookingTimes(start, end, now time.Time) error {
	if err := ValidateTimeRange(start, end, s.minDuration, s.maxDuration); err != nil {
		return err
	}
	if start.Before(now.Add(-1 * time.Minute)) {
		return model.NewAppError(model.ErrValidation, "BOOKING_IN_PAST", "Booking start_time cannot be in the past")
	}
	maxHorizon := now.AddDate(0, 0, s.maxAdvanceDays)
	if start.After(maxHorizon) {
		return model.NewAppError(model.ErrValidation, "BOOKING_HORIZON_EXCEEDED", fmt.Sprintf("Bookings cannot be made more than %d days in advance", s.maxAdvanceDays))
	}
	return nil
}

func ensureRoomBookable(room model.Room, attendees int) error {
	if room.Status != model.RoomStatusActive {
		return model.NewAppError(model.ErrRoomUnavailable, "ROOM_UNAVAILABLE", fmt.Sprintf("Room %q is currently %s and cannot be booked", room.Name, room.Status))
	}
	if attendees > room.Capacity {
		return model.NewAppError(model.ErrValidation, "CAPACITY_EXCEEDED", fmt.Sprintf("Room capacity (%d) is smaller than attendee_count (%d)", room.Capacity, attendees))
	}
	return nil
}

func actorTypeForRole(role model.Role) model.ActorType {
	if role == model.RoleAdmin {
		return model.ActorAdmin
	}
	return model.ActorUser
}
