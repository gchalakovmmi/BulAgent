package httpd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gchalakovmmi/BulAgent/internal/config"
	"github.com/gchalakovmmi/BulAgent/internal/db"
	"github.com/gchalakovmmi/BulAgent/internal/db/repos"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
)

func TestStaticServing(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.css"), []byte("body{}"), 0o644)
	os.MkdirAll(filepath.Join(dir, "vendor"), 0o755)
	os.WriteFile(filepath.Join(dir, "vendor", "htmx.min.js"), []byte("//htmx"), 0o644)

	d, err := db.OpenTemp()
	if err != nil {
		t.Skipf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	cfg, err := config.Load()
	if err != nil {
		t.Skipf("config: %v", err)
	}
	cfg.SecureCookies = false

	srv := NewServer(Options{
		Cfg:       cfg,
		DB:        d,
		Store:     repos.New(d),
		Backend:   executor.NewMockBackend(),
		IdleMin:   30,
		StaticDir: dir,
	})

	for _, path := range []string{"/static/app.css", "/static/vendor/htmx.min.js"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d (want 200) body=%q", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/missing.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/static/missing.css: %d (want 404)", rec.Code)
	}
}
