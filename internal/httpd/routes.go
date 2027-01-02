package httpd

import "net/http"

// routes registers all routes (§10/§11) on the Go 1.22+ stdlib mux.
func (s *Server) routes() {
	mux := s.mux

	// Static assets. StripPrefix is required: FileServer serves paths
	// relative to its root, and the URL retains the /static/ prefix.
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir(s.staticDir))))

	// Auth (public).
	mux.HandleFunc("GET /setup", s.handleSetupPage)
	mux.HandleFunc("POST /setup", s.handleSetup)
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.limiter.Middleware(s.handleLogin))
	mux.Handle("POST /logout", s.auth.Guard(http.HandlerFunc(s.handleLogout)))

	// JSON API (auth'd).
	api := s.auth.Guard
	mux.Handle("GET /api/auth/me", api(http.HandlerFunc(s.handleMe)))
	mux.Handle("GET /api/chats", api(http.HandlerFunc(s.handleAPIChats)))
	mux.Handle("GET /api/chats/{id}", api(http.HandlerFunc(s.handleAPIChat)))
	mux.Handle("GET /api/containers", api(http.HandlerFunc(s.handleAPIContainers)))
	mux.Handle("GET /api/models", api(http.HandlerFunc(s.handleAPIModels)))
	mux.Handle("GET /api/settings", api(http.HandlerFunc(s.handleAPISettings)))
	mux.Handle("PUT /api/settings", api(http.HandlerFunc(s.handleAPISettings)))

	// HTML pages (auth'd).
	mux.Handle("GET /", api(http.HandlerFunc(s.handleDashboard)))
	mux.Handle("GET /chats/new", api(http.HandlerFunc(s.handleNewChatPage)))
	mux.Handle("POST /chats", api(http.HandlerFunc(s.handleCreateChat)))
	mux.Handle("GET /chats/{id}", api(http.HandlerFunc(s.handleChatPage)))
	mux.Handle("GET /chats/{id}/stream", api(http.HandlerFunc(s.handleChatStream)))
	mux.Handle("POST /chats/{id}/messages", api(http.HandlerFunc(s.handleSendMessage)))
	mux.Handle("POST /chats/{id}/abort", api(http.HandlerFunc(s.handleAbort)))
	mux.Handle("POST /chats/{id}/steer", api(http.HandlerFunc(s.handleSteer)))
	mux.Handle("PATCH /chats/{id}", api(http.HandlerFunc(s.handleUpdateChat)))
	mux.Handle("DELETE /chats/{id}", api(http.HandlerFunc(s.handleDeleteChat)))

	mux.Handle("GET /containers", api(http.HandlerFunc(s.handleContainersPage)))
	mux.Handle("POST /containers", api(http.HandlerFunc(s.handleCreateContainer)))
	mux.Handle("GET /containers/{id}", api(http.HandlerFunc(s.handleContainerDetail)))
	mux.Handle("DELETE /containers/{id}", api(http.HandlerFunc(s.handleDeleteContainer)))
	mux.Handle("POST /containers/{id}/start", api(http.HandlerFunc(s.handleContainerStart)))
	mux.Handle("POST /containers/{id}/stop", api(http.HandlerFunc(s.handleContainerStop)))
	mux.Handle("POST /containers/{id}/restart", api(http.HandlerFunc(s.handleContainerRestart)))
	mux.Handle("GET /containers/{id}/terminal", api(http.HandlerFunc(s.handleContainerTerminalPage)))
	mux.Handle("GET /containers/{id}/terminal/ws", api(http.HandlerFunc(s.handleContainerTerminal)))

	mux.Handle("GET /settings", api(http.HandlerFunc(s.handleSettingsPage)))
	mux.Handle("PUT /settings", api(http.HandlerFunc(s.handleUpdateSettings)))
}
