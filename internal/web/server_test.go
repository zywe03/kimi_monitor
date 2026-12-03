package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/AyakuraYuki/balancescope/internal/config"
)

func TestConsoleIndexServedWithoutRedirect(t *testing.T) {
	cfg := config.Default()
	cfg.Web.OIDC = config.OIDCConfig{
		Issuer:       "https://identity.example.test/",
		ClientID:     "monitor",
		ClientSecret: "test-only",
	}
	router, err := newRouter(cfg, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			w := authRequest(t, router, method, "/", "", testOrigin, "", nil)
			if w.Code != http.StatusOK {
				t.Fatalf("%s / returned %d with Location %q, want 200", method, w.Code, w.Header().Get("Location"))
			}
			if location := w.Header().Get("Location"); location != "" {
				t.Fatalf("%s / unexpectedly redirected to %q", method, location)
			}
			if method == http.MethodGet && !strings.Contains(w.Body.String(), "<html") {
				t.Fatal("missing embedded index")
			}
		})
	}
}
