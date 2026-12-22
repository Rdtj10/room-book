package model

import (
	"time"

	"github.com/google/uuid"
)

type NotificationType string

const (
	NotificationBookingConfirmed NotificationType = "booking_confirmed"
	NotificationBookingUpdated   NotificationType = "booking_updated"
	NotificationBookingCancelled NotificationType = "booking_cancelled"
	NotificationBookingReleased  NotificationType = "booking_released"
	NotificationBookingReminder  NotificationType = "booking_reminder"
	NotificationRoomUnavailable  NotificationType = "room_unavailable"
)

type Notification struct {
	ID        uuid.UUID        `json:"id"`
	UserID    uuid.UUID        `json:"user_id"`
	BookingID *uuid.UUID       `json:"booking_id,omitempty"`
	Type      NotificationType `json:"type"`
	Title     string           `json:"title"`
	Message   string           `json:"message"`
	IsRead    bool             `json:"is_read"`
	ReadAt    *time.Time       `json:"read_at,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
}

type NotificationFilter struct {
	UserID     uuid.UUID
	UnreadOnly bool
	Pagination Pagination
}
