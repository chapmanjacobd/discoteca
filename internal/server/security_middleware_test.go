package server_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/server"
)

func newHardenedTestServer(t *testing.T) *server.Server {
	t.Helper()
	cmd := &server.Server{Host: "127.0.0.1"}
	t.Cleanup(func() { _ = cmd.Close() })
	return cmd
}

func findCSRFCookie(cookies []*http.Cookie) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == "disco_csrf" {
			return cookie
		}
	}
	return nil
}

func getCSRFCookie(t *testing.T, handler http.Handler) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/health", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("health status = %d", w.Code)
	}
	cookie := findCSRFCookie(w.Result().Cookies())
	if cookie == nil {
		t.Fatal("GET response did not issue a CSRF cookie")
	}
	return cookie
}

func TestSecurityHeadersAndRequestIDOnAllResponses(t *testing.T) {
	cmd := newHardenedTestServer(t)
	handler := cmd.Mux()

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/health", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	expected := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	}
	for name, want := range expected {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{
		"Content-Security-Policy",
		"Permissions-Policy",
		"X-Permitted-Cross-Domain-Policies",
		"Cross-Origin-Opener-Policy",
		"Cross-Origin-Resource-Policy",
	} {
		if w.Header().Get(name) == "" {
			t.Errorf("%s header is missing", name)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Errorf("CSP missing frame-ancestors: %q", csp)
	}
	requestID := w.Header().Get("X-Request-ID")
	if len(requestID) < 16 {
		t.Errorf("X-Request-ID = %q, want generated request id", requestID)
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/health", nil))
	if second.Header().Get("X-Request-ID") == requestID {
		t.Error("request IDs should differ between requests")
	}
}

func TestSecurityRejectsOversizedRequestURIAndBody(t *testing.T) {
	cmd := newHardenedTestServer(t)
	handler := cmd.Mux()

	t.Run("URI too long", func(t *testing.T) {
		target := "http://127.0.0.1:5555/health?x=" + strings.Repeat("a", 9000)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusRequestURITooLong {
			t.Fatalf("status = %d, want 414", w.Code)
		}
	})

	t.Run("JSON body too large", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodPost,
			"http://127.0.0.1:5555/api/rate",
			bytes.NewReader(make([]byte, (1<<20)+1)),
		)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:5555")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", w.Code)
		}
	})
}

