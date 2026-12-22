package service

import (
	"testing"
	"time"

	"backend/internal/model"
	"github.com/google/uuid"
)

func TestGenerateRecurringSlotsDailyAndWeekly(t *testing.T) {
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	minDur := 15 * time.Minute
	maxDur := 12 * time.Hour
	occ := 4

	// Daily every 2 days for 4 occurrences.
	dailySpec, err := GenerateRecurringSlots(model.CreateRecurringBookingRequest{
		RoomID:      uuid.New(),
		Title:       "Daily Standup",
		StartTime:   time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC),
		Frequency:   model.FrequencyDaily,
		Interval:    2,
		Occurrences: &occ,
	}, now, minDur, maxDur, 180)
	if err != nil {
		t.Fatalf("daily generation failed: %v", err)
	}
	if len(dailySpec.Slots) != 4 {
		t.Fatalf("expected 4 slots, got %d", len(dailySpec.Slots))
	}
	if !dailySpec.Slots[1].StartTime.Equal(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected 2nd daily slot: %v", dailySpec.Slots[1].StartTime)
	}

	// Weekly on Monday (1) and Wednesday (3), starting Wednesday 2026-12-23 -> Wed 23, Mon 28, Wed 30, Mon Jan 4.
	weeklySpec, err := GenerateRecurringSlots(model.CreateRecurringBookingRequest{
		RoomID:      uuid.New(),
		Title:       "Mon/Wed Sync",
		StartTime:   time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC), // Wednesday
		EndTime:     time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC),
		Frequency:   model.FrequencyWeekly,
		Interval:    1,
		DaysOfWeek:  []int{3, 1, 1}, // unsorted + duplicate
		Occurrences: &occ,
	}, now, minDur, maxDur, 180)
	if err != nil {
		t.Fatalf("weekly generation failed: %v", err)
	}
	wantStarts := []time.Time{
		time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC),
		time.Date(2027, 1, 4, 14, 0, 0, 0, time.UTC),
	}
	for i, want := range wantStarts {
		if !weeklySpec.Slots[i].StartTime.Equal(want) {
			t.Fatalf("weekly slot %d: want %v, got %v", i, want, weeklySpec.Slots[i].StartTime)
		}
	}
}

func TestGenerateRecurringSlotsValidationErrors(t *testing.T) {
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	minDur := 15 * time.Minute
	maxDur := 12 * time.Hour
	occ := 2
	until := now.AddDate(0, 0, 5)

	// Both occurrences and until_date provided -> error.
	_, err := GenerateRecurringSlots(model.CreateRecurringBookingRequest{
		RoomID:      uuid.New(),
		Title:       "Invalid",
		StartTime:   now.Add(time.Hour),
		EndTime:     now.Add(2 * time.Hour),
		Frequency:   model.FrequencyDaily,
		Occurrences: &occ,
		UntilDate:   &until,
	}, now, minDur, maxDur, 180)
	if err == nil {
		t.Fatal("expected error when both occurrences and until_date set")
	}

	// Exceeding 52 occurrences via until_date -> error.
	farUntil := now.AddDate(0, 0, 100)
	_, err = GenerateRecurringSlots(model.CreateRecurringBookingRequest{
		RoomID:    uuid.New(),
		Title:     "Too Many",
		StartTime: now.Add(time.Hour),
		EndTime:   now.Add(2 * time.Hour),
		Frequency: model.FrequencyDaily,
		UntilDate: &farUntil,
	}, now, minDur, maxDur, 180)
	if err == nil {
		t.Fatal("expected error when daily until_date exceeds 52 occurrences")
	}
}
