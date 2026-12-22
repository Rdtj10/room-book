package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"backend/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

const authUserContextKey = "auth_user"

func SetAuthUser(c *gin.Context, user model.AuthUser) {
	c.Set(authUserContextKey, user)
}

func GetAuthUser(c *gin.Context) (model.AuthUser, bool) {
	val, exists := c.Get(authUserContextKey)
	if !exists {
		return model.AuthUser{}, false
	}
	user, ok := val.(model.AuthUser)
	return user, ok
}

func RespondData(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"data": data})
}

func RespondList(c *gin.Context, status int, data any, meta model.PageMeta) {
	c.JSON(status, gin.H{
		"data": data,
		"meta": meta,
	})
}

func RespondBindError(c *gin.Context, err error) {
	var valErrs validator.ValidationErrors
	if errors.As(err, &valErrs) {
		fields := make(map[string]string, len(valErrs))
		for _, fe := range valErrs {
			fields[fe.Field()] = fmtValidationTag(fe)
		}
		c.JSON(http.StatusBadRequest, gin.H{
			"error": apiErrorBody{
				Code:    "VALIDATION_ERROR",
				Message: "Request validation failed",
				Details: fields,
			},
		})
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{
		"error": apiErrorBody{
			Code:    "BAD_REQUEST",
			Message: "Malformed request payload or parameters",
		},
	})
}

func RespondError(c *gin.Context, err error) {
	var appErr *model.AppError
	if errors.As(err, &appErr) {
		status := statusForSentinel(appErr.Err)
		c.JSON(status, gin.H{
			"error": apiErrorBody{
				Code:    appErr.Code,
				Message: appErr.Message,
				Details: appErr.Details,
			},
		})
		return
	}

	switch {
	case errors.Is(err, model.ErrValidation):
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"error": apiErrorBody{Code: "VALIDATION_ERROR", Message: err.Error()},
		})
	case errors.Is(err, model.ErrUnauthorized):
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": apiErrorBody{Code: "UNAUTHORIZED", Message: "Authentication required"},
		})
	case errors.Is(err, model.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{
			"error": apiErrorBody{Code: "FORBIDDEN", Message: "Access denied"},
		})
	case errors.Is(err, model.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{
			"error": apiErrorBody{Code: "NOT_FOUND", Message: "Resource not found"},
		})
	case errors.Is(err, model.ErrConflict), errors.Is(err, model.ErrRoomUnavailable):
		c.JSON(http.StatusConflict, gin.H{
			"error": apiErrorBody{Code: "CONFLICT", Message: err.Error()},
		})
	default:
		slog.Error("unhandled internal error", "error", err, "path", c.FullPath(), "request_id", c.GetString("request_id"))
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": apiErrorBody{
				Code:    "INTERNAL_ERROR",
				Message: "An unexpected internal error occurred",
			},
		})
	}
}

func statusForSentinel(err error) int {
	switch {
	case errors.Is(err, model.ErrValidation):
		return http.StatusUnprocessableEntity
	case errors.Is(err, model.ErrUnauthorized):
		return http.StatusUnauthorized
	case errors.Is(err, model.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, model.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, model.ErrConflict), errors.Is(err, model.ErrRoomUnavailable):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func fmtValidationTag(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email address"
	case "min":
		return "must be at least " + fe.Param()
	case "max":
		return "must be at most " + fe.Param()
	case "oneof":
		return "must be one of: " + fe.Param()
	default:
		return "is invalid"
	}
}
