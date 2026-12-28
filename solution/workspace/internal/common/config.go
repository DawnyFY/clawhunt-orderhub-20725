package common

import (
	"os"
	"strconv"
	"time"
)

func EnvString(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func EnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func UpstreamTimeout(defaultMS int) time.Duration {
	return time.Duration(EnvInt("UPSTREAM_TIMEOUT_MS", defaultMS)) * time.Millisecond
}
