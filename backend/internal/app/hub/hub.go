package hub

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/potibm/apparat-blueprint/internal/app/config"
	"github.com/potibm/apparat-blueprint/internal/app/middleware"
	sloggin "github.com/samber/slog-gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

const (
	defaultShutdownTimeout   = 5 * time.Second
	defaultReadHeaderTimeout = 3 * time.Second
)

type Config struct {
	Port        int
	StaticFiles fs.FS
	Cfg         config.Config

	// RegisterAdminRoutes attaches business endpoints to the protected
	// /api/admin group. nil means: platform infrastructure only, no business
	// logic.
	RegisterAdminRoutes func(*gin.RouterGroup)
}

type Server struct {
	port                int
	staticFiles         fs.FS
	cfg                 config.Config
	registerAdminRoutes func(*gin.RouterGroup)
	logger              *slog.Logger
}

func NewServer(cfg Config) (*Server, error) {
	logger := slog.Default()

	return &Server{
		port:                cfg.Port,
		staticFiles:         cfg.StaticFiles,
		cfg:                 cfg.Cfg,
		registerAdminRoutes: cfg.RegisterAdminRoutes,
		logger:              logger.With("component", "HubServer"),
	}, nil
}

// staticFileSystem adapts an http.FileSystem to the ServeFileSystem interface
// expected by gin-contrib/static. Embedding http.FileSystem (via http.FS) is
// important: http.FS accepts paths with a leading slash, whereas a raw fs.FS
// does not. static.Serve passes the full request path (e.g. /assets/app.js),
// so using the raw fs.FS here would make every static asset 404.
type staticFileSystem struct {
	http.FileSystem
}

func (s staticFileSystem) Exists(prefix, path string) bool {
	if len(prefix) > 1 && strings.HasPrefix(path, prefix) {
		path = strings.TrimPrefix(path, prefix)
	}

	_, err := s.Open(path)

	return err == nil
}

func (s *Server) Run(ctx context.Context) error {
	router, err := s.setupRouter()
	if err != nil {
		return fmt.Errorf("setup router: %w", err)
	}

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(s.port),
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		Handler:           router,
	}

	serverErr := make(chan error, 1)

	// Start server in Goroutine
	go func() {
		s.logger.Info("Starting server...", "port", s.port)

		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server failed to start: %w", err)

	case <-ctx.Done():
		s.logger.Info("Shutting down server gracefully...")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("server shutdown failed: %w", err)
		}

		s.logger.Info("Server stopped cleanly")

		return nil
	}
}

func (s *Server) setupRouter() (*gin.Engine, error) {
	gin.SetMode(s.cfg.App.GinMode)

	r := gin.New()

	r.Use(
		// middleware.ErrorHandlingMiddleware(),
		gin.Recovery(),
		sentrygin.New(sentrygin.Options{Repanic: false}),
		sloggin.New(s.logger),
		otelgin.Middleware(config.OtelBackendServiceName),
	)
	s.registerCorsMiddleware(r)

	r.Static("/media", "./data/media")
	r.Static("/style", "./data/style")

	folder, err := fs.Sub(s.staticFiles, "assets")
	if err != nil {
		return nil, fmt.Errorf("create embedded folder: %w", err)
	}

	r.Use(static.Serve("/", staticFileSystem{FileSystem: http.FS(folder)}))

	api := r.Group("/api")
	api.GET("/config", s.handleGetPublicConfig)

	// Admin group: protected by the auth middleware once `auth.type: oidc` is
	// set. Business routes attach themselves via RegisterAdminRoutes.
	admin := r.Group("/api/admin")

	if s.cfg.Auth != nil && s.cfg.Auth.Type == "oidc" {
		if s.cfg.Auth.SkipTLSVerify {
			if s.cfg.App.Environment == "production" {
				return nil, fmt.Errorf("auth.skip_tls_verify must be false in production")
			}

			s.logger.Warn("OIDC TLS verification is disabled. This should only be used in development environments.")
		}

		authMW, err := middleware.AuthMiddleware(
			context.Background(),
			s.cfg.Auth.AuthorityURL,
			s.cfg.Auth.ClientID,
			s.cfg.Auth.SkipTLSVerify,
		)
		if err != nil {
			return nil, fmt.Errorf("setting up auth middleware: %w", err)
		}

		admin.Use(authMW)
	}

	if s.registerAdminRoutes != nil {
		s.registerAdminRoutes(admin)
	}

	r.NoRoute(func(c *gin.Context) {
		// Use the path only: RequestURI includes the query string, and OAuth
		// authorization codes may contain dots. Testing the raw URI would then
		// mistake the callback (e.g. /auth-callback?code=xVP...abc) for a static
		// asset and skip the SPA fallback, returning a bare 404.
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api") && !strings.Contains(path, ".") {
			file, err := fs.ReadFile(folder, "index.html")
			if err != nil {
				return
			}

			c.Data(
				http.StatusOK,
				"text/html; charset=utf-8",
				file,
			)
		}
	})

	return r, nil
}

func (s *Server) registerCorsMiddleware(r *gin.Engine) {
	if len(s.cfg.App.CorsAllowOrigins) > 0 {
		s.logger.Info("CORS middleware enabled", "origins", s.cfg.App.CorsAllowOrigins)
		r.Use(s.createCorsMiddleware())
	} else {
		s.logger.Info("CORS middleware disabled (no origins configured)")
	}
}

func (s *Server) createCorsMiddleware() gin.HandlerFunc {
	corsConfig := cors.DefaultConfig()
	corsConfig.AllowOrigins = s.cfg.App.CorsAllowOrigins
	corsConfig.AllowAllOrigins = false
	corsConfig.AllowCredentials = true
	corsConfig.AddAllowHeaders("Authorization", "Credentials", "Content-Type", "X-API-Key", "Accept")
	corsConfig.AddExposeHeaders("X-Total-Count", "Content-Disposition")

	return cors.New(corsConfig)
}
