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

type NotificationRepository struct{}

func NewNotificationRepository() *NotificationRepository {
	return &NotificationRepository{}
}

func (r *NotificationRepository) Create(ctx context.Context, db DBTX, n model.Notification) (model.Notification, error) {
	const q = `
		INSERT INTO notifications (id, user_id, booking_id, type, title, message, is_read, read_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, user_id, booking_id, type, title, message, is_read, read_at, created_at
	`
	var out model.Notification
	err := db.QueryRow(ctx, q,
		n.ID, n.UserID, n.BookingID, n.Type, n.Title, n.Message, n.IsRead, n.ReadAt,
	).Scan(
		&out.ID, &out.UserID, &out.BookingID, &out.Type, &out.Title, &out.Message, &out.IsRead, &out.ReadAt, &out.CreatedAt,
	)
	if err != nil {
		if IsUniqueViolation(err) {
			return model.Notification{}, model.NewAppError(model.ErrConflict, "DUPLICATE_NOTIFICATION", "Notification already exists")
		}
		return model.Notification{}, fmt.Errorf("create notification: %w", err)
	}
	return out, nil
}

// CreateReminderIdempotent inserts a reminder notification if one does not already exist for the booking.
func (r *NotificationRepository) CreateReminderIdempotent(ctx context.Context, db DBTX, n model.Notification) (bool, error) {
	const q = `
		INSERT INTO notifications (id, user_id, booking_id, type, title, message, is_read)
		VALUES ($1, $2, $3, 'booking_reminder', $4, $5, FALSE)
		ON CONFLICT (booking_id) WHERE type = 'booking_reminder' AND booking_id IS NOT NULL DO NOTHING
	`
	tag, err := db.Exec(ctx, q, n.ID, n.UserID, n.BookingID, n.Title, n.Message)
	if err != nil {
		return false, fmt.Errorf("create idempotent reminder: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *NotificationRepository) ListByUser(ctx context.Context, db DBTX, filter model.NotificationFilter) ([]model.Notification, int64, int64, error) {
	clauses := []string{"user_id = $1"}
	args := []any{filter.UserID}
	if filter.UnreadOnly {
		clauses = append(clauses, "is_read = FALSE")
	}
	where := strings.Join(clauses, " AND ")

	var total int64
	if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM notifications WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, 0, fmt.Errorf("count notifications: %w", err)
	}

	var unreadCount int64
	if err := db.QueryRow(ctx, "SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND is_read = FALSE", filter.UserID).Scan(&unreadCount); err != nil {
		return nil, 0, 0, fmt.Errorf("count unread notifications: %w", err)
	}

	limitArg := len(args) + 1
	offsetArg := len(args) + 2
	q := fmt.Sprintf(`
		SELECT id, user_id, booking_id, type, title, message, is_read, read_at, created_at
		FROM notifications
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, where, limitArg, offsetArg)

	rows, err := db.Query(ctx, q, append(args, filter.Pagination.Limit, filter.Pagination.Offset())...)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	items := make([]model.Notification, 0)
	for rows.Next() {
		var n model.Notification
		if err := rows.Scan(
			&n.ID, &n.UserID, &n.BookingID, &n.Type, &n.Title, &n.Message, &n.IsRead, &n.ReadAt, &n.CreatedAt,
		); err != nil {
			return nil, 0, 0, fmt.Errorf("scan notification: %w", err)
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("iterate notifications: %w", err)
	}

	return items, total, unreadCount, nil
}

func (r *NotificationRepository) MarkRead(ctx context.Context, db DBTX, id, userID uuid.UUID) (model.Notification, error) {
	const q = `
		UPDATE notifications
		SET is_read = TRUE,
		    read_at = COALESCE(read_at, NOW())
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, booking_id, type, title, message, is_read, read_at, created_at
	`
	var out model.Notification
	err := db.QueryRow(ctx, q, id, userID).Scan(
		&out.ID, &out.UserID, &out.BookingID, &out.Type, &out.Title, &out.Message, &out.IsRead, &out.ReadAt, &out.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Notification{}, model.NewAppError(model.ErrNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found")
		}
		return model.Notification{}, fmt.Errorf("mark notification read: %w", err)
	}
	return out, nil
}

func (r *NotificationRepository) MarkAllRead(ctx context.Context, db DBTX, userID uuid.UUID) (int64, error) {
	const q = `
		UPDATE notifications
		SET is_read = TRUE,
		    read_at = NOW()
		WHERE user_id = $1 AND is_read = FALSE
	`
	tag, err := db.Exec(ctx, q, userID)
	if err != nil {
		return 0, fmt.Errorf("mark all notifications read: %w", err)
	}
	return tag.RowsAffected(), nil
}
