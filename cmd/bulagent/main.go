// Command bulagent is the gateway entrypoint: config, db, routes, listen.
package main

import (
	"database/sql"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/config"
	"github.com/gchalakovmmi/BulAgent/internal/db"
	"github.com/gchalakovmmi/BulAgent/internal/db/repos"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
	"github.com/gchalakovmmi/BulAgent/internal/httpd"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer database.Close()
	store := repos.New(database)

	backend := selectBackend(cfg)
	log.Printf("executor backend: %s", backend.Name())

	idleMin := cfg.IdleTimeout.Minutes()
	if v, err := idleMinutesFromDB(database); err == nil && v > 0 {
		idleMin = float64(v)
	}

	srv := httpd.NewServer(httpd.Options{
		Cfg:       cfg,
		DB:        database,
		Store:     store,
		Backend:   backend,
		IdleMin:   int(idleMin),
		StaticDir: staticDir(),
	})

	go idleCleanup(database, store, backend, time.Duration(idleMin)*time.Minute)

	addr := ":" + cfg.Port
	log.Printf("bulagent listening on %s", addr)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatalf("listen: %v", err)
	}
}

// selectBackend picks the executor backend: explicit EXECUTOR_BACKEND wins;
// otherwise auto-detect docker, fall back to local (mock when forced).
func selectBackend(cfg *config.Config) executor.ExecutorBackend {
	switch cfg.ExecutorBackend {
	case "mock":
		return executor.NewMockBackend()
	case "docker":
		b, err := executor.NewDockerBackend(getenvOr("AGENT_IMAGE", "bulagent-agent:latest"))
		if err != nil {
			log.Fatalf("docker backend: %v", err)
		}
		if net := getenvOr("DOCKER_NETWORK", ""); net != "" {
			b.SetNetwork(net)
		}
		return b
	case "local":
		return executor.NewLocalBackend(cfg.DataDir, cfg.SharedDir, cfg.PiBin)
	default:
		if executor.ProbeDocker() {
			log.Printf("docker detected — using docker backend")
			b, err := executor.NewDockerBackend(getenvOr("AGENT_IMAGE", "bulagent-agent:latest"))
			if err != nil {
				log.Printf("docker backend unavailable (%v) — falling back to local", err)
			} else {
				return b
			}
		}
		return executor.NewLocalBackend(cfg.DataDir, cfg.SharedDir, cfg.PiBin)
	}
}

// idleCleanup stops containers idle longer than the timeout, keeping workdir
// files (§9.2).
func idleCleanup(database *sql.DB, store *repos.Store, backend executor.ExecutorBackend, timeout time.Duration) {
	for {
		time.Sleep(time.Minute)
		idleBefore := time.Now().Add(-timeout)
		containers, err := store.IdleContainers(idleBefore)
		if err != nil {
			log.Printf("idle cleanup: %v", err)
			continue
		}
		for _, c := range containers {
			rt := executor.Container{ID: c.ID, Backend: c.Backend, BackendRef: c.BackendRef}
			if err := backend.StopContainer(rt.ID); err != nil {
				log.Printf("idle stop %s: %v", c.Name, err)
				continue
			}
			store.UpdateContainerStatus(c.UserID, c.ID, "stopped")
			log.Printf("idle cleanup stopped container %s", c.Name)
		}
	}
}

func idleMinutesFromDB(database *sql.DB) (int, error) {
	var n int
	err := database.QueryRow("SELECT idle_minutes FROM settings WHERE id = 1").Scan(&n)
	return n, err
}

// staticDir resolves the static asset directory relative to the executable,
// so the binary works regardless of the working directory (e.g. systemd).
func staticDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "web/static"
	}
	cand := filepath.Join(filepath.Dir(exe), "web/static")
	if fi, err := os.Stat(cand); err == nil && fi.IsDir() {
		return cand
	}
	return "web/static"
}

func getenvOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
