package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backend/internal/database"
	"backend/internal/handler"
	"backend/internal/model"
	"backend/internal/repository"
	"backend/internal/routes"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testEnv struct {
	pool       *pgxpool.Pool
	router     *gin.Engine
	bookingSvc *service.BookingService
	roomSvc    *service.RoomService
}

func setupIntegration(t *testing.T) *testEnv {
	t.Helper()

	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = os.Getenv("DATABASE_URL")
	}
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL or DATABASE_URL not set; skipping PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := database.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	_, err = pool.Exec(ctx, `TRUNCATE notifications, booking_events, bookings, booking_series, rooms, users CASCADE`)
	if err != nil {
		t.Fatalf("truncate tables: %v", err)
	}

	if err := database.Seed(ctx, pool); err != nil {
		t.Fatalf("seed db: %v", err)
	}
	// Run seed a second time to verify idempotency.
	if err := database.Seed(ctx, pool); err != nil {
		t.Fatalf("re-seed db: %v", err)
	}

	gin.SetMode(gin.TestMode)
	userRepo := repository.NewUserRepository()
	roomRepo := repository.NewRoomRepository()
	bookingRepo := repository.NewBookingRepository()
	notificationRepo := repository.NewNotificationRepository()

	authSvc := service.NewAuthService(pool, userRepo, "integration-test-jwt-secret-at-least-32-chars", time.Hour)
	roomSvc := service.NewRoomService(pool, roomRepo, bookingRepo, 15, 720)
	bookingSvc := service.NewBookingService(pool, bookingRepo, roomRepo, notificationRepo, service.BookingServiceConfig{
		CheckinEarlyMinutes:       15,
		AutoReleaseGraceMinutes:   10,
		ReminderLeadMinutes:       30,
		MinBookingDurationMinutes: 15,
		MaxBookingDurationMinutes: 720,
		MaxBookingAdvanceDays:     180,
		BusinessDayStartHour:      8,
		BusinessDayEndHour:        18,
	})
	notificationSvc := service.NewNotificationService(pool, notificationRepo)

	router := gin.New()
	routes.Register(router, authSvc, []string{"http://localhost:3000"}, routes.Handlers{
		Health:       handler.NewHealthHandler(pool),
		Auth:         handler.NewAuthHandler(authSvc),
		Room:         handler.NewRoomHandler(roomSvc),
		Booking:      handler.NewBookingHandler(bookingSvc),
		Notification: handler.NewNotificationHandler(notificationSvc),
		Admin:        handler.NewAdminHandler(bookingSvc),
	})

	return &testEnv{
		pool:       pool,
		router:     router,
		bookingSvc: bookingSvc,
		roomSvc:    roomSvc,
	}
}

