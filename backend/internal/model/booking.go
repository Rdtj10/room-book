package model

import (
	"time"

	"github.com/google/uuid"
)

type BookingStatus string

const (
	BookingStatusConfirmed BookingStatus = "confirmed"
	BookingStatusCheckedIn BookingStatus = "checked_in"
	BookingStatusCancelled BookingStatus = "cancelled"
	BookingStatusReleased  BookingStatus = "released"
	BookingStatusCompleted BookingStatus = "completed"
)

func (s BookingStatus) IsValid() bool {
	switch s {
	case BookingStatusConfirmed, BookingStatusCheckedIn, BookingStatusCancelled, BookingStatusReleased, BookingStatusCompleted:
		return true
	default:
		return false
	}
}

type RecurrenceFrequency string

const (
	FrequencyDaily  RecurrenceFrequency = "daily"
	FrequencyWeekly RecurrenceFrequency = "weekly"
)

type ActorType string

const (
	ActorUser   ActorType = "user"
	ActorAdmin  ActorType = "admin"
	ActorSystem ActorType = "system"
)

type BookingEventType string

const (
	EventCreated        BookingEventType = "created"
	EventUpdated        BookingEventType = "updated"
	EventCancelled      BookingEventType = "cancelled"
	EventCheckedIn      BookingEventType = "checked_in"
	EventAutoReleased   BookingEventType = "auto_released"
	EventAdminCancelled BookingEventType = "admin_cancelled"
	EventCompleted      BookingEventType = "completed"
)

type BookingSeries struct {
	ID              uuid.UUID           `json:"id"`
	UserID          uuid.UUID           `json:"user_id"`
	RoomID          uuid.UUID           `json:"room_id"`
	Title           string              `json:"title"`
	Frequency       RecurrenceFrequency `json:"frequency"`
	IntervalCount   int                 `json:"interval_count"`
	DaysOfWeek      []int16             `json:"days_of_week"`
	Timezone        string              `json:"timezone"`
	StartsOn        time.Time           `json:"starts_on"`
	UntilAt         *time.Time          `json:"until_at,omitempty"`
	OccurrenceCount int                 `json:"occurrence_count"`
	CreatedAt       time.Time           `json:"created_at"`
}

type Booking struct {
	ID                 uuid.UUID     `json:"id"`
	SeriesID           *uuid.UUID    `json:"series_id,omitempty"`
	UserID             uuid.UUID     `json:"user_id"`
	RoomID             uuid.UUID     `json:"room_id"`
	RoomName           string        `json:"room_name,omitempty"`
	RoomLocation       string        `json:"room_location,omitempty"`
	UserEmail          string        `json:"user_email,omitempty"`
	UserFullName       string        `json:"user_full_name,omitempty"`
	Title              string        `json:"title"`
	Description        string        `json:"description"`
	AttendeeCount      int           `json:"attendee_count"`
	StartTime          time.Time     `json:"start_time"`
	EndTime            time.Time     `json:"end_time"`
	Status             BookingStatus `json:"status"`
	CheckedInAt        *time.Time    `json:"checked_in_at,omitempty"`
	CancelledAt        *time.Time    `json:"cancelled_at,omitempty"`
	ReleasedAt         *time.Time    `json:"released_at,omitempty"`
	CancellationReason string        `json:"cancellation_reason,omitempty"`
	ReminderSentAt     *time.Time    `json:"reminder_sent_at,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

type BookingEvent struct {
	ID             uuid.UUID        `json:"id"`
	BookingID      uuid.UUID        `json:"booking_id"`
	ActorUserID    *uuid.UUID       `json:"actor_user_id,omitempty"`
	ActorType      ActorType        `json:"actor_type"`
	EventType      BookingEventType `json:"event_type"`
	PreviousStatus *BookingStatus   `json:"previous_status,omitempty"`
	NewStatus      BookingStatus    `json:"new_status"`
	Metadata       map[string]any   `json:"metadata"`
	CreatedAt      time.Time        `json:"created_at"`
}

type TimeSlot struct {
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
}

type CreateBookingRequest struct {
	RoomID        uuid.UUID `json:"room_id" binding:"required"`
	Title         string    `json:"title" binding:"required,min=2,max=150"`
	Description   string    `json:"description" binding:"max=1000"`
	AttendeeCount int       `json:"attendee_count" binding:"omitempty,min=1,max=500"`
	StartTime     time.Time `json:"start_time" binding:"required"`
	EndTime       time.Time `json:"end_time" binding:"required"`
}

type CreateRecurringBookingRequest struct {
	RoomID        uuid.UUID           `json:"room_id" binding:"required"`
	Title         string              `json:"title" binding:"required,min=2,max=150"`
	Description   string              `json:"description" binding:"max=1000"`
	AttendeeCount int                 `json:"attendee_count" binding:"omitempty,min=1,max=500"`
	StartTime     time.Time           `json:"start_time" binding:"required"`
	EndTime       time.Time           `json:"end_time" binding:"required"`
	Timezone      string              `json:"timezone"`
	Frequency     RecurrenceFrequency `json:"frequency" binding:"required,oneof=daily weekly"`
	Interval      int                 `json:"interval" binding:"omitempty,min=1,max=12"`
	DaysOfWeek    []int               `json:"days_of_week"`
	Occurrences   *int                `json:"occurrences" binding:"omitempty,min=1,max=52"`
	UntilDate     *time.Time          `json:"until_date"`
}

type UpdateBookingRequest struct {
	RoomID        *uuid.UUID `json:"room_id"`
	Title         *string    `json:"title" binding:"omitempty,min=2,max=150"`
	Description   *string    `json:"description" binding:"omitempty,max=1000"`
	AttendeeCount *int       `json:"attendee_count" binding:"omitempty,min=1,max=500"`
	StartTime     *time.Time `json:"start_time"`
	EndTime       *time.Time `json:"end_time"`
}

type CancelBookingRequest struct {
	Reason string `json:"reason" binding:"max=500"`
}

type RecurringBookingResponse struct {
	Series   BookingSeries `json:"series"`
	Bookings []Booking     `json:"bookings"`
}

type BookingFilter struct {
	UserID       *uuid.UUID
	RoomID       *uuid.UUID
	Status       *BookingStatus
	From         *time.Time
	To           *time.Time
	UpcomingOnly bool
	HistoryOnly  bool
	Now          time.Time
	Pagination   Pagination
}

type ActivityFilter struct {
	EventType  *BookingEventType
	RoomID     *uuid.UUID
	UserID     *uuid.UUID
	From       *time.Time
	To         *time.Time
	Pagination Pagination
}

type RoomUtilizationReport struct {
	RoomID             uuid.UUID `json:"room_id"`
	RoomName           string    `json:"room_name"`
	Location           string    `json:"location"`
	Capacity           int       `json:"capacity"`
	Status             string    `json:"status"`
	TotalBookings      int64     `json:"total_bookings"`
	CheckedInCount     int64     `json:"checked_in_count"`
	AutoReleasedCount  int64     `json:"auto_released_count"`
	CancelledCount     int64     `json:"cancelled_count"`
	BookedHours        float64   `json:"booked_hours"`
	AvailableHours     float64   `json:"available_hours"`
	UtilizationPercent float64   `json:"utilization_percent"`
}
