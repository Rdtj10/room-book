package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type BookingHandler struct {
	bookingSvc *service.BookingService
}

func NewBookingHandler(bookingSvc *service.BookingService) *BookingHandler {
	return &BookingHandler{bookingSvc: bookingSvc}
}

func (h *BookingHandler) CreateBooking(c *gin.Context) {
	var req model.CreateBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	authUser, _ := GetAuthUser(c)
	booking, err := h.bookingSvc.CreateBooking(c.Request.Context(), authUser, req)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusCreated, booking)
}

func (h *BookingHandler) CreateRecurringBookings(c *gin.Context) {
	var req model.CreateRecurringBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	authUser, _ := GetAuthUser(c)
	resp, err := h.bookingSvc.CreateRecurringBookings(c.Request.Context(), authUser, req)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusCreated, resp)
}

func (h *BookingHandler) ListMyBookings(c *gin.Context) {
	authUser, _ := GetAuthUser(c)
	filter, err := parseBookingFilter(c, &authUser.ID, false)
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

func (h *BookingHandler) ListMyHistory(c *gin.Context) {
	authUser, _ := GetAuthUser(c)
	filter, err := parseBookingFilter(c, &authUser.ID, true)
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

func (h *BookingHandler) GetBooking(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking ID"))
		return
	}

	authUser, _ := GetAuthUser(c)
	booking, err := h.bookingSvc.GetBooking(c.Request.Context(), authUser, id)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, booking)
}

func (h *BookingHandler) GetBookingEvents(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking ID"))
		return
	}

	authUser, _ := GetAuthUser(c)
	events, err := h.bookingSvc.GetBookingEvents(c.Request.Context(), authUser, id)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, events)
}

func (h *BookingHandler) UpdateBooking(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking ID"))
		return
	}

	var req model.UpdateBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	authUser, _ := GetAuthUser(c)
	updated, err := h.bookingSvc.UpdateBooking(c.Request.Context(), authUser, id, req)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, updated)
}

func (h *BookingHandler) CancelBooking(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking ID"))
		return
	}

	var req model.CancelBookingRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		RespondBindError(c, err)
		return
	}

	authUser, _ := GetAuthUser(c)
	updated, err := h.bookingSvc.CancelBooking(c.Request.Context(), authUser, id, req.Reason)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, updated)
}

func (h *BookingHandler) CheckIn(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking ID"))
		return
	}

	authUser, _ := GetAuthUser(c)
	updated, err := h.bookingSvc.CheckIn(c.Request.Context(), authUser, id)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, updated)
}

func (h *BookingHandler) CancelSeries(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid booking series ID"))
		return
	}

	var req model.CancelBookingRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		RespondBindError(c, err)
		return
	}

	authUser, _ := GetAuthUser(c)
	cancelledCount, err := h.bookingSvc.CancelSeriesFuture(c.Request.Context(), authUser, id, req.Reason)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, gin.H{
		"series_id":       id,
		"cancelled_count": cancelledCount,
	})
}

func parseBookingFilter(c *gin.Context, forcedUserID *uuid.UUID, historyOnly bool) (model.BookingFilter, error) {
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	upcomingOnly, _ := strconv.ParseBool(c.Query("upcoming"))

	filter := model.BookingFilter{
		UserID:       forcedUserID,
		UpcomingOnly: upcomingOnly,
		HistoryOnly:  historyOnly,
		Pagination:   model.NormalizePagination(page, limit),
	}

	if forcedUserID == nil {
		if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
			uid, err := uuid.Parse(raw)
			if err != nil {
				return model.BookingFilter{}, model.NewAppError(model.ErrValidation, "INVALID_USER_ID", "Invalid user_id query parameter")
			}
			filter.UserID = &uid
		}
	}

	if raw := strings.TrimSpace(c.Query("room_id")); raw != "" {
		rid, err := uuid.Parse(raw)
		if err != nil {
			return model.BookingFilter{}, model.NewAppError(model.ErrValidation, "INVALID_ROOM_ID", "Invalid room_id query parameter")
		}
		filter.RoomID = &rid
	}

	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		st := model.BookingStatus(raw)
		if !st.IsValid() {
			return model.BookingFilter{}, model.NewAppError(model.ErrValidation, "INVALID_STATUS", "Invalid booking status filter")
		}
		filter.Status = &st
	}

	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return model.BookingFilter{}, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "from must be valid RFC3339")
		}
		u := t.UTC()
		filter.From = &u
	}

	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return model.BookingFilter{}, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "to must be valid RFC3339")
		}
		u := t.UTC()
		filter.To = &u
	}

	return filter, nil
}

func bindOptionalJSON(c *gin.Context, dst any) error {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return nil
	}
	err := c.ShouldBindJSON(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
