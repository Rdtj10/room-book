package routes

import (
	"backend/internal/handler"
	"backend/internal/middleware"
	"backend/internal/model"
	"backend/internal/service"
	"github.com/gin-gonic/gin"
)

type Handlers struct {
	Health       *handler.HealthHandler
	Auth         *handler.AuthHandler
	Room         *handler.RoomHandler
	Booking      *handler.BookingHandler
	Notification *handler.NotificationHandler
	Admin        *handler.AdminHandler
}

func Register(router *gin.Engine, authSvc *service.AuthService, corsOrigins []string, h Handlers) {
	router.Use(middleware.RequestID())
	router.Use(middleware.CORS(corsOrigins))

	router.GET("/health", h.Health.Health)
	router.GET("/ready", h.Health.Ready)

	v1 := router.Group("/api/v1")
	{
		auth := v1.Group("/auth")
		{
			auth.POST("/register", h.Auth.Register)
			auth.POST("/login", h.Auth.Login)
		}

		authed := v1.Group("")
		authed.Use(middleware.AuthRequired(authSvc))
		{
			authed.GET("/auth/me", h.Auth.Me)

			authed.GET("/rooms", h.Room.ListRooms)
			authed.GET("/rooms/available", h.Room.SearchAvailable)
			authed.GET("/rooms/:id", h.Room.GetRoom)

			authed.POST("/bookings", h.Booking.CreateBooking)
			authed.POST("/bookings/recurring", h.Booking.CreateRecurringBookings)
			authed.GET("/bookings", h.Booking.ListMyBookings)
			authed.GET("/bookings/history", h.Booking.ListMyHistory)
			authed.GET("/bookings/:id", h.Booking.GetBooking)
			authed.GET("/bookings/:id/events", h.Booking.GetBookingEvents)
			authed.PATCH("/bookings/:id", h.Booking.UpdateBooking)
			authed.POST("/bookings/:id/cancel", h.Booking.CancelBooking)
			authed.POST("/bookings/:id/check-in", h.Booking.CheckIn)
			authed.POST("/booking-series/:id/cancel", h.Booking.CancelSeries)

			authed.GET("/notifications", h.Notification.List)
			authed.PATCH("/notifications/:id/read", h.Notification.MarkRead)
			authed.POST("/notifications/read-all", h.Notification.MarkAllRead)

			admin := authed.Group("/admin")
			admin.Use(middleware.RequireRole(model.RoleAdmin))
			{
				admin.GET("/rooms", h.Room.AdminListRooms)
				admin.POST("/rooms", h.Room.CreateRoom)
				admin.PATCH("/rooms/:id", h.Room.UpdateRoom)
				admin.DELETE("/rooms/:id", h.Room.DeactivateRoom)
				admin.GET("/bookings", h.Admin.ListAllBookings)
				admin.GET("/activity", h.Admin.ListActivity)
				admin.GET("/analytics/utilization", h.Admin.RoomUtilization)
			}
		}
	}
}
