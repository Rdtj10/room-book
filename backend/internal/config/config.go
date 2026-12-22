package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds validated runtime configuration loaded from environment variables.
type Config struct {
	AppEnv                    string
	Port                      string
	DatabaseURL               string
	JWTSecret                 string
	JWTExpiresIn              time.Duration
	CORSAllowedOrigins        []string
	SeedData                  bool
	CheckinEarlyMinutes       int
	AutoReleaseGraceMinutes   int
	ReminderLeadMinutes       int
	WorkerPollInterval        time.Duration
	MinBookingDurationMinutes int
	MaxBookingDurationMinutes int
	MaxBookingAdvanceDays     int
	BusinessDayStartHour      int
	BusinessDayEndHour        int
}

// Load reads configuration from environment variables and validates invariants.
func Load() (Config, error) {
	cfg := Config{
		AppEnv:                    getEnvOrDefault("APP_ENV", "development"),
		Port:                      getEnvOrDefault("PORT", "8080"),
		DatabaseURL:               strings.TrimSpace(os.Getenv("DATABASE_URL")),
		JWTSecret:                 os.Getenv("JWT_SECRET"),
		CORSAllowedOrigins:        splitCSV(getEnvOrDefault("CORS_ALLOWED_ORIGINS", "http://localhost:3000")),
		SeedData:                  getBoolEnv("SEED_DATA", false),
		CheckinEarlyMinutes:       getIntEnv("CHECKIN_EARLY_MINUTES", 15),
		AutoReleaseGraceMinutes:   getIntEnv("AUTO_RELEASE_GRACE_MINUTES", 10),
		ReminderLeadMinutes:       getIntEnv("REMINDER_LEAD_MINUTES", 30),
		MinBookingDurationMinutes: getIntEnv("MIN_BOOKING_DURATION_MINUTES", 15),
		MaxBookingDurationMinutes: getIntEnv("MAX_BOOKING_DURATION_MINUTES", 720),
		MaxBookingAdvanceDays:     getIntEnv("MAX_BOOKING_ADVANCE_DAYS", 180),
		BusinessDayStartHour:      getIntEnv("BUSINESS_DAY_START_HOUR", 8),
		BusinessDayEndHour:        getIntEnv("BUSINESS_DAY_END_HOUR", 18),
	}

	var err error
	cfg.JWTExpiresIn, err = getDurationEnv("JWT_EXPIRES_IN", 24*time.Hour)
	if err != nil {
		return Config{}, fmt.Errorf("invalid JWT_EXPIRES_IN: %w", err)
	}

	cfg.WorkerPollInterval, err = getDurationEnv("WORKER_POLL_INTERVAL", 30*time.Second)
	if err != nil {
		return Config{}, fmt.Errorf("invalid WORKER_POLL_INTERVAL: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// Validate checks required fields and domain configuration bounds.
func (c Config) Validate() error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	if len(c.JWTSecret) < 32 {
		return fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}
	if c.JWTExpiresIn <= 0 {
		return fmt.Errorf("JWT_EXPIRES_IN must be positive")
	}
	if c.CheckinEarlyMinutes < 0 {
		return fmt.Errorf("CHECKIN_EARLY_MINUTES cannot be negative")
	}
	if c.AutoReleaseGraceMinutes <= 0 {
		return fmt.Errorf("AUTO_RELEASE_GRACE_MINUTES must be positive")
	}
	if c.ReminderLeadMinutes <= 0 {
		return fmt.Errorf("REMINDER_LEAD_MINUTES must be positive")
	}
	if c.WorkerPollInterval <= 0 {
		return fmt.Errorf("WORKER_POLL_INTERVAL must be positive")
	}
	if c.MinBookingDurationMinutes <= 0 {
		return fmt.Errorf("MIN_BOOKING_DURATION_MINUTES must be positive")
	}
	if c.MaxBookingDurationMinutes < c.MinBookingDurationMinutes {
		return fmt.Errorf("MAX_BOOKING_DURATION_MINUTES must be >= MIN_BOOKING_DURATION_MINUTES")
	}
	if c.MaxBookingAdvanceDays <= 0 {
		return fmt.Errorf("MAX_BOOKING_ADVANCE_DAYS must be positive")
	}
	if c.BusinessDayStartHour < 0 || c.BusinessDayStartHour > 23 {
		return fmt.Errorf("BUSINESS_DAY_START_HOUR must be between 0 and 23")
	}
	if c.BusinessDayEndHour <= c.BusinessDayStartHour || c.BusinessDayEndHour > 24 {
		return fmt.Errorf("BUSINESS_DAY_END_HOUR must be > BUSINESS_DAY_START_HOUR and <= 24")
	}
	return nil
}

func getEnvOrDefault(key, fallback string) string {
	if val := strings.TrimSpace(os.Getenv(key)); val != "" {
		return val
	}
	return fallback
}

func getIntEnv(key string, fallback int) int {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(val)
	if err != nil {
		return -1 // Caught by Validate()
	}
	return parsed
}

func getBoolEnv(key string, fallback bool) bool {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(val)
	if err != nil {
		return fallback
	}
	return parsed
}

func getDurationEnv(key string, fallback time.Duration) (time.Duration, error) {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback, nil
	}
	return time.ParseDuration(val)
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