func doJSON(t *testing.T, router *gin.Engine, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func loginSeedUser(t *testing.T, router *gin.Engine, email, password string) (string, uuid.UUID) {
	t.Helper()
	rec := doJSON(t, router, http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"email":    email,
		"password": password,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s failed (%d): %s", email, rec.Code, rec.Body.String())
	}
	var resp struct {
		Data model.AuthResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	return resp.Data.AccessToken, resp.Data.User.ID
}

func firstActiveRoomID(t *testing.T, router *gin.Engine, token string) uuid.UUID {
	t.Helper()
	rec := doJSON(t, router, http.MethodGet, "/api/v1/rooms", token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list rooms failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data []model.Room `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode rooms: %v", err)
	}
	if len(resp.Data) == 0 {
		t.Fatal("expected seeded active rooms")
	}
	return resp.Data[0].ID
}

func TestEndToEndBookingSecurityAndAvailability(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, _ := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	bobToken, _ := loginSeedUser(t, env.router, "bob@roombook.local", "UserPass123!")
	adminToken, _ := loginSeedUser(t, env.router, "admin@roombook.local", "AdminPass123!")

	// Registration must ignore any supplied role and never grant admin.
	regRec := doJSON(t, env.router, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email":     "charlie@roombook.local",
		"full_name": "Charlie User",
		"password":  "Password123!",
		"role":      "admin",
	})
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register failed (%d): %s", regRec.Code, regRec.Body.String())
	}
	var regResp struct {
		Data model.AuthResponse `json:"data"`
	}
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	if regResp.Data.User.Role != model.RoleUser {
		t.Fatalf("expected user role on self-register, got %s", regResp.Data.User.Role)
	}

	// Non-admin cannot access admin endpoints.
	if rec := doJSON(t, env.router, http.MethodGet, "/api/v1/admin/bookings", aliceToken, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d", rec.Code)
	}

	roomID := firstActiveRoomID(t, env.router, aliceToken)
	start := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Minute)
	end := start.Add(1 * time.Hour)

	// Alice creates booking.
	createRec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", aliceToken, map[string]any{
		"room_id":        roomID,
		"title":          "Design Review",
		"attendee_count": 2,
		"start_time":     start,
		"end_time":       end,
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create booking failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var createdResp struct {
		Data model.Booking `json:"data"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &createdResp)
	bookingID := createdResp.Data.ID

	// Bob cannot view, update, or cancel Alice's booking.
	if rec := doJSON(t, env.router, http.MethodGet, "/api/v1/bookings/"+bookingID.String(), bobToken, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Bob reads Alice's booking, got %d", rec.Code)
	}
	if rec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/"+bookingID.String()+"/cancel", bobToken, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Bob cancels Alice's booking, got %d", rec.Code)
	}

	// Back-to-back adjacent booking by Bob [end, end+1h) must succeed.
	adjRec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", bobToken, map[string]any{
		"room_id":        roomID,
		"title":          "Adjacent Sync",
		"attendee_count": 2,
		"start_time":     end,
		"end_time":       end.Add(1 * time.Hour),
	})
	if adjRec.Code != http.StatusCreated {
		t.Fatalf("expected adjacent booking to succeed, got %d: %s", adjRec.Code, adjRec.Body.String())
	}

	// Available room search excludes booked room during [start, end), and orders free rooms by best-fit capacity.
	availPath := "/api/v1/rooms/available?start_time=" + start.Format(time.RFC3339) + "&end_time=" + end.Format(time.RFC3339) + "&min_capacity=4"
	availRec := doJSON(t, env.router, http.MethodGet, availPath, bobToken, nil)
	if availRec.Code != http.StatusOK {
		t.Fatalf("search available failed (%d): %s", availRec.Code, availRec.Body.String())
	}
	var availResp struct {
		Data []model.Room `json:"data"`
	}
	_ = json.Unmarshal(availRec.Body.Bytes(), &availResp)
	for _, rm := range availResp.Data {
		if rm.ID == roomID {
			t.Fatalf("booked room %s should not appear in available search", roomID)
		}
		if rm.Capacity < 4 || rm.Status != model.RoomStatusActive {
			t.Fatalf("unexpected room in available search: %+v", rm)
		}
	}
	for i := 1; i < len(availResp.Data); i++ {
		if availResp.Data[i].Capacity < availResp.Data[i-1].Capacity {
			t.Fatalf("expected ascending best-fit capacity ordering, got %d before %d", availResp.Data[i-1].Capacity, availResp.Data[i].Capacity)
		}
	}

	// Room status change to maintenance without cancel_existing returns 409; with cancel_existing=true cancels & notifies.
	maintRec := doJSON(t, env.router, http.MethodPatch, "/api/v1/admin/rooms/"+roomID.String(), adminToken, map[string]any{
		"status": "maintenance",
	})
	if maintRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when setting room to maintenance with future bookings, got %d: %s", maintRec.Code, maintRec.Body.String())
	}

	maintForceRec := doJSON(t, env.router, http.MethodPatch, "/api/v1/admin/rooms/"+roomID.String()+"?cancel_existing=true", adminToken, map[string]any{
		"status": "maintenance",
	})
	if maintForceRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on forced maintenance, got %d: %s", maintForceRec.Code, maintForceRec.Body.String())
	}

	// Alice received room_unavailable notification and can mark all read.
	notifRec := doJSON(t, env.router, http.MethodGet, "/api/v1/notifications?unread=true", aliceToken, nil)
	if notifRec.Code != http.StatusOK {
		t.Fatalf("list notifications failed (%d): %s", notifRec.Code, notifRec.Body.String())
	}
	var notifResp struct {
		Data []model.Notification `json:"data"`
	}
	_ = json.Unmarshal(notifRec.Body.Bytes(), &notifResp)
	foundUnavailable := false
	for _, n := range notifResp.Data {
		if n.Type == model.NotificationRoomUnavailable {
			foundUnavailable = true
		}
	}
	if !foundUnavailable {
		t.Fatalf("expected room_unavailable notification for Alice, got %+v", notifResp.Data)
	}

	// Admin utilization analytics returns valid report.
	utilRec := doJSON(t, env.router, http.MethodGet, "/api/v1/admin/analytics/utilization", adminToken, nil)
	if utilRec.Code != http.StatusOK {
		t.Fatalf("utilization analytics failed (%d): %s", utilRec.Code, utilRec.Body.String())
	}
}

