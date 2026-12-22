package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/handler"
	"backend/internal/repository"
	"backend/internal/routes"
	"backend/internal/service"
	"backend/internal/worker"
	"github.com/gin-gonic/gin"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration error", "error", err)
		os.Exit(1)
	}

	if cfg.AppEnv == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := database.RunMigrations(ctx, pool); err != nil {
		slog.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}
	slog.Info("database migrations applied")

	if cfg.SeedData {
		if err := database.Seed(ctx, pool); err != nil {
			slog.Error("failed to seed database", "error", err)
			os.Exit(1)
		}
		slog.Info("database seed verified")
	}

	userRepo := repository.NewUserRepository()
	roomRepo := repository.NewRoomRepository()
	bookingRepo := repository.NewBookingRepository()
	notificationRepo := repository.NewNotificationRepository()

	authSvc := service.NewAuthService(pool, userRepo, cfg.JWTSecret, cfg.JWTExpiresIn)
	roomSvc := service.NewRoomService(pool, roomRepo, bookingRepo, cfg.MinBookingDurationMinutes, cfg.MaxBookingDurationMinutes)
	bookingSvc := service.NewBookingService(pool, bookingRepo, roomRepo, notificationRepo, service.BookingServiceConfig{
		CheckinEarlyMinutes:       cfg.CheckinEarlyMinutes,
		AutoReleaseGraceMinutes: cfg.AutoReleaseGraceMinutes,
		ReminderLeadMinutes:       cfg.ReminderLeadMinutes,
		MinBookingDurationMinutes: cfg.MinBookingDurationMinutes,
		MaxBookingDurationMinutes: cfg.MaxBookingDurationMinutes,
		MaxBookingAdvanceDays:     cfg.MaxBookingAdvanceDays,
		BusinessDayStartHour:      cfg.BusinessDayStartHour,
		BusinessDayEndHour:        cfg.BusinessDayEndHour,
	})
	notificationSvc := service.NewNotificationService(pool, notificationRepo)

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	routes.Register(router, authSvc, cfg.CORSAllowedOrigins, routes.Handlers{
		Health:       handler.NewHealthHandler(pool),
		Auth:         handler.NewAuthHandler(authSvc),
		Room:         handler.NewRoomHandler(roomSvc),
		Booking:      handler.NewBookingHandler(bookingSvc),
		Notification: handler.NewNotificationHandler(notificationSvc),
		Admin:        handler.NewAdminHandler(bookingSvc),
	})

	scheduler := worker.NewScheduler(bookingSvc, cfg.WorkerPollInterval)
	go scheduler.Run(ctx)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		slog.Info("server listening", "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down gracefully")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("server forced to shutdown", "error", err)
	}
}
