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

type RoomHandler struct {
	roomSvc *service.RoomService
}

func NewRoomHandler(roomSvc *service.RoomService) *RoomHandler {
	return &RoomHandler{roomSvc: roomSvc}
}

func (h *RoomHandler) ListRooms(c *gin.Context) {
	filter := parseRoomFilter(c, false)
	rooms, total, err := h.roomSvc.ListRooms(c.Request.Context(), filter, false)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondList(c, http.StatusOK, rooms, model.PageMeta{
		Page:  filter.Pagination.Page,
		Limit: filter.Pagination.Limit,
		Total: total,
	})
}

func (h *RoomHandler) AdminListRooms(c *gin.Context) {
	filter := parseRoomFilter(c, true)
	if filter.Status != nil && !filter.Status.IsValid() {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ROOM_STATUS", "Invalid room status filter"))
		return
	}
	rooms, total, err := h.roomSvc.ListRooms(c.Request.Context(), filter, true)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondList(c, http.StatusOK, rooms, model.PageMeta{
		Page:  filter.Pagination.Page,
		Limit: filter.Pagination.Limit,
		Total: total,
	})
}

func (h *RoomHandler) GetRoom(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid room ID"))
		return
	}

	authUser, _ := GetAuthUser(c)
	room, err := h.roomSvc.GetRoom(c.Request.Context(), id, authUser.Role == model.RoleAdmin)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, room)
}

func (h *RoomHandler) SearchAvailable(c *gin.Context) {
	startStr := strings.TrimSpace(c.Query("start_time"))
	endStr := strings.TrimSpace(c.Query("end_time"))
	if startStr == "" || endStr == "" {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_RANGE", "start_time and end_time query parameters are required (RFC3339)"))
		return
	}

	startTime, err := time.Parse(time.RFC3339, startStr)
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "start_time must be valid RFC3339"))
		return
	}
	endTime, err := time.Parse(time.RFC3339, endStr)
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_TIME_FORMAT", "end_time must be valid RFC3339"))
		return
	}

	minCap, _ := strconv.Atoi(c.Query("min_capacity"))
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))

	search := model.AvailableRoomSearch{
		StartTime:   startTime.UTC(),
		EndTime:     endTime.UTC(),
		MinCapacity: minCap,
		Location:    c.Query("location"),
		Amenities:   parseAmenitiesQuery(c),
		Pagination:  model.NormalizePagination(page, limit),
	}

	rooms, total, err := h.roomSvc.SearchAvailableRooms(c.Request.Context(), search)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondList(c, http.StatusOK, rooms, model.PageMeta{
		Page:  search.Pagination.Page,
		Limit: search.Pagination.Limit,
		Total: total,
	})
}

func (h *RoomHandler) CreateRoom(c *gin.Context) {
	var req model.CreateRoomRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	room, err := h.roomSvc.CreateRoom(c.Request.Context(), req)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusCreated, room)
}

func (h *RoomHandler) UpdateRoom(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid room ID"))
		return
	}

	var req model.UpdateRoomRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	if qCancel := strings.TrimSpace(c.Query("cancel_existing")); qCancel != "" {
		if parsed, err := strconv.ParseBool(qCancel); err == nil && parsed {
			req.CancelExisting = true
		}
	}

	authUser, _ := GetAuthUser(c)
	room, cancelled, err := h.roomSvc.UpdateRoom(c.Request.Context(), authUser.ID, id, req)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondData(c, http.StatusOK, gin.H{
		"room":               room,
		"cancelled_bookings": cancelled,
	})
}

func (h *RoomHandler) DeactivateRoom(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid room ID"))
		return
	}

	cancelExisting, _ := strconv.ParseBool(c.Query("cancel_existing"))
	authUser, _ := GetAuthUser(c)
	room, cancelled, err := h.roomSvc.DeactivateRoom(c.Request.Context(), authUser.ID, id, cancelExisting)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondData(c, http.StatusOK, gin.H{
		"room":               room,
		"cancelled_bookings": cancelled,
	})
}

func parseRoomFilter(c *gin.Context, allowStatus bool) model.RoomFilter {
	minCap, _ := strconv.Atoi(c.Query("min_capacity"))
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))

	var statusPtr *model.RoomStatus
	if allowStatus {
		if raw := strings.TrimSpace(c.Query("status")); raw != "" {
			st := model.RoomStatus(raw)
			statusPtr = &st
		}
	}

	return model.RoomFilter{
		Status:      statusPtr,
		MinCapacity: minCap,
		Location:    c.Query("location"),
		Amenities:   parseAmenitiesQuery(c),
		Query:       c.Query("q"),
		Pagination:  model.NormalizePagination(page, limit),
	}
}

func parseAmenitiesQuery(c *gin.Context) []string {
	var out []string
	if raw := c.Query("amenities"); raw != "" {
		out = append(out, strings.Split(raw, ",")...)
	}
	if single := c.QueryArray("amenity"); len(single) > 0 {
		out = append(out, single...)
	}
	return out
}
