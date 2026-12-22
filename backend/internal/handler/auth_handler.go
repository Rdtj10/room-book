package handler

import (
	"net/http"

	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
)

type AuthHandler struct {
	authSvc *service.AuthService
}

func NewAuthHandler(authSvc *service.AuthService) *AuthHandler {
	return &AuthHandler{authSvc: authSvc}
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req model.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	resp, err := h.authSvc.Register(c.Request.Context(), req)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondData(c, http.StatusCreated, resp)
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req model.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondBindError(c, err)
		return
	}

	resp, err := h.authSvc.Login(c.Request.Context(), req)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondData(c, http.StatusOK, resp)
}

func (h *AuthHandler) Me(c *gin.Context) {
	authUser, ok := GetAuthUser(c)
	if !ok {
		RespondError(c, model.NewAppError(model.ErrUnauthorized, "UNAUTHORIZED", "Authentication required"))
		return
	}
	RespondData(c, http.StatusOK, gin.H{
		"id":        authUser.ID,
		"email":     authUser.Email,
		"full_name": authUser.FullName,
		"role":      authUser.Role,
		"is_active": authUser.IsActive,
	})
}