func TestConcurrentOverlappingBookings(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, _ := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	bobToken, _ := loginSeedUser(t, env.router, "bob@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	start := time.Now().UTC().Add(4 * time.Hour).Truncate(time.Minute)

	const workers = 10
	var ready sync.WaitGroup
	startGate := make(chan struct{})
	var createdCount atomic.Int32
	var conflictCount atomic.Int32

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		ready.Add(1)
		tok := aliceToken
		if i%2 == 1 {
			tok = bobToken
		}
		go func(token string, idx int) {
			defer wg.Done()
			ready.Done()
			<-startGate

			// Slightly staggered overlapping slots around [start, end).
			s := start.Add(time.Duration(idx%3) * 10 * time.Minute)
			e := s.Add(45 * time.Minute)
			rec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", token, map[string]any{
				"room_id":        roomID,
				"title":          "Concurrent Booking",
				"attendee_count": 2,
				"start_time":     s,
				"end_time":       e,
			})
			switch rec.Code {
			case http.StatusCreated:
				createdCount.Add(1)
			case http.StatusConflict:
				conflictCount.Add(1)
			default:
				t.Errorf("unexpected status %d: %s", rec.Code, rec.Body.String())
			}
		}(tok, i)
	}

	ready.Wait()
	close(startGate)
	wg.Wait()

	if createdCount.Load() != 1 || conflictCount.Load() != workers-1 {
		t.Fatalf("expected 1 created and %d conflicts, got created=%d conflict=%d", workers-1, createdCount.Load(), conflictCount.Load())
	}
}

func TestConcurrentRecurringBookingAtomicRollback(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, _ := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	bobToken, _ := loginSeedUser(t, env.router, "bob@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	// Bob reserves day 3 so Alice's 4-day recurring series conflicts on occurrence #3.
	day1Start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Minute)
	day3Start := day1Start.AddDate(0, 0, 2)
	rec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", bobToken, map[string]any{
		"room_id":    roomID,
		"title":      "Blocker",
		"start_time": day3Start,
		"end_time":   day3Start.Add(time.Hour),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("blocker booking failed (%d): %s", rec.Code, rec.Body.String())
	}

	seriesRec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/recurring", aliceToken, map[string]any{
		"room_id":     roomID,
		"title":       "Daily Standup",
		"start_time":  day1Start,
		"end_time":    day1Start.Add(time.Hour),
		"frequency":   "daily",
		"interval":    1,
		"occurrences": 4,
	})
	if seriesRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict on recurring series, got %d: %s", seriesRec.Code, seriesRec.Body.String())
	}

	// Verify atomic rollback: Alice must have 0 bookings in DB.
	var aliceCount int
	err := env.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM bookings WHERE title = 'Daily Standup'`).Scan(&aliceCount)
	if err != nil {
		t.Fatalf("count recurring bookings: %v", err)
	}
	if aliceCount != 0 {
		t.Fatalf("expected 0 partial occurrences after conflict rollback, got %d", aliceCount)
	}

	// Now launch 5 concurrent recurring series on a clean slot -> exactly 1 wins, 4 roll back cleanly.
	cleanStart := day1Start.AddDate(0, 0, 10)
	const seriesWorkers = 5
	var ready sync.WaitGroup
	gate := make(chan struct{})
	var wins atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < seriesWorkers; i++ {
		wg.Add(1)
		ready.Add(1)
		go func() {
			defer wg.Done()
			ready.Done()
			<-gate
			r := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/recurring", aliceToken, map[string]any{
				"room_id":     roomID,
				"title":       "Concurrent Series",
				"start_time":  cleanStart,
				"end_time":    cleanStart.Add(30 * time.Minute),
				"frequency":   "daily",
				"interval":    1,
				"occurrences": 3,
			})
			if r.Code == http.StatusCreated {
				wins.Add(1)
			} else if r.Code != http.StatusConflict {
				t.Errorf("unexpected status %d: %s", r.Code, r.Body.String())
			}
		}()
	}

	ready.Wait()
	close(gate)
	wg.Wait()

	if wins.Load() != 1 {
		t.Fatalf("expected exactly 1 winning recurring series, got %d", wins.Load())
	}

	var totalOccurrences int
	_ = env.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM bookings WHERE title = 'Concurrent Series'`).Scan(&totalOccurrences)
	if totalOccurrences != 3 {
		t.Fatalf("expected exactly 3 occurrences in DB from the winning series, got %d", totalOccurrences)
	}
}

