package service

import (
	"testing"
	"time"

	"backend/internal/model"
)

func TestNormalizeAmenities(t *testing.T) {
	got := model.NormalizeAmenities([]string{" Projector ", "whiteboard", "PROJECTOR", "", "  ", "video_conference"})
	want := []string{"projector", "whiteboard", "video_conference"}

	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: expected %q, got %q", i, want[i], got[i])
		}
	}
}

func TestValidateTimeRange(t *testing.T) {
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	minDur := 15 * time.Minute
	maxDur := 12 * time.Hour

	if err := ValidateTimeRange(base, base.Add(30*time.Minute), minDur, maxDur); err != nil {
		t.Fatalf("expected valid 30m range, got %v", err)
	}
	if err := ValidateTimeRange(base, base.Add(15*time.Minute), minDur, maxDur); err != nil {
		t.Fatalf("expected valid 15m boundary range, got %v", err)
	}
	if err := ValidateTimeRange(base, base, minDur, maxDur); err == nil {
		t.Fatal("expected error for zero duration")
	}
	if err := ValidateTimeRange(base, base.Add(-5*time.Minute), minDur, maxDur); err == nil {
		t.Fatal("expected error for end before start")
	}
	if err := ValidateTimeRange(base, base.Add(10*time.Minute), minDur, maxDur); err == nil {
		t.Fatal("expected error for duration shorter than 15m")
	}
	if err := ValidateTimeRange(base, base.Add(13*time.Hour), minDur, maxDur); err == nil {
		t.Fatal("expected error for duration exceeding 12h")
	}
}
