package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"backend/internal/model"
	"backend/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RoomBookingMaintainer coordinates future bookings when a room becomes unavailable.
type RoomBookingMaintainer interface {
	CountFutureConfirmedByRoom(ctx context.Context, tx pgx.Tx, roomID uuid.UUID, now time.Time) (int64, error)
	CancelFutureConfirmedByRoom(ctx context.Context, tx pgx.Tx, roomID uuid.UUID, adminID uuid.UUID, now time.Time, reason string) (int64, error)
}

type RoomService struct {
	pool        *pgxpool.Pool
	rooms       *repository.RoomRepository
	maintainer  RoomBookingMaintainer
	minDuration time.Duration
	maxDuration time.Duration
	nowFn       func() time.Time
}

func NewRoomService(
	pool *pgxpool.Pool,
	rooms *repository.RoomRepository,
	maintainer RoomBookingMaintainer,
	minDurationMinutes int,
	maxDurationMinutes int,
) *RoomService {
	return &RoomService{
		pool:        pool,
		rooms:       rooms,
		maintainer:  maintainer,
		minDuration: time.Duration(minDurationMinutes) * time.Minute,
		maxDuration: time.Duration(maxDurationMinutes) * time.Minute,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

func (s *RoomService) CreateRoom(ctx context.Context, req model.CreateRoomRequest) (model.Room, error) {
	name := strings.TrimSpace(req.Name)
	location := strings.TrimSpace(req.Location)
	if len(name) < 2 || len(location) < 2 {
		return model.Room{}, model.NewAppError(model.ErrValidation, "INVALID_ROOM_INPUT", "Room name and location must be at least 2 characters")
	}
	if req.Capacity <= 0 {
		return model.Room{}, model.NewAppError(model.ErrValidation, "INVALID_CAPACITY", "Room capacity must be greater than zero")
	}

	status := req.Status
	if status == "" {
		status = model.RoomStatusActive
	}
	if !status.IsValid() {
		return model.Room{}, model.NewAppError(model.ErrValidation, "INVALID_ROOM_STATUS", "Room status must be active, maintenance, or inactive")
	}

	room := model.Room{
		ID:        uuid.New(),
		Name:      name,
		Location:  location,
		Floor:     req.Floor,
		Capacity:  req.Capacity,
		Amenities: model.NormalizeAmenities(req.Amenities),
		Status:    status,
	}

	return s.rooms.Create(ctx, s.pool, room)
}

func (s *RoomService) GetRoom(ctx context.Context, id uuid.UUID, includeNonActive bool) (model.Room, error) {
	room, err := s.rooms.GetByID(ctx, s.pool, id)
	if err != nil {
		return model.Room{}, err
	}
	if !includeNonActive && room.Status == model.RoomStatusInactive {
		return model.Room{}, model.NewAppError(model.ErrNotFound, "ROOM_NOT_FOUND", "Meeting room not found")
	}
	return room, nil
}

func (s *RoomService) ListRooms(ctx context.Context, filter model.RoomFilter, isAdmin bool) ([]model.Room, int64, error) {
	if !isAdmin {
		active := model.RoomStatusActive
		filter.Status = &active
	}
	filter.Amenities = model.NormalizeAmenities(filter.Amenities)
	filter.Pagination = model.NormalizePagination(filter.Pagination.Page, filter.Pagination.Limit)
	return s.rooms.List(ctx, s.pool, filter)
}

func (s *RoomService) SearchAvailableRooms(ctx context.Context, search model.AvailableRoomSearch) ([]model.Room, int64, error) {
	if err := ValidateTimeRange(search.StartTime, search.EndTime, s.minDuration, s.maxDuration); err != nil {
		return nil, 0, err
	}
	search.Amenities = model.NormalizeAmenities(search.Amenities)
	search.Pagination = model.NormalizePagination(search.Pagination.Page, search.Pagination.Limit)
	return s.rooms.FindAvailable(ctx, s.pool, search)
}

func (s *RoomService) UpdateRoom(ctx context.Context, adminID uuid.UUID, roomID uuid.UUID, req model.UpdateRoomRequest) (model.Room, int64, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return model.Room{}, 0, fmt.Errorf("begin update room tx: %w", err)
	}
	defer tx.Rollback(ctx)

	room, err := s.rooms.GetByIDForUpdate(ctx, tx, roomID)
	if err != nil {
		return model.Room{}, 0, err
	}

	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if len(trimmed) < 2 {
			return model.Room{}, 0, model.NewAppError(model.ErrValidation, "INVALID_ROOM_INPUT", "Room name must be at least 2 characters")
		}
		room.Name = trimmed
	}
	if req.Location != nil {
		trimmed := strings.TrimSpace(*req.Location)
		if len(trimmed) < 2 {
			return model.Room{}, 0, model.NewAppError(model.ErrValidation, "INVALID_ROOM_INPUT", "Room location must be at least 2 characters")
		}
		room.Location = trimmed
	}
	if req.Floor != nil {
		room.Floor = *req.Floor
	}
	if req.Capacity != nil {
		if *req.Capacity <= 0 {
			return model.Room{}, 0, model.NewAppError(model.ErrValidation, "INVALID_CAPACITY", "Room capacity must be greater than zero")
		}
		room.Capacity = *req.Capacity
	}
	if req.Amenities != nil {
		room.Amenities = model.NormalizeAmenities(*req.Amenities)
	}

	var cancelledCount int64
	if req.Status != nil {
		if !req.Status.IsValid() {
			return model.Room{}, 0, model.NewAppError(model.ErrValidation, "INVALID_ROOM_STATUS", "Room status must be active, maintenance, or inactive")
		}
		if *req.Status != model.RoomStatusActive && room.Status != *req.Status && s.maintainer != nil {
			now := s.nowFn()
			if req.CancelExisting {
				reason := fmt.Sprintf("Room status changed to %s", *req.Status)
				cancelledCount, err = s.maintainer.CancelFutureConfirmedByRoom(ctx, tx, roomID, adminID, now, reason)
				if err != nil {
					return model.Room{}, 0, err
				}
			} else {
				affected, err := s.maintainer.CountFutureConfirmedByRoom(ctx, tx, roomID, now)
				if err != nil {
					return model.Room{}, 0, err
				}
				if affected > 0 {
					return model.Room{}, 0, model.NewAppErrorWithDetails(
						model.ErrConflict,
						"ROOM_HAS_FUTURE_BOOKINGS",
						"Room has future confirmed bookings; pass cancel_existing=true to cancel them and notify users",
						map[string]any{"affected_bookings": affected},
					)
				}
			}
		}
		room.Status = *req.Status
	}

	updated, err := s.rooms.Update(ctx, tx, room)
	if err != nil {
		return model.Room{}, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Room{}, 0, fmt.Errorf("commit update room tx: %w", err)
	}

	return updated, cancelledCount, nil
}