func TestConcurrentCheckInVsAutoRelease(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, aliceID := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	// Insert a booking whose start_time was 9m59s ago (inside check-in window, right before grace) OR 10m ago
	// Wait: CanCheckIn allows < 10m, ProcessAutoReleases claims >= 10m; to race them at the exact DB lock boundary
	// we insert a booking starting 11m ago and test CheckIn vs AutoRelease? If start was 11m ago, CanCheckIn rejects by time.
	// Instead, seed a booking starting 9m ago and run AutoRelease with custom grace or test row lock serialization:
	// We insert a booking starting 10m00s ago with CheckIn vs AutoRelease at exact same boundary, or test 5 concurrent
	// AutoRelease workers + CheckIn on a booking inside window: actually let's test direct DB serialization where
	// start_time = NOW() - 10m + 100ms, and run 5 concurrent auto-release workers vs check-in right as it crosses 10m!
	// Even cleaner and 100% deterministic: insert a booking starting 5 minutes ago and test CheckIn racing with
	// a service configured with grace=5m vs CheckIn configured with grace=6m? No, real production uses same config!
	// With real same config: CheckIn succeeds iff now < start+10m, AutoRelease succeeds iff now >= start+10m.
	// Putting start_time = NOW() - 10m + 20ms and firing CheckIn + AutoRelease across a 30ms window guarantees they
	// execute right across the exact boundary and NEVER leave inconsistent state!
	bookingID := uuid.New()
	now := time.Now().UTC()
	start := now.Add(-10*time.Minute + 25*time.Millisecond)
	end := start.Add(1 * time.Hour)

	_, err := env.pool.Exec(context.Background(), `
		INSERT INTO bookings (id, user_id, room_id, title, attendee_count, start_time, end_time, status)
		VALUES ($1, $2, $3, 'Race Test', 2, $4, $5, 'confirmed')
	`, bookingID, aliceID, roomID, start, end)
	if err != nil {
		t.Fatalf("insert race booking: %v", err)
	}

	var checkInCode atomic.Int32
	var releasedTotal atomic.Int32
	var wg sync.WaitGroup
	gate := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-gate
		rec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/"+bookingID.String()+"/check-in", aliceToken, nil)
		checkInCode.Store(int32(rec.Code))
	}()

	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			time.Sleep(30 * time.Millisecond)
			n, err := env.bookingSvc.ProcessAutoReleases(context.Background(), 10)
			if err != nil {
				t.Errorf("auto-release error: %v", err)
				return
			}
			releasedTotal.Add(int32(n))
		}()
	}

	close(gate)
	wg.Wait()

	var finalStatus model.BookingStatus
	err = env.pool.QueryRow(context.Background(), `SELECT status FROM bookings WHERE id = $1`, bookingID).Scan(&finalStatus)
	if err != nil {
		t.Fatalf("query final status: %v", err)
	}

	if finalStatus == model.BookingStatusCheckedIn {
		if checkInCode.Load() != http.StatusOK || releasedTotal.Load() != 0 {
			t.Fatalf("inconsistent checked_in outcome: code=%d released=%d", checkInCode.Load(), releasedTotal.Load())
		}
	} else if finalStatus == model.BookingStatusReleased {
		if releasedTotal.Load() != 1 || checkInCode.Load() != http.StatusConflict {
			t.Fatalf("inconsistent released outcome: code=%d released=%d", checkInCode.Load(), releasedTotal.Load())
		}
	} else {
		t.Fatalf("unexpected final status: %s", finalStatus)
	}
}

