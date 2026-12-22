package service

import (
	"context"

	"backend/internal/model"
	"backend/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type NotificationService struct {
	pool          *pgxpool.Pool
	notifications *repository.NotificationRepository
}

func NewNotificationService(pool *pgxpool.Pool, notifications *repository.NotificationRepository) *NotificationService {
	return &NotificationService{
		pool:          pool,
		notifications: notifications,
	}
}

func (s *NotificationService) List(ctx context.Context, filter model.NotificationFilter) ([]model.Notification, int64, int64, error) {
	filter.Pagination = model.NormalizePagination(filter.Pagination.Page, filter.Pagination.Limit)
	return s.notifications.ListByUser(ctx, s.pool, filter)
}

func (s *NotificationService) MarkRead(ctx context.Context, notificationID, userID uuid.UUID) (model.Notification, error) {
	return s.notifications.MarkRead(ctx, s.pool, notificationID, userID)
}

func (s *NotificationService) MarkAllRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	return s.notifications.MarkAllRead(ctx, s.pool, userID)
}
