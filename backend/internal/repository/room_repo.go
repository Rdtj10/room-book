package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"backend/internal/model"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type RoomRepository struct{}

func NewRoomRepository() *RoomRepository {
	return &RoomRepository{}
}

func (r *RoomRepository) Create(ctx context.Context, db DBTX, room model.Room) (model.Room, error) {
	const q = `
		INSERT INTO rooms (id, name, location, floor, capacity, amenities, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, name, location, floor, capacity, amenities, status, created_at, updated_at
	`
	out, err := scanRoom(db.QueryRow(ctx, q,
		room.ID, room.Name, room.Location, room.Floor, room.Capacity, room.Amenities, room.Status,
	))
	if err != nil {
		if IsUniqueViolation(err) {
			return model.Room{}, model.NewAppError(model.ErrConflict, "ROOM_NAME_EXISTS", "A room with this name already exists")
		}
		return model.Room{}, fmt.Errorf("create room: %w", err)
	}
	return out, nil
}

func (r *RoomRepository) GetByID(ctx context.Context, db DBTX, id uuid.UUID) (model.Room, error) {
	const q = `
		SELECT id, name, location, floor, capacity, amenities, status, created_at, updated_at
		FROM rooms
		WHERE id = $1
	`
	out, err := scanRoom(db.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Room{}, model.NewAppError(model.ErrNotFound, "ROOM_NOT_FOUND", "Meeting room not found")
		}
		return model.Room{}, fmt.Errorf("get room: %w", err)
	}
	return out, nil
}

func (r *RoomRepository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (model.Room, error) {
	const q = `
		SELECT id, name, location, floor, capacity, amenities, status, created_at, updated_at
		FROM rooms
		WHERE id = $1
		FOR UPDATE
	`
	out, err := scanRoom(tx.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Room{}, model.NewAppError(model.ErrNotFound, "ROOM_NOT_FOUND", "Meeting room not found")
		}
		return model.Room{}, fmt.Errorf("lock room for update: %w", err)
	}
	return out, nil
}

func (r *RoomRepository) GetByIDForShare(ctx context.Context, tx pgx.Tx, id uuid.UUID) (model.Room, error) {
	const q = `
		SELECT id, name, location, floor, capacity, amenities, status, created_at, updated_at
		FROM rooms
		WHERE id = $1
		FOR SHARE
	`
	out, err := scanRoom(tx.QueryRow(ctx, q, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Room{}, model.NewAppError(model.ErrNotFound, "ROOM_NOT_FOUND", "Meeting room not found")
		}
		return model.Room{}, fmt.Errorf("lock room for share: %w", err)
	}
	return out, nil
}

func (r *RoomRepository) Update(ctx context.Context, db DBTX, room model.Room) (model.Room, error) {
	const q = `
		UPDATE rooms
		SET name = $2,
		    location = $3,
		    floor = $4,
		    capacity = $5,
		    amenities = $6,
		    status = $7,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, name, location, floor, capacity, amenities, status, created_at, updated_at
	`
	out, err := scanRoom(db.QueryRow(ctx, q,
		room.ID, room.Name, room.Location, room.Floor, room.Capacity, room.Amenities, room.Status,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Room{}, model.NewAppError(model.ErrNotFound, "ROOM_NOT_FOUND", "Meeting room not found")
		}
		if IsUniqueViolation(err) {
			return model.Room{}, model.NewAppError(model.ErrConflict, "ROOM_NAME_EXISTS", "A room with this name already exists")
		}
		return model.Room{}, fmt.Errorf("update room: %w", err)
	}
	return out, nil
}

func (r *RoomRepository) List(ctx context.Context, db DBTX, filter model.RoomFilter) ([]model.Room, int64, error) {
	where, args := buildRoomWhere(filter)

	countSQL := "SELECT COUNT(*) FROM rooms WHERE " + where
	var total int64
	if err := db.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count rooms: %w", err)
	}

	argIdx := len(args) + 1
	listSQL := fmt.Sprintf(`
		SELECT id, name, location, floor, capacity, amenities, status, created_at, updated_at
		FROM rooms
		WHERE %s
		ORDER BY capacity ASC, name ASC
		LIMIT $%d OFFSET $%d
	`, where, argIdx, argIdx+1)
	listArgs := append(args, filter.Pagination.Limit, filter.Pagination.Offset())

	rows, err := db.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list rooms: %w", err)
	}
	defer rows.Close()

	rooms, err := collectRooms(rows)
	if err != nil {
		return nil, 0, err
	}
	return rooms, total, nil
}