func TestConcurrentRemindersAndCancellation(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, aliceID := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	now := time.Now().UTC()
	activeID := uuid.New()
	cancelledID := uuid.New()

	// Insert two bookings starting in 20 minutes (inside 30m reminder lead window).
	for _, id := range []uuid.UUID{activeID, cancelledID} {
		_, err := env.pool.Exec(context.Background(), `
			INSERT INTO bookings (id, user_id, room_id, title, attendee_count, start_time, end_time, status)
			VALUES ($1, $2, $3, 'Reminder Test', 2, $4, $5, 'confirmed')
		`, id, aliceID, roomID, now.Add(20*time.Minute), now.Add(80*time.Minute))
		if err != nil {
			t.Fatalf("insert reminder booking: %v", err)
		}
		// Offset second booking by 2 hours so it doesn't overlap the first.
		now = now.Add(2 * time.Hour)
	}

	// Cancel the second booking before workers run.
	cancelRec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/"+cancelledID.String()+"/cancel", aliceToken, map[string]string{
		"reason": "No longer needed",
	})
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel failed (%d): %s", cancelRec.Code, cancelRec.Body.String())
	}

	// Re-adjust cancelledID start_time to 25m from now (still cancelled) to ensure reminder worker ignores cancelled rows.
	_, _ = env.pool.Exec(context.Background(), `UPDATE bookings SET start_time = $2, end_time = $3 WHERE id = $1`,
		cancelledID, time.Now().UTC().Add(25*time.Minute), time.Now().UTC().Add(85*time.Minute))

	// Run 5 concurrent reminder workers across a barrier.
	const workers = 5
	var ready sync.WaitGroup
	gate := make(chan struct{})
	var totalSent atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		ready.Add(1)
		go func() {
			defer wg.Done()
			ready.Done()
			<-gate
			n, err := env.bookingSvc.ProcessReminders(context.Background(), 50)
			if err != nil {
				t.Errorf("process reminders error: %v", err)
				return
			}
			totalSent.Add(int32(n))
		}()
	}

	ready.Wait()
	close(gate)
	wg.Wait()

	if totalSent.Load() != 1 {
		t.Fatalf("expected exactly 1 reminder sent across concurrent workers, got %d", totalSent.Load())
	}

	var activeRemCount, cancelledRemCount int
	_ = env.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM notifications WHERE booking_id = $1 AND type = 'booking_reminder'`, activeID).Scan(&activeRemCount)
	_ = env.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM notifications WHERE booking_id = $1 AND type = 'booking_reminder'`, cancelledID).Scan(&cancelledRemCount)
	if activeRemCount != 1 || cancelledRemCount != 0 {
		t.Fatalf("unexpected reminder counts: active=%d cancelled=%d", activeRemCount, cancelledRemCount)
	}
}

