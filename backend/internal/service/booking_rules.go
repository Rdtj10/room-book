package service

import (
	"fmt"
	"time"

	"backend/internal/model"
)

// CanCheckIn evaluates whether a booking can currently be checked into.
func CanCheckIn(booking model.Booking, now time.Time, earlyWindow, gracePeriod time.Duration) error {
	switch booking.Status {
	case model.BookingStatusCheckedIn:
		return model.NewAppError(model.ErrConflict, "ALREADY_CHECKED_IN", "Booking is already checked in")
	case model.BookingStatusConfirmed:
	default:
		return model.NewAppError(model.ErrConflict, "INVALID_BOOKING_STATE", fmt.Sprintf("Cannot check in to a booking with status %s", booking.Status))
	}

	windowOpen := booking.StartTime.Add(-earlyWindow)
	windowClose := booking.StartTime.Add(gracePeriod)
	if booking.EndTime.Before(windowClose) {
		windowClose = booking.EndTime
	}

	if now.Before(windowOpen) {
		return model.NewAppErrorWithDetails(
			model.ErrConflict,
			"CHECKIN_NOT_OPEN",
			"Check-in window is not open yet",
			map[string]any{"opens_at": windowOpen.UTC()},
		)
	}
	if !now.Before(windowClose) {
		return model.NewAppErrorWithDetails(
			model.ErrConflict,
			"CHECKIN_WINDOW_EXPIRED",
			"Check-in grace period has expired",
			map[string]any{"closed_at": windowClose.UTC()},
		)
	}

	return nil
}

// IsEligibleForAutoRelease reports whether a booking has missed its check-in grace period.
func IsEligibleForAutoRelease(booking model.Booking, now time.Time, gracePeriod time.Duration) bool {
	if booking.Status != model.BookingStatusConfirmed || booking.CheckedInAt != nil {
		return false
	}
	releaseAt := booking.StartTime.Add(gracePeriod)
	return !now.Before(releaseAt)
}

// CanCancelBooking verifies whether a booking can transition to cancelled.
func CanCancelBooking(booking model.Booking, now time.Time) error {
	if booking.Status != model.BookingStatusConfirmed {
		return model.NewAppError(model.ErrConflict, "INVALID_BOOKING_STATE", fmt.Sprintf("Cannot cancel a booking with status %s", booking.Status))
	}
	if !booking.EndTime.After(now) {
		return model.NewAppError(model.ErrConflict, "BOOKING_ALREADY_ENDED", "Cannot cancel a booking that has already ended")
	}
	return nil
}

// CanAccessBooking enforces ownership or admin privilege.
func CanAccessBooking(actor model.AuthUser, booking model.Booking) bool {
	return actor.Role == model.RoleAdmin || booking.UserID == actor.ID
}
