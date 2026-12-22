package middleware

import (
	"strings"

	"backend/internal/handler"
	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
)

// AuthRequired validates the Bearer JWT and loads the active user from the database.
func AuthRequired(authSvc *service.AuthService) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if header == "" {
			handler.RespondError(c, model.NewAppError(model.ErrUnauthorized, "MISSING_TOKEN", "Authorization header is required"))
			c.Abort()
			return
		}

		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			handler.RespondError(c, model.NewAppError(model.ErrUnauthorized, "INVALID_AUTH_HEADER", "Authorization header must use Bearer scheme"))
			c.Abort()
			return
		}

		userID, _, err := authSvc.ParseToken(strings.TrimSpace(parts[1]))
		if err != nil {
			handler.RespondError(c, err)
			c.Abort()
			return
		}

		user, err := authSvc.GetCurrentUser(c.Request.Context(), userID)
		if err != nil {
			handler.RespondError(c, err)
			c.Abort()
			return
		}

		handler.SetAuthUser(c, user)
		c.Next()
	}
}

// RequireRole ensures the authenticated user has the required role.
func RequireRole(role model.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := handler.GetAuthUser(c)
		if !ok {
			handler.RespondError(c, model.NewAppError(model.ErrUnauthorized, "UNAUTHORIZED", "Authentication required"))
			c.Abort()
			return
		}
		if user.Role != role {
			handler.RespondError(c, model.NewAppError(model.ErrForbidden, "FORBIDDEN", "Insufficient permissions for this resource"))
			c.Abort()
			return
		}
		c.Next()
	}
}
