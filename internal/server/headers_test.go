package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/BonfireTrunk/lorvik/internal/config"
)

func headersOf(t *testing.T, publicURL, path string) http.Header {
	t.Helper()
	srv, err := New(Deps{
		Config: config.Server{PublicURL: publicURL},
		Logger: slog.New(slog.DiscardHandler),
		UI:     fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}},
		Store:  newFakeStore(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	return rec.Header()
}

func TestEveryResponseCarriesTheBrowserHeaders(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/", "/p/lorvik/board", "/api/v1/health", "/api/v1/me", "/api/v1/openapi.json"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			h := headersOf(t, "", path)
			if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := h.Get("Referrer-Policy"); got != "no-referrer" {
				t.Errorf("Referrer-Policy = %q, want no-referrer", got)
			}
			csp := h.Get("Content-Security-Policy")
			for _, want := range []string{"frame-ancestors 'none'", "connect-src 'self'", "object-src 'none'", "base-uri 'self'", "https://avatars.githubusercontent.com"} {
				if !strings.Contains(csp, want) {
					t.Errorf("Content-Security-Policy = %q, want it to contain %q", csp, want)
				}
			}
		})
	}
}

func TestTheDocsPageKeepsItsOwnPolicy(t *testing.T) {
	t.Parallel()
	csp := headersOf(t, "", "/api/v1/docs").Get("Content-Security-Policy")
	if !strings.Contains(csp, "unpkg.com") || strings.Contains(csp, "avatars.githubusercontent.com") {
		t.Errorf("docs Content-Security-Policy = %q, want the docs renderer's own policy", csp)
	}
}

func TestStrictTransportSecurityOnlyForAnHTTPSPublicURL(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]string{
		"https://lorvik.example.com": "max-age=31536000",
		"HTTPS://lorvik.example.com": "max-age=31536000",
		"http://lorvik.example.com":  "",
		"http://localhost:8080":      "",
		"":                           "",
	} {
		if got := headersOf(t, url, "/").Get("Strict-Transport-Security"); got != want {
			t.Errorf("public URL %q: Strict-Transport-Security = %q, want %q", url, got, want)
		}
	}
}

func TestGitHubSignInWithoutAPublicURLWarnsAtStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		cfg  config.Server
		warn bool
	}{
		{"github on, no public url", config.Server{GitHubClientID: "id", GitHubClientSecret: "s"}, true},
		{"github on, public url set", config.Server{GitHubClientID: "id", GitHubClientSecret: "s", PublicURL: "https://lorvik.example.com"}, false},
		{"github off, no public url", config.Server{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var log strings.Builder
			logger := slog.New(slog.NewTextHandler(&log, nil))
			if _, err := New(Deps{Config: tc.cfg, Logger: logger, Store: newFakeStore()}); err != nil {
				t.Fatal(err)
			}
			got := strings.Contains(log.String(), "LORVIK_PUBLIC_URL is not set")
			if got != tc.warn {
				t.Errorf("warned = %t, want %t: %q", got, tc.warn, log.String())
			}
		})
	}
}
