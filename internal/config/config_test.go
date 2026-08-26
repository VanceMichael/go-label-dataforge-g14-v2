package config

import (
	"testing"
	"time"
)

func TestLoadUsesOperationalDefaults(t *testing.T) {
	for _, key := range []string{"DATAFORGE_ADDR", "DATAFORGE_DB_PATH", "DATAFORGE_SESSION_TTL", "DATAFORGE_WORKER_POLL", "DATAFORGE_WORKER_LEASE", "DATAFORGE_WORKER_MAX_ATTEMPTS", "DATAFORGE_BOOTSTRAP_STEWARD_EMAIL", "DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD"} {
		t.Setenv(key, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.Address != ":8080" || cfg.DatabasePath != "./data/dataforge.db" {
		t.Fatalf("default endpoint config: %+v", cfg)
	}
	if cfg.SessionTTL != 8*time.Hour || cfg.WorkerPoll != 500*time.Millisecond || cfg.WorkerLease != 30*time.Second {
		t.Fatalf("default durations: %+v", cfg)
	}
	if cfg.WorkerMaxAttempts != 5 || cfg.BootstrapEmail != "" || cfg.BootstrapPassword != "" {
		t.Fatalf("default worker/bootstrap config: %+v", cfg)
	}
}

func TestLoadParsesPositiveDurationsAndWorkerAttempts(t *testing.T) {
	t.Setenv("DATAFORGE_ADDR", "127.0.0.1:9090")
	t.Setenv("DATAFORGE_DB_PATH", "/tmp/dataforge-test.db")
	t.Setenv("DATAFORGE_SESSION_TTL", "45m")
	t.Setenv("DATAFORGE_WORKER_POLL", "250ms")
	t.Setenv("DATAFORGE_WORKER_LEASE", "90s")
	t.Setenv("DATAFORGE_WORKER_MAX_ATTEMPTS", "9")
	t.Setenv("DATAFORGE_BOOTSTRAP_STEWARD_EMAIL", "admin@test")
	t.Setenv("DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD", "safe-password")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load custom: %v", err)
	}
	if cfg.Address != "127.0.0.1:9090" || cfg.DatabasePath != "/tmp/dataforge-test.db" || cfg.WorkerMaxAttempts != 9 {
		t.Fatalf("custom scalar config: %+v", cfg)
	}
	if cfg.SessionTTL != 45*time.Minute || cfg.WorkerPoll != 250*time.Millisecond || cfg.WorkerLease != 90*time.Second {
		t.Fatalf("custom duration config: %+v", cfg)
	}
}

func TestLoadRejectsMalformedAndUnsafeConfiguration(t *testing.T) {
	base := map[string]string{"DATAFORGE_ADDR": ":8080", "DATAFORGE_DB_PATH": "/tmp/db", "DATAFORGE_BOOTSTRAP_STEWARD_EMAIL": "a@test", "DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD": "long-password"}
	for key, value := range base {
		t.Setenv(key, value)
	}
	cases := []struct{ name, key, value string }{{"bad ttl", "DATAFORGE_SESSION_TTL", "yesterday"}, {"zero poll", "DATAFORGE_WORKER_POLL", "0s"}, {"negative lease", "DATAFORGE_WORKER_LEASE", "-1s"}, {"bad attempts", "DATAFORGE_WORKER_MAX_ATTEMPTS", "abc"}, {"zero attempts", "DATAFORGE_WORKER_MAX_ATTEMPTS", "0"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil {
				t.Fatalf("configuration %s was accepted", tc.value)
			}
		})
	}
	for _, key := range []string{"DATAFORGE_ADDR", "DATAFORGE_DB_PATH", "DATAFORGE_BOOTSTRAP_STEWARD_EMAIL", "DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD"} {
		t.Setenv(key, "")
	}
	if _, err := Load(); err != nil {
		t.Fatalf("empty optional environment should fall back: %v", err)
	}
	t.Setenv("DATAFORGE_BOOTSTRAP_STEWARD_EMAIL", "admin@example.test")
	t.Setenv("DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("partial bootstrap credentials were accepted")
	}
	t.Setenv("DATAFORGE_BOOTSTRAP_STEWARD_PASSWORD", "short")
	if _, err := Load(); err == nil {
		t.Fatal("weak bootstrap password was accepted")
	}
}
