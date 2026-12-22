package handler

import (
	"net/http"
	"strconv"

	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type NotificationHandler struct {
	notificationSvc *service.NotificationService
}

func NewNotificationHandler(notificationSvc *service.NotificationService) *NotificationHandler {
	return &NotificationHandler{notificationSvc: notificationSvc}
}

func (h *NotificationHandler) List(c *gin.Context) {
	authUser, _ := GetAuthUser(c)
	unreadOnly, _ := strconv.ParseBool(c.Query("unread"))
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))

	filter := model.NotificationFilter{
		UserID:     authUser.ID,
		UnreadOnly: unreadOnly,
		Pagination: model.NormalizePagination(page, limit),
	}

	items, total, unreadCount, err := h.notificationSvc.List(c.Request.Context(), filter)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondList(c, http.StatusOK, items, model.PageMeta{
		Page:        filter.Pagination.Page,
		Limit:       filter.Pagination.Limit,
		Total:       total,
		UnreadCount: &unreadCount,
	})
}

func (h *NotificationHandler) MarkRead(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		RespondError(c, model.NewAppError(model.ErrValidation, "INVALID_ID", "Invalid notification ID"))
		return
	}

	authUser, _ := GetAuthUser(c)
	updated, err := h.notificationSvc.MarkRead(c.Request.Context(), id, authUser.ID)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, updated)
}

func (h *NotificationHandler) MarkAllRead(c *gin.Context) {
	authUser, _ := GetAuthUser(c)
	count, err := h.notificationSvc.MarkAllRead(c.Request.Context(), authUser.ID)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondData(c, http.StatusOK, gin.H{"marked_read": count})
}
