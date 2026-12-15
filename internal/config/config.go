// Package config resolves the daemon configuration from the environment.
package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr             string
	DataDir          string
	WebDir           string
	OpencodeURL      string
	OpencodePassword string
	OpencodePort     int
	OpencodeBinary   string
	DefaultModel     string
	JevStrongModel   string
	JevEconomicModel string
	StepTimeout      int // seconds
	AuthUser         string
	AuthPassword     string
}

func Load() Config {
	return Config{
		Addr:             env("NEXUS_ADDR", "127.0.0.1:8080"),
		DataDir:          env("NEXUS_DATA_DIR", "./data"),
		WebDir:           env("NEXUS_WEB_DIR", "./web/dist"),
		OpencodeURL:      env("NEXUS_OPENCODE_URL", ""),
		OpencodePassword: env("NEXUS_OPENCODE_PASSWORD", ""),
		OpencodePort:     envInt("NEXUS_OPENCODE_PORT", 4098),
		OpencodeBinary:   env("NEXUS_OPENCODE_BIN", "opencode"),
		DefaultModel:     env("NEXUS_DEFAULT_MODEL", ""),
		JevStrongModel:   env("NEXUS_JEV_STRONG_MODEL", ""),
		JevEconomicModel: env("NEXUS_JEV_ECONOMIC_MODEL", ""),
		StepTimeout:      envInt("NEXUS_STEP_TIMEOUT", 1800),
		AuthUser:         env("NEXUS_AUTH_USER", "nexus"),
		AuthPassword:     env("NEXUS_AUTH_PASSWORD", ""),
	}
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func envInt(key string, fallback int) int {
	v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}
