package database

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

// Seed populates deterministic development users, rooms, and a sample historical booking.
// It is idempotent and safe to run across multiple startups.
func Seed(ctx context.Context, pool *pgxpool.Pool) error {
	adminPass, err := bcrypt.GenerateFromPassword([]byte("AdminPass123!"), 12)
	if err != nil {
		return fmt.Errorf("hash admin seed password: %w", err)
	}
	userPass, err := bcrypt.GenerateFromPassword([]byte("UserPass123!"), 12)
	if err != nil {
		return fmt.Errorf("hash user seed password: %w", err)
	}

	adminID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	aliceID := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	bobID := uuid.MustParse("33333333-3333-4333-8333-333333333333")

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed tx: %w", err)
	}
	defer tx.Rollback(ctx)

	seedUsers := []struct {
		id       uuid.UUID
		email    string
		fullName string
		hash     string
		role     string
	}{
		{adminID, "admin@roombook.local", "System Admin", string(adminPass), "admin"},
		{aliceID, "alice@roombook.local", "Alice Chen", string(userPass), "user"},
		{bobID, "bob@roombook.local", "Bob Martinez", string(userPass), "user"},
	}

	for _, u := range seedUsers {
		_, err := tx.Exec(ctx, `
			INSERT INTO users (id, email, full_name, password_hash, role, is_active)
			VALUES ($1, $2, $3, $4, $5, TRUE)
			ON CONFLICT (id) DO NOTHING
		`, u.id, u.email, u.fullName, u.hash, u.role)
		if err != nil {
			return fmt.Errorf("seed user %s: %w", u.email, err)
		}
	}

	focusPodID := uuid.MustParse("aaaa1111-1111-4111-8111-111111111111")
	collabStudioID := uuid.MustParse("bbbb2222-2222-4222-8222-222222222222")
	boardroomID := uuid.MustParse("cccc3333-3333-4333-8333-333333333333")
	huddleID := uuid.MustParse("dddd4444-4444-4444-8444-444444444444")
	labID := uuid.MustParse("eeee5555-5555-4555-8555-555555555555")

	seedRooms := []struct {
		id        uuid.UUID
		name      string
		location  string
		floor     int
		capacity  int
		amenities []string
		status    string
	}{
		{focusPodID, "Focus Pod A", "Building 1", 2, 4, []string{"whiteboard", "monitor"}, "active"},
		{collabStudioID, "Collab Studio B", "Building 1", 2, 8, []string{"projector", "whiteboard", "video_conference"}, "active"},
		{boardroomID, "Executive Boardroom", "Building 1", 5, 16, []string{"projector", "video_conference", "telepresence", "whiteboard"}, "active"},
		{huddleID, "Huddle Room C", "Building 2", 1, 6, []string{"tv_screen", "whiteboard"}, "active"},
		{labID, "Innovation Lab", "Building 2", 3, 12, []string{"projector", "whiteboard", "standing_desks"}, "maintenance"},
	}

	for _, r := range seedRooms {
		_, err := tx.Exec(ctx, `
			INSERT INTO rooms (id, name, location, floor, capacity, amenities, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO NOTHING
		`, r.id, r.name, r.location, r.floor, r.capacity, r.amenities, r.status)
		if err != nil {
			return fmt.Errorf("seed room %s: %w", r.name, err)
		}
	}

	// Seed one past completed booking for utilization analytics demonstration without blocking future slots.
	sampleBookingID := uuid.MustParse("99991111-1111-4111-8111-111111111111")
	nowUTC := time.Now().UTC()
	yesterday := nowUTC.AddDate(0, 0, -1)
	sampleStart := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 10, 0, 0, 0, time.UTC)
	sampleEnd := sampleStart.Add(1 * time.Hour)

	tag, err := tx.Exec(ctx, `
		INSERT INTO bookings (id, user_id, room_id, title, description, attendee_count, start_time, end_time, status, checked_in_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'completed', $9)
		ON CONFLICT (id) DO NOTHING
	`, sampleBookingID, aliceID, collabStudioID, "Architecture Sync", "Seeded historical booking", 4, sampleStart, sampleEnd, sampleStart)
	if err != nil {
		return fmt.Errorf("seed sample booking: %w", err)
	}
	if tag.RowsAffected() > 0 {
		eventID := uuid.MustParse("99992222-2222-4222-8222-222222222222")
		_, err := tx.Exec(ctx, `
			INSERT INTO booking_events (id, booking_id, actor_user_id, actor_type, event_type, previous_status, new_status, metadata)
			VALUES ($1, $2, $3, 'user', 'created', NULL, 'confirmed', '{"seeded": true}'::jsonb)
			ON CONFLICT (id) DO NOTHING
		`, eventID, sampleBookingID, aliceID)
		if err != nil {
			return fmt.Errorf("seed sample booking event: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed tx: %w", err)
	}
	return nil
}
