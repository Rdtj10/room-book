package config

import (
	"testing"
	"time"
)

func TestConfigValidate(t *testing.T) {
	valid := Config{
		AppEnv:                    "test",
		Port:                      "8080",
		DatabaseURL:               "postgres://postgres:secret@localhost:5432/db?sslmode=disable",
		JWTSecret:                 "0123456789abcdef0123456789abcdef",
		JWTExpiresIn:              24 * time.Hour,
		CheckinEarlyMinutes:       15,
		AutoReleaseGraceMinutes:   10,
		ReminderLeadMinutes:       30,
		WorkerPollInterval:        30 * time.Second,
		MinBookingDurationMinutes: 15,
		MaxBookingDurationMinutes: 720,
		MaxBookingAdvanceDays:     180,
		BusinessDayStartHour:      8,
		BusinessDayEndHour:        18,
	}

	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"missing database url", func(c *Config) { c.DatabaseURL = "" }},
		{"short jwt secret", func(c *Config) { c.JWTSecret = "short" }},
		{"negative checkin early", func(c *Config) { c.CheckinEarlyMinutes = -1 }},
		{"zero grace period", func(c *Config) { c.AutoReleaseGraceMinutes = 0 }},
		{"max duration < min duration", func(c *Config) { c.MaxBookingDurationMinutes = 10 }},
		{"business end <= start", func(c *Config) { c.BusinessDayEndHour = 8 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
