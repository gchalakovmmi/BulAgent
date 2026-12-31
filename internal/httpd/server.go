// Package httpd wires the net/http server: routes, middleware, handlers.
package httpd

import (
	"database/sql"
	"net/http"
	"time"

	"github.com/gchalakovmmi/BulAgent/internal/auth"
	"github.com/gchalakovmmi/BulAgent/internal/config"
	"github.com/gchalakovmmi/BulAgent/internal/db/repos"
	"github.com/gchalakovmmi/BulAgent/internal/executor"
)

type Server struct {
	cfg       *config.Config
	db        *sql.DB
	store     *repos.Store
	backend   executor.ExecutorBackend
	auth      *auth.Service
	limiter   *auth.LoginLimiter
	idleMin   int
	staticDir string
	mux       *http.ServeMux
}

type Options struct {
	Cfg       *config.Config
	DB        *sql.DB
	Store     *repos.Store
	Backend   executor.ExecutorBackend
	IdleMin   int
	StaticDir string
}

func NewServer(opts Options) *Server {
	s := &Server{
		cfg:       opts.Cfg,
		db:        opts.DB,
		store:     opts.Store,
		backend:   opts.Backend,
		auth:      auth.NewService(opts.Store, opts.Cfg.SessionTTL),
		limiter:   auth.NewLoginLimiter(),
		idleMin:   opts.IdleMin,
		staticDir: opts.StaticDir,
		mux:       http.NewServeMux(),
	}
	s.routes()
	auth.SetSecureCookies(opts.Cfg.SecureCookies)
	return s
}

func (s *Server) Handler() http.Handler {
	return securityHeaders(recovery(logging(s.mux)))
}

func (s *Server) httpServer(addr string) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      s.Handler(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 0, // SSE streams are long-lived
		IdleTimeout:  120 * time.Second,
	}
}
