package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Address           string
	DatabasePath      string
	SessionTTL        time.Duration
	WorkerPoll        time.Duration
	WorkerLease       time.Duration
	WorkerMaxAttempts int
	BootstrapEmail    string
	BootstrapPassword string
}

func Load() (Config, error) {
	cfg := Config{
		Address:           env("DATAFORGE_ADDR", ":8080"),
		DatabasePath:      env("DATAFORGE_DB_PATH", "./data/dataforge.db"),
		BootstrapEmail:    os.Getenv("DATAFORGE_BOOTSTRAP_STEWARD_EMAIL"),
		BootstrapPassword: os.Getenv("DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD"),
		WorkerMaxAttempts: 5,
	}
	var err error
	if cfg.SessionTTL, err = duration("DATAFORGE_SESSION_TTL", 8*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.WorkerPoll, err = duration("DATAFORGE_WORKER_POLL", 500*time.Millisecond); err != nil {
		return Config{}, err
	}
	if cfg.WorkerLease, err = duration("DATAFORGE_WORKER_LEASE", 30*time.Second); err != nil {
		return Config{}, err
	}
	if raw := os.Getenv("DATAFORGE_WORKER_MAX_ATTEMPTS"); raw != "" {
		cfg.WorkerMaxAttempts, err = strconv.Atoi(raw)
		if err != nil || cfg.WorkerMaxAttempts < 1 {
			return Config{}, fmt.Errorf("DATAFORGE_WORKER_MAX_ATTEMPTS must be positive")
		}
	}
	if cfg.Address == "" || cfg.DatabasePath == "" {
		return Config{}, errors.New("address and database path are required")
	}
	if (cfg.BootstrapEmail == "") != (cfg.BootstrapPassword == "") {
		return Config{}, errors.New("bootstrap steward email and password must be configured together")
	}
	if cfg.BootstrapPassword != "" && len(cfg.BootstrapPassword) < 12 {
		return Config{}, errors.New("bootstrap steward password must contain at least 12 characters")
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func duration(name string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return value, nil
}