func (s *RoomService) DeactivateRoom(ctx context.Context, adminID, roomID uuid.UUID, cancelExisting bool) (model.Room, int64, error) {
	inactive := model.RoomStatusInactive
	return s.UpdateRoom(ctx, adminID, roomID, model.UpdateRoomRequest{
		Status:         &inactive,
		CancelExisting: cancelExisting,
	})
}

// ValidateTimeRange checks that a start/end window is well-formed and within allowed duration bounds.
func ValidateTimeRange(start, end time.Time, minDuration, maxDuration time.Duration) error {
	if start.IsZero() || end.IsZero() {
		return model.NewAppError(model.ErrValidation, "INVALID_TIME_RANGE", "start_time and end_time are required")
	}
	if !end.After(start) {
		return model.NewAppError(model.ErrValidation, "INVALID_TIME_RANGE", "end_time must be after start_time")
	}
	dur := end.Sub(start)
	if dur < minDuration {
		return model.NewAppError(model.ErrValidation, "DURATION_TOO_SHORT", fmt.Sprintf("Booking duration must be at least %d minutes", int(minDuration.Minutes())))
	}
	if dur > maxDuration {
		return model.NewAppError(model.ErrValidation, "DURATION_TOO_LONG", fmt.Sprintf("Booking duration cannot exceed %d minutes", int(maxDuration.Minutes())))
	}
	return nil
}