// FindAvailable returns active rooms free across [StartTime, EndTime), ranked by best-fit capacity first.
func (r *RoomRepository) FindAvailable(ctx context.Context, db DBTX, search model.AvailableRoomSearch) ([]model.Room, int64, error) {
	active := model.RoomStatusActive
	filter := model.RoomFilter{
		Status:      &active,
		MinCapacity: search.MinCapacity,
		Location:    search.Location,
		Amenities:   search.Amenities,
	}
	where, args := buildRoomWhere(filter)

	startArg := len(args) + 1
	endArg := len(args) + 2
	availabilityClause := fmt.Sprintf(`
		AND NOT EXISTS (
			SELECT 1
			FROM bookings b
			WHERE b.room_id = rooms.id
			  AND b.status IN ('confirmed', 'checked_in')
			  AND tstzrange(b.start_time, b.end_time, '[)') && tstzrange($%d, $%d, '[)')
		)
	`, startArg, endArg)

	fullWhere := where + availabilityClause
	fullArgs := append(args, search.StartTime.UTC(), search.EndTime.UTC())

	countSQL := "SELECT COUNT(*) FROM rooms WHERE " + fullWhere
	var total int64
	if err := db.QueryRow(ctx, countSQL, fullArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count available rooms: %w", err)
	}

	limitArg := len(fullArgs) + 1
	offsetArg := len(fullArgs) + 2
	listSQL := fmt.Sprintf(`
		SELECT id, name, location, floor, capacity, amenities, status, created_at, updated_at
		FROM rooms
		WHERE %s
		ORDER BY capacity ASC, name ASC
		LIMIT $%d OFFSET $%d
	`, fullWhere, limitArg, offsetArg)
	listArgs := append(fullArgs, search.Pagination.Limit, search.Pagination.Offset())

	rows, err := db.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("find available rooms: %w", err)
	}
	defer rows.Close()

	rooms, err := collectRooms(rows)
	if err != nil {
		return nil, 0, err
	}
	return rooms, total, nil
}

func buildRoomWhere(filter model.RoomFilter) (string, []any) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 5)

	if filter.Status != nil {
		args = append(args, *filter.Status)
		clauses = append(clauses, fmt.Sprintf("status = $%d", len(args)))
	}
	if filter.MinCapacity > 0 {
		args = append(args, filter.MinCapacity)
		clauses = append(clauses, fmt.Sprintf("capacity >= $%d", len(args)))
	}
	if loc := strings.TrimSpace(filter.Location); loc != "" {
		args = append(args, "%"+loc+"%")
		clauses = append(clauses, fmt.Sprintf("location ILIKE $%d", len(args)))
	}
	if len(filter.Amenities) > 0 {
		args = append(args, filter.Amenities)
		clauses = append(clauses, fmt.Sprintf("amenities @> $%d::text[]", len(args)))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		clauses = append(clauses, fmt.Sprintf("(name ILIKE $%d OR location ILIKE $%d)", idx, idx))
	}

	return strings.Join(clauses, " AND "), args
}

func scanRoom(row pgx.Row) (model.Room, error) {
	var rm model.Room
	err := row.Scan(
		&rm.ID,
		&rm.Name,
		&rm.Location,
		&rm.Floor,
		&rm.Capacity,
		&rm.Amenities,
		&rm.Status,
		&rm.CreatedAt,
		&rm.UpdatedAt,
	)
	if rm.Amenities == nil {
		rm.Amenities = []string{}
	}
	return rm, err
}

func collectRooms(rows pgx.Rows) ([]model.Room, error) {
	out := make([]model.Room, 0)
	for rows.Next() {
		var rm model.Room
		if err := rows.Scan(
			&rm.ID,
			&rm.Name,
			&rm.Location,
			&rm.Floor,
			&rm.Capacity,
			&rm.Amenities,
			&rm.Status,
			&rm.CreatedAt,
			&rm.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan room: %w", err)
		}
		if rm.Amenities == nil {
			rm.Amenities = []string{}
		}
		out = append(out, rm)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rooms: %w", err)
	}
	return out, nil
}