func TestConcurrentUpdateVsCreateConflict(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, _ := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	bobToken, _ := loginSeedUser(t, env.router, "bob@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	slotA := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Minute)
	slotB := slotA.Add(2 * time.Hour)

	createRec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", aliceToken, map[string]any{
		"room_id":    roomID,
		"title":      "Movable Sync",
		"start_time": slotA,
		"end_time":   slotA.Add(time.Hour),
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Data model.Booking `json:"data"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)

	var ready sync.WaitGroup
	gate := make(chan struct{})
	var aliceCode, bobCode atomic.Int32
	var wg sync.WaitGroup

	ready.Add(2)
	wg.Add(2)

	// Alice tries to move her booking into slotB.
	go func() {
		defer wg.Done()
		ready.Done()
		<-gate
		r := doJSON(t, env.router, http.MethodPatch, "/api/v1/bookings/"+created.Data.ID.String(), aliceToken, map[string]any{
			"start_time": slotB,
			"end_time":   slotB.Add(time.Hour),
		})
		aliceCode.Store(int32(r.Code))
	}()

	// Bob tries to book slotB concurrently.
	go func() {
		defer wg.Done()
		ready.Done()
		<-gate
		r := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings", bobToken, map[string]any{
			"room_id":    roomID,
			"title":      "Bob Slot B",
			"start_time": slotB,
			"end_time":   slotB.Add(time.Hour),
		})
		bobCode.Store(int32(r.Code))
	}()

	ready.Wait()
	close(gate)
	wg.Wait()

	aliceOK := aliceCode.Load() == http.StatusOK
	bobOK := bobCode.Load() == http.StatusCreated
	if aliceOK == bobOK {
		t.Fatalf("expected exactly one winner for slotB: alice=%d bob=%d", aliceCode.Load(), bobCode.Load())
	}
}

func TestSeriesCancelHistoryAndNotificationRead(t *testing.T) {
	env := setupIntegration(t)

	aliceToken, _ := loginSeedUser(t, env.router, "alice@roombook.local", "UserPass123!")
	roomID := firstActiveRoomID(t, env.router, aliceToken)

	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Minute)
	rec := doJSON(t, env.router, http.MethodPost, "/api/v1/bookings/recurring", aliceToken, map[string]any{
		"room_id":     roomID,
		"title":       "Weekly Review",
		"start_time":  start,
		"end_time":    start.Add(45 * time.Minute),
		"frequency":   "daily",
		"interval":    1,
		"occurrences": 3,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create recurring failed (%d): %s", rec.Code, rec.Body.String())
	}
	var seriesResp struct {
		Data model.RecurringBookingResponse `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &seriesResp)

	// Cancel future occurrences in series.
	cancelRec := doJSON(t, env.router, http.MethodPost, "/api/v1/booking-series/"+seriesResp.Data.Series.ID.String()+"/cancel", aliceToken, map[string]string{
		"reason": "Project wrapped up",
	})
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("series cancel failed (%d): %s", cancelRec.Code, cancelRec.Body.String())
	}

	// Booking history should include all 3 cancelled occurrences.
	histRec := doJSON(t, env.router, http.MethodGet, "/api/v1/bookings/history", aliceToken, nil)
	if histRec.Code != http.StatusOK {
		t.Fatalf("history failed (%d): %s", histRec.Code, histRec.Body.String())
	}
	var histResp struct {
		Data []model.Booking `json:"data"`
	}
	_ = json.Unmarshal(histRec.Body.Bytes(), &histResp)
	if len(histResp.Data) < 3 {
		t.Fatalf("expected at least 3 history items, got %d", len(histResp.Data))
	}

	// Booking events for first booking should have created + cancelled.
	evRec := doJSON(t, env.router, http.MethodGet, "/api/v1/bookings/"+seriesResp.Data.Bookings[0].ID.String()+"/events", aliceToken, nil)
	if evRec.Code != http.StatusOK {
		t.Fatalf("events failed (%d): %s", evRec.Code, evRec.Body.String())
	}
	var evResp struct {
		Data []model.BookingEvent `json:"data"`
	}
	_ = json.Unmarshal(evRec.Body.Bytes(), &evResp)
	if len(evResp.Data) != 2 {
		t.Fatalf("expected 2 events (created, cancelled), got %d", len(evResp.Data))
	}

	// Mark all notifications read and verify unread count becomes 0.
	readAllRec := doJSON(t, env.router, http.MethodPost, "/api/v1/notifications/read-all", aliceToken, nil)
	if readAllRec.Code != http.StatusOK {
		t.Fatalf("read-all failed (%d): %s", readAllRec.Code, readAllRec.Body.String())
	}

	notifRec := doJSON(t, env.router, http.MethodGet, "/api/v1/notifications?unread=true", aliceToken, nil)
	var notifList struct {
		Data []model.Notification `json:"data"`
		Meta model.PageMeta       `json:"meta"`
	}
	_ = json.Unmarshal(notifRec.Body.Bytes(), &notifList)
	if len(notifList.Data) != 0 || notifList.Meta.UnreadCount == nil || *notifList.Meta.UnreadCount != 0 {
		t.Fatalf("expected 0 unread notifications after read-all, got len=%d meta=%+v", len(notifList.Data), notifList.Meta)
	}
}
