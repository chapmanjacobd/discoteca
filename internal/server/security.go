package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/logging"
)

const (
	csrfCookieName  = "disco_csrf"
	csrfHeaderName  = "X-Csrf-Token"
	requestIDHeader = "X-Request-ID"

	maxRequestURLLength     = 8192
	maxRequestPathLength    = 4096
	maxJSONRequestBodyBytes = 1 << 20 // 1 MiB

	appContentSecurityPolicy = "default-src 'self'; " +
		"img-src 'self' data: blob:; " +
		"media-src 'self' blob:; " +
		"style-src 'self' 'unsafe-inline'; " +
		"script-src 'self' 'unsafe-inline'; " +
		"worker-src 'self' blob:; " +
		"font-src 'self' data:; " +
		"connect-src 'self'; " +
		"frame-src 'self'; " +
		"frame-ancestors 'self'; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"form-action 'self'"
)

var securityHeaderValues = map[string]string{
	"X-Content-Type-Options":            "nosniff",
	"X-Frame-Options":                   "SAMEORIGIN",
	"Content-Security-Policy":           appContentSecurityPolicy,
	"Referrer-Policy":                   "strict-origin-when-cross-origin",
	"Permissions-Policy":                "accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()",
	"X-Permitted-Cross-Domain-Policies": "none",
	"Cross-Origin-Opener-Policy":        "same-origin",
	"Cross-Origin-Resource-Policy":      "same-origin",
}

type requestLogResponseWriter struct {
	http.ResponseWriter

	status int
	bytes  int64
}

func (w *requestLogResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *requestLogResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *requestLogResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *requestLogResponseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func newRequestID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "request-id-unavailable"
	}
	return hex.EncodeToString(raw[:])
}

func newCSRFToken() string {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(raw[:])
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func applySecurityHeaders(header http.Header, path string) {
	for name, value := range securityHeaderValues {
		// The external ZIM proxy forwards trusted local content whose own
		// CSP is managed by kiwix/zimantic; do not overwrite it here.
		if name == "Content-Security-Policy" && strings.Contains(path, "/api/zim/proxy/") {
			continue
		}
		header.Set(name, value)
	}
}

func (c *Server) hostAllowed(rawHost string) bool {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		return false
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return false
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	configured := strings.Trim(strings.TrimSpace(c.Host), "[]")
	if configured != "" && configured != "0.0.0.0" && configured != "::" &&
		strings.EqualFold(lowerHost, strings.ToLower(configured)) {

		return true
	}
	for _, allowed := range c.AllowedHosts {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		if strings.EqualFold(lowerHost, strings.Trim(allowed, "[]")) {
			return true
		}
	}
	return false
}

func sameOriginHost(rawURL, requestHost string) bool {
	if rawURL == "" || rawURL == "null" {
		return false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return false
	}
	return strings.EqualFold(parsed.Host, requestHost)
}

func browserRequestDetails(r *http.Request) (isBrowser, crossOrigin bool, reason string) {
	if origin := r.Header.Get("Origin"); origin != "" {
		isBrowser = true
		if !sameOriginHost(origin, r.Host) {
			return true, true, "cross-origin Origin header"
		}
	}
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" {
		isBrowser = true
		if site != "same-origin" && site != "none" {
			return true, true, "cross-site Sec-Fetch-Site header"
		}
	}
	if referer := r.Header.Get("Referer"); referer != "" && r.Header.Get("Origin") == "" {
		isBrowser = true
		if !sameOriginHost(referer, r.Host) {
			return true, true, "cross-origin Referer header"
		}
	}
	return isBrowser, false, ""
}

func validateCSRFToken(r *http.Request) bool {
	cookie, err := r.Cookie(csrfCookieName)
	if err != nil || len(cookie.Value) < 32 {
		return false
	}
	provided := strings.TrimSpace(r.Header.Get(csrfHeaderName))
	if provided == "" {
		return false
	}
	if len(provided) != len(cookie.Value) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(provided)) == 1
}

func (c *Server) ensureCSRFCookie(w http.ResponseWriter, r *http.Request) {
	if !isSafeMethod(r.Method) {
		return
	}
	if cookie, err := r.Cookie(csrfCookieName); err == nil && len(cookie.Value) >= 32 {
		return
	}
	token := newCSRFToken()
	if token == "" {
		return
	}
	secure := r.TLS != nil
	if !secure && c.BehindProxy && c.TrustedProxy {
		if proto := strings.TrimSpace(
			strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0],
		); strings.EqualFold(
			proto,
			"https",
		) {

			secure = true
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		SameSite: http.SameSiteStrictMode,
		Secure:   secure,
	})
}

func isJSONOrFormBody(r *http.Request) bool {
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return r.ContentLength > 0
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return true
	}
	return mediaType != "multipart/form-data"
}

func writeMiddlewareError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if strings.Contains(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/api/") {
		sendError(w, status, message)
		return
	}
	http.Error(w, message, status)
}

func (c *Server) withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := newRequestID()
		w.Header().Set(requestIDHeader, requestID)
		applySecurityHeaders(w.Header(), r.URL.Path)

		if len(r.URL.RequestURI()) > maxRequestURLLength || len(r.URL.Path) > maxRequestPathLength {
			writeMiddlewareError(w, r, http.StatusRequestURITooLong, "Request URI Too Long")
			return
		}

		if c.Host != "" && !c.hostAllowed(r.Host) {
			logging.Log.Warn("Rejected request with disallowed Host header", "request_id", requestID, "host", r.Host)
			logging.Audit(r.Context(), "host_rejected", "request_id", requestID, "host", r.Host)
			writeMiddlewareError(w, r, http.StatusForbidden, "Host not allowed")
			return
		}

		if !c.applyRateLimit(w, r) {
			return
		}

		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead && isJSONOrFormBody(r) {
			if r.ContentLength > maxJSONRequestBodyBytes {
				writeMiddlewareError(w, r, http.StatusRequestEntityTooLarge, "Request body too large")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxJSONRequestBodyBytes)
		}

		isBrowser, crossOrigin, reason := browserRequestDetails(r)
		if !isSafeMethod(r.Method) {
			if crossOrigin {
				logging.Log.Warn(
					"Rejected cross-origin request",
					"request_id",
					requestID,
					"reason",
					reason,
					"host",
					r.Host,
				)
				logging.Audit(
					r.Context(),
					"cross_origin_rejected",
					"request_id",
					requestID,
					"reason",
					reason,
					"host",
					r.Host,
				)
				writeMiddlewareError(w, r, http.StatusForbidden, "Cross-origin request rejected")
				return
			}
			_, cookieErr := r.Cookie(csrfCookieName)
			if (isBrowser || cookieErr == nil) && !validateCSRFToken(r) {
				logging.Log.Warn(
					"Rejected request with invalid CSRF token",
					"request_id",
					requestID,
					"path",
					r.URL.Path,
				)
				logging.Audit(r.Context(), "csrf_rejected", "request_id", requestID, "path", r.URL.Path)
				writeMiddlewareError(w, r, http.StatusForbidden, "CSRF validation failed")
				return
			}
		}

		c.ensureCSRFCookie(w, r)

		recorder := &requestLogResponseWriter{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		if recorder.status == 0 {
			recorder.status = http.StatusOK
		}
		if !strings.HasPrefix(r.URL.Path, "/api/events") {
			logging.Log.Info(
				"request completed",
				"request_id", requestID,
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"bytes", recorder.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}
	})
}
