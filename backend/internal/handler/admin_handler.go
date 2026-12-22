package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AdminHandler struct {
	bookingSvc *service.BookingService
}

func NewAdminHandler(bookingSvc *service.BookingService) *AdminHandler {
	return &AdminHandler{bookingSvc: bookingSvc}
}

func (h *AdminHandler) ListAllBookings(c *gin.Context) {
	filter, err := parseBookingFilter(c, nil, false)
	if err != nil {
		RespondError(c, err)
		return
	}

	bookings, total, err := h.bookingSvc.ListBookings(c.Request.Context(), filter)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondList(c, http.StatusOK, bookings, model.PageMeta{
		Page:  filter.Pagination.Page,
		Limit: filter.Pagination.Limit,
		Total: total,
	})
}

func (h *AdminHandler) ListActivity(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))

	filter := model.ActivityFilter{
		Pagination: model.NormalizePagination(page, limit),
	}

	if raw := strings.TrimSpace(c.Query("event_type")); raw != "" {
		ev := model.BookingEventType(raw)
		filter.EventType = &ev
	}
	if raw := strings.TrimSpace(c.Query("room_id")); raw != "" {
		rid, err := uuid.Parse(raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ROOM_ID", "Invalid room_id query parameter"))
			return
		}
		filter.RoomID = &rid
	}
	if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
		uid, err := uuid.Parse(raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_USER_ID", "Invalid user_id query parameter"))
			return
		}
		filter.UserID = &uid
	}
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "from must be valid RFC3339"))
			return
		}
		u := t.UTC()
		filter.From = &u
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "to must be valid RFC3339"))
			return
		}
		u := t.UTC()
		filter.To = &u
	}

	events, total, err := h.bookingSvc.ListActivity(c.Request.Context(), filter)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondList(c, http.StatusOK, events, model.PageMeta{
		Page:  filter.Pagination.Page,
		Limit: filter.Pagination.Limit,
		Total: total,
	})
}

func (h *AdminHandler) RoomUtilization(c *gin.Context) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -30)
	to := now

	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "from must be valid RFC3339"))
			return
		}
		from = t.UTC()
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "to must be valid RFC3339"))
			return
		}
		to = t.UTC()
	}

	var roomID *uuid.UUID
	if raw := strings.TrimSpace(c.Query("room_id")); raw != "" {
		rid, err := uuid.Parse(raw)
		if err != nil {
			RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ROOM_ID", "Invalid room_id query parameter"))
			return
		}
		roomID = &rid
	}

	reports, err := h.bookingSvc.GetRoomUtilization(c.Request.Context(), from, to, roomID)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondData(c, http.StatusOK, gin.H{
		"from":  from,
		"to":    to,
		"rooms": reports,
	})
}
