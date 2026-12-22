package service

import (
	"errors"
	"testing"
	"time"

	"backend/internal/model"
	"github.com/google/uuid"
)

func TestCanCheckIn(t *testing.T) {
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	end := start.Add(60 * time.Minute)
	early := 15 * time.Minute
	grace := 10 * time.Minute

	baseBooking := model.Booking{
		ID:        uuid.New(),
		UserID:    uuid.New(),
		StartTime: start,
		EndTime:   end,
		Status:    model.BookingStatusConfirmed,
	}

	// Too early: 16m before start.
	if err := CanCheckIn(baseBooking, start.Add(-16*time.Minute), early, grace); err == nil {
		t.Fatal("expected CHECKIN_NOT_OPEN 16m before start")
	}

	// Exactly at early open boundary: 15m before start -> allowed.
	if err := CanCheckIn(baseBooking, start.Add(-15*time.Minute), early, grace); err != nil {
		t.Fatalf("expected check-in allowed at -15m, got %v", err)
	}

	// At 9m59s after start -> allowed.
	if err := CanCheckIn(baseBooking, start.Add(9*time.Minute+59*time.Second), early, grace); err != nil {
		t.Fatalf("expected check-in allowed within grace period, got %v", err)
	}

	// Exactly at grace deadline (+10m) -> expired.
	if err := CanCheckIn(baseBooking, start.Add(10*time.Minute), early, grace); err == nil {
		t.Fatal("expected CHECKIN_WINDOW_EXPIRED at grace boundary")
	}

	// Already checked in -> conflict.
	checkedIn := baseBooking
	checkedIn.Status = model.BookingStatusCheckedIn
	if err := CanCheckIn(checkedIn, start, early, grace); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected conflict when already checked in, got %v", err)
	}

	// Released/cancelled -> conflict.
	released := baseBooking
	released.Status = model.BookingStatusReleased
	if err := CanCheckIn(released, start, early, grace); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected conflict when released, got %v", err)
	}
}

func TestIsEligibleForAutoRelease(t *testing.T) {
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	grace := 10 * time.Minute
	nowChecked := start

	confirmed := model.Booking{StartTime: start, Status: model.BookingStatusConfirmed}
	if IsEligibleForAutoRelease(confirmed, start.Add(9*time.Minute), grace) {
		t.Fatal("should not auto-release before grace expires")
	}
	if !IsEligibleForAutoRelease(confirmed, start.Add(10*time.Minute), grace) {
		t.Fatal("should auto-release at grace boundary")
	}

	checkedIn := model.Booking{StartTime: start, Status: model.BookingStatusCheckedIn, CheckedInAt: &nowChecked}
	if IsEligibleForAutoRelease(checkedIn, start.Add(20*time.Minute), grace) {
		t.Fatal("checked-in booking must never be eligible for auto-release")
	}

	cancelled := model.Booking{StartTime: start, Status: model.BookingStatusCancelled}
	if IsEligibleForAutoRelease(cancelled, start.Add(20*time.Minute), grace) {
		t.Fatal("cancelled booking must not be eligible for auto-release")
	}
}

func TestCanCancelBookingAndAccess(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	ownerID := uuid.New()
	otherID := uuid.New()

	future := model.Booking{UserID: ownerID, Status: model.BookingStatusConfirmed, StartTime: now.Add(time.Hour), EndTime: now.Add(2 * time.Hour)}
	if err := CanCancelBooking(future, now); err != nil {
		t.Fatalf("expected cancellable future booking, got %v", err)
	}

	ended := model.Booking{UserID: ownerID, Status: model.BookingStatusConfirmed, StartTime: now.Add(-2 * time.Hour), EndTime: now.Add(-1 * time.Hour)}
	if err := CanCancelBooking(ended, now); err == nil {
		t.Fatal("expected error cancelling already ended booking")
	}

	if !CanAccessBooking(model.AuthUser{ID: ownerID, Role: model.RoleUser}, future) {
		t.Fatal("owner should have access")
	}
	if CanAccessBooking(model.AuthUser{ID: otherID, Role: model.RoleUser}, future) {
		t.Fatal("other user must not have access")
	}
	if !CanAccessBooking(model.AuthUser{ID: otherID, Role: model.RoleAdmin}, future) {
		t.Fatal("admin must have access")
	}
}
