// Package config reads DockGate settings from the environment.
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	Listen      string        // address to bind, e.g. ":8080"
	DataDir     string        // SQLite database and managed compose files
	PublicURL   string        // external base URL used in invite links
	AdminToken  string        // optional fixed admin token (otherwise generated and stored hashed)
	ComposeBin  string        // docker CLI used for `docker compose`
	InviteTTL   time.Duration // default validity of invite links
	ExecTimeout time.Duration // hard cap for container exec
	LogLevel    string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Load() Config {
	c := Config{
		Listen:     env("DOCKGATE_LISTEN", ":8080"),
		DataDir:    env("DOCKGATE_DATA_DIR", "./data"),
		PublicURL:  env("DOCKGATE_PUBLIC_URL", "http://localhost:8080"),
		AdminToken: os.Getenv("DOCKGATE_ADMIN_TOKEN"),
		ComposeBin: env("DOCKGATE_DOCKER_BIN", "docker"),
		LogLevel:   env("DOCKGATE_LOG_LEVEL", "info"),
	}
	if n, err := strconv.Atoi(env("DOCKGATE_INVITE_TTL_SECONDS", "600")); err == nil {
		c.InviteTTL = time.Duration(n) * time.Second
	}
	if n, err := strconv.Atoi(env("DOCKGATE_EXEC_TIMEOUT_MAX_SECONDS", "300")); err == nil {
		c.ExecTimeout = time.Duration(n) * time.Second
	}
	c.DataDir, _ = filepath.Abs(c.DataDir)
	return c
}
