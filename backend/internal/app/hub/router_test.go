package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/potibm/apparat-blueprint/internal/app/config"
)

// newTestRouter builds the real router with an in-memory static file system.
func newTestRouter(t *testing.T) http.Handler {
	t.Helper()

	staticFS := fstest.MapFS{
		"assets/index.html":    &fstest.MapFile{Data: []byte("<html>INDEX</html>")},
		"assets/assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
	}

	srv, err := NewServer(Config{
		StaticFiles: staticFS,
		Cfg: config.Config{
			App: config.AppConfig{GinMode: "test", Environment: "test"},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	router, err := srv.setupRouter()
	if err != nil {
		t.Fatalf("setupRouter: %v", err)
	}

	return router
}

func TestRouterSPAFallback(t *testing.T) {
	router := newTestRouter(t)

	tests := []struct {
		name       string
		url        string
		wantStatus int
		wantBody   string
	}{
		{"root", "/", http.StatusOK, "INDEX"},
		{"admin", "/admin", http.StatusOK, "INDEX"},
		{"admin nested", "/admin/orders", http.StatusOK, "INDEX"},
		{
			// Regression: static assets are referenced as /assets/... but live
			// under assets/assets/ in the embedded FS. A raw fs.FS rejects the
			// leading slash, so every asset would 404 without the http.FS wrapper.
			"static asset",
			"/assets/app.js",
			http.StatusOK,
			"console.log(1)",
		},
		{
			// Regression: OAuth codes can contain dots. The fallback must look at
			// the path only, not the whole request URI, or this returns a bare 404.
			"auth callback with dotted code",
			"/auth-callback?code=xVP.aBc.123",
			http.StatusOK,
			"INDEX",
		},
		{"unknown api route", "/api/unknown", http.StatusNotFound, "404"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tt.url, http.NoBody)

			router.ServeHTTP(w, req)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tt.wantStatus, w.Body.String())
			}

			if !strings.Contains(w.Body.String(), tt.wantBody) {
				t.Fatalf("body = %q, want to contain %q", w.Body.String(), tt.wantBody)
			}
		})
	}
}