func TestSecurityHostHeaderValidation(t *testing.T) {
	cmd := newHardenedTestServer(t)
	cmd.AllowedHosts = []string{"media.local"}
	handler := cmd.Mux()

	tests := []struct {
		name string
		host string
		want int
	}{
		{"allow loopback host", "127.0.0.1:5555", http.StatusOK},
		{"allow localhost", "localhost:5555", http.StatusOK},
		{"allow IPv6 loopback", "[::1]:5555", http.StatusOK},
		{"allow LAN IP", "192.168.1.20:5555", http.StatusOK},
		{"allow configured hostname", "media.local:5555", http.StatusOK},
		{"reject arbitrary hostname", "evil.example:5555", http.StatusForbidden},
		{"reject suffix spoof", "notlocalhost:5555", http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/health", nil)
			req.Host = tc.host
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func TestCSRFCookieIsDoubleSubmitProtectedForBrowserRequests(t *testing.T) {
	cmd := newHardenedTestServer(t)
	handler := cmd.Mux()
	cookie := getCSRFCookie(t, handler)
	if len(cookie.Value) < 32 {
		t.Fatalf("CSRF token too short: %q", cookie.Value)
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Errorf("SameSite = %v, want Strict", cookie.SameSite)
	}
	if cookie.HttpOnly {
		t.Error("CSRF cookie must be readable by the frontend")
	}

	newBrowserPost := func(origin, token string) *http.Request {
		req := httptest.NewRequest(
			http.MethodPost,
			"http://127.0.0.1:5555/api/rate",
			strings.NewReader(`{"path":"/media/a.mp4","score":1}`),
		)
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if token != "" {
			req.Header.Set("X-Csrf-Token", token)
		}
		req.AddCookie(cookie)
		return req
	}

	t.Run("rejects cross-origin Origin", func(t *testing.T) {
		req := newBrowserPost("http://evil.example", cookie.Value)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("rejects null Origin", func(t *testing.T) {
		req := newBrowserPost("null", cookie.Value)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("rejects cross-site Sec-Fetch-Site", func(t *testing.T) {
		req := newBrowserPost("http://127.0.0.1:5555", cookie.Value)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("rejects missing token from same-origin browser", func(t *testing.T) {
		req := newBrowserPost("http://127.0.0.1:5555", "")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
		if !strings.Contains(w.Body.String(), "CSRF") {
			t.Errorf("body = %q, want CSRF error", w.Body.String())
		}
	})

	t.Run("rejects mismatched token", func(t *testing.T) {
		req := newBrowserPost("http://127.0.0.1:5555", strings.Repeat("0", len(cookie.Value)))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", w.Code)
		}
	})

	t.Run("accepts matching double-submit token", func(t *testing.T) {
		req := newBrowserPost("http://127.0.0.1:5555", cookie.Value)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code == http.StatusForbidden {
			t.Fatalf("valid CSRF token was rejected: %s", w.Body.String())
		}
	})

	t.Run("non-browser API clients without cookies still work", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5555/api/rate", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code == http.StatusForbidden {
			t.Fatalf("non-browser POST was rejected: %s", w.Body.String())
		}
	})
}

func TestRateLimitAppliesPerIPAndPerEndpointClass(t *testing.T) {
	t.Run("browse limit returns 429 with Retry-After", func(t *testing.T) {
		cmd := &server.Server{Host: "127.0.0.1", RateLimitPerMinute: 2}
		defer cmd.Close()
		handler := cmd.Mux()
		for i := range 2 {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/databases", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("request %d status = %d, want 200", i, w.Code)
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/databases", nil))
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", w.Code)
		}
		if w.Header().Get("Retry-After") == "" {
			t.Error("429 response missing Retry-After")
		}
	})

	t.Run("health and streaming limits are separate", func(t *testing.T) {
		cmd := &server.Server{
			Host:                     "127.0.0.1",
			RateLimitPerMinute:       10,
			HealthRateLimitPerMinute: 1,
			StreamRateLimitPerMinute: 1,
		}
		defer cmd.Close()
		handler := cmd.Mux()

		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/health", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("first health status = %d", w.Code)
		}
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/health", nil))
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("second health status = %d, want 429", w.Code)
		}

		w = httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/databases", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("browse request unaffected by health limit: got %d", w.Code)
		}

		for i := range 2 {
			w = httptest.NewRecorder()
			handler.ServeHTTP(
				w,
				httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/thumbnail?path=/x", nil),
			)
			if i == 0 && w.Code == http.StatusTooManyRequests {
				t.Fatal("first stream request should not be rate limited")
			}
			if i == 1 && w.Code != http.StatusTooManyRequests {
				t.Fatalf("second stream status = %d, want 429", w.Code)
			}
		}
	})

	t.Run("X-Forwarded-For is ignored unless proxy headers are trusted", func(t *testing.T) {
		cmd := &server.Server{Host: "127.0.0.1", RateLimitPerMinute: 1}
		defer cmd.Close()
		handler := cmd.Mux()
		for i := range 2 {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/databases", nil)
			req.Header.Set("X-Forwarded-For", "203.0.113."+strings.Repeat("1", i+1))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if i == 1 && w.Code != http.StatusTooManyRequests {
				t.Fatalf("spoofed X-Forwarded-For bypassed limit: status=%d", w.Code)
			}
		}

		trusted := &server.Server{
			Host:               "127.0.0.1",
			RateLimitPerMinute: 1,
			BehindProxy:        true,
			TrustedProxy:       true,
		}
		defer trusted.Close()
		trustedHandler := trusted.Mux()
		for i, ip := range []string{"203.0.113.1", "203.0.113.2"} {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5555/api/databases", nil)
			req.Header.Set("X-Forwarded-For", ip)
			w := httptest.NewRecorder()
			trustedHandler.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("trusted client %d status = %d: %s", i, w.Code, w.Body.String())
			}
		}
	})
}
