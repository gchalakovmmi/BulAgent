// Package config parses and validates environment-based configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port            string
	DataDir         string
	SharedDir       string
	DBPath          string
	ExecutorBackend string // docker | local | mock ("" = auto)
	PiBin           string
	SessionTTL      time.Duration
	SecureCookies   bool
	IdleTimeout     time.Duration
}

// Load reads environment variables, applies defaults and validates.
func Load() (*Config, error) {
	c := &Config{
		Port:            getenv("PORT", "8080"),
		DataDir:         getenv("DATA_DIR", "data"),
		SharedDir:       getenv("SHARED_DIR", ""),
		DBPath:          getenv("DB_PATH", ""),
		ExecutorBackend: strings.ToLower(getenv("EXECUTOR_BACKEND", "")),
		PiBin:           getenv("PI_BIN", "pi"),
		SessionTTL:      30 * 24 * time.Hour,
		SecureCookies:   getenvBool("SECURE_COOKIES", true),
		IdleTimeout:     time.Duration(getenvInt("IDLE_TIMEOUT_MINUTES", 30)) * time.Minute,
	}
	// Docker bind mounts require absolute host paths; resolve everything
	// relative to the working directory.
	if abs, err := filepath.Abs(c.DataDir); err == nil {
		c.DataDir = abs
	}
	if c.SharedDir == "" {
		c.SharedDir = filepath.Join(c.DataDir, "shared")
	}
	if c.DBPath == "" {
		c.DBPath = filepath.Join(c.DataDir, "bulagent.db")
	} else if abs, err := filepath.Abs(c.DBPath); err == nil {
		c.DBPath = abs
	}
	if abs, err := filepath.Abs(c.SharedDir); err == nil {
		c.SharedDir = abs
	}
	switch c.ExecutorBackend {
	case "", "docker", "local", "mock":
	default:
		return nil, fmt.Errorf("invalid EXECUTOR_BACKEND %q (docker|local|mock)", c.ExecutorBackend)
	}
	if c.IdleTimeout <= 0 {
		return nil, fmt.Errorf("IDLE_TIMEOUT_MINUTES must be > 0")
	}
	if err := c.EnsureDirs(); err != nil {
		return nil, err
	}
	return c, nil
}

// SharedPaths returns the host paths of the shared volumes (§10).
func (c *Config) SharedPaths() map[string]string {
	return map[string]string{
		"pi":        filepath.Join(c.SharedDir, "pi"),
		"agents":    filepath.Join(c.SharedDir, "agents"),
		"cache":     filepath.Join(c.SharedDir, "cache"),
		"gitconfig": filepath.Join(c.SharedDir, "gitconfig"),
	}
}

// EnsureDirs creates the data and shared directories with private perms.
func (c *Config) EnsureDirs() error {
	dirs := []string{c.DataDir, filepath.Dir(c.DBPath), c.SharedDir}
	for _, p := range c.SharedPaths() {
		if p != c.SharedPaths()["gitconfig"] { // gitconfig is a file, not a dir
			dirs = append(dirs, p)
		}
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create dir %s: %w", d, err)
		}
	}
	gc := c.SharedPaths()["gitconfig"]
	if _, err := os.Stat(gc); os.IsNotExist(err) {
		if err := os.WriteFile(gc, []byte(""), 0o600); err != nil {
			return fmt.Errorf("create gitconfig: %w", err)
		}
	}
	return nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func getenvInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getenvBool(k string, def bool) bool {
	if v := os.Getenv(k); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}
