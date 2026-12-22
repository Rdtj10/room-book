package model

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

type RoomStatus string

const (
	RoomStatusActive      RoomStatus = "active"
	RoomStatusMaintenance RoomStatus = "maintenance"
	RoomStatusInactive    RoomStatus = "inactive"
)

func (s RoomStatus) IsValid() bool {
	return s == RoomStatusActive || s == RoomStatusMaintenance || s == RoomStatusInactive
}

type Room struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	Location  string     `json:"location"`
	Floor     int        `json:"floor"`
	Capacity  int        `json:"capacity"`
	Amenities []string   `json:"amenities"`
	Status    RoomStatus `json:"status"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type CreateRoomRequest struct {
	Name      string     `json:"name" binding:"required,min=2,max=100"`
	Location  string     `json:"location" binding:"required,min=2,max=120"`
	Floor     int        `json:"floor"`
	Capacity  int        `json:"capacity" binding:"required,min=1,max=500"`
	Amenities []string   `json:"amenities"`
	Status    RoomStatus `json:"status"`
}

type UpdateRoomRequest struct {
	Name           *string     `json:"name" binding:"omitempty,min=2,max=100"`
	Location       *string     `json:"location" binding:"omitempty,min=2,max=120"`
	Floor          *int        `json:"floor"`
	Capacity       *int        `json:"capacity" binding:"omitempty,min=1,max=500"`
	Amenities      *[]string   `json:"amenities"`
	Status         *RoomStatus `json:"status"`
	CancelExisting bool        `json:"cancel_existing"`
}

type RoomFilter struct {
	Status      *RoomStatus
	MinCapacity int
	Location    string
	Amenities   []string
	Query       string
	Pagination  Pagination
}

type AvailableRoomSearch struct {
	StartTime   time.Time
	EndTime     time.Time
	MinCapacity int
	Location    string
	Amenities   []string
	Pagination  Pagination
}

// NormalizeAmenities trims, lowercases, drops blanks, and deduplicates amenities.
func NormalizeAmenities(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		norm := strings.ToLower(strings.TrimSpace(raw))
		if norm == "" {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}
