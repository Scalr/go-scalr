package client

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestNewHTTPClient tests creating a new HTTP client
func TestNewHTTPClient(t *testing.T) {
	client := NewHTTPClient("https://example.com", "test-token")

	if client == nil {
		t.Fatal("NewHTTPClient() returned nil")
	}

	if client.baseURL != "https://example.com" {
		t.Errorf("baseURL = %q, want %q", client.baseURL, "https://example.com")
	}

	if client.token != "test-token" {
		t.Errorf("token = %q, want %q", client.token, "test-token")
	}

	// Check defaults
	if client.retryMax != 5 {
		t.Errorf("retryMax = %d, want 5", client.retryMax)
	}

	if client.timeout != 30*time.Second {
		t.Errorf("timeout = %v, want %v", client.timeout, 30*time.Second)
	}

	if client.retryServerErrors {
		t.Error("retryServerErrors should default to false")
	}
}

// TestHTTPClientOptions tests HTTP client options
func TestHTTPClientOptions(t *testing.T) {
	customHTTP := &http.Client{Timeout: 10 * time.Second}
	headers := map[string]string{"X-Custom": "value"}

	client := NewHTTPClient(
		"https://example.com",
		"token",
		WithRetryMax(10),
		WithRetryServerErrors(true),
		WithTimeout(60*time.Second),
		WithHTTPClient(customHTTP),
		WithHeaders(headers),
	)

	if client.retryMax != 10 {
		t.Errorf("retryMax = %d, want 10", client.retryMax)
	}

	if !client.retryServerErrors {
		t.Error("retryServerErrors should be true")
	}

	if client.timeout != 60*time.Second {
		t.Errorf("timeout = %v, want %v", client.timeout, 60*time.Second)
	}

	if client.httpClient != customHTTP {
		t.Error("httpClient should be the custom client")
	}

	if client.defaultHeaders["X-Custom"] != "value" {
		t.Error("defaultHeaders should contain custom header")
	}
}

// TestWithHeader tests creating a client with additional headers
func TestWithHeader(t *testing.T) {
	original := NewHTTPClient("https://example.com", "token")
	original.defaultHeaders["Existing"] = "value"

	// Create new client with additional header
	withHeader := original.WithHeader("Prefer", "profile=internal")

	// Original should be unchanged
	if _, ok := original.defaultHeaders["Prefer"]; ok {
		t.Error("Original client should not have Prefer header")
	}

	// New client should have both headers
	if withHeader.defaultHeaders["Existing"] != "value" {
		t.Error("New client should inherit existing headers")
	}

	if withHeader.defaultHeaders["Prefer"] != "profile=internal" {
		t.Error("New client should have new header")
	}

	// Verify other fields are copied
	if withHeader.baseURL != original.baseURL {
		t.Error("baseURL should be copied")
	}

	if withHeader.token != original.token {
		t.Error("token should be copied")
	}
}

// TestHTTPClientGet tests GET requests
func TestHTTPClientGet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify request
		if r.Method != "GET" {
			t.Errorf("Method = %q, want GET", r.Method)
		}

		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("Authorization header not set correctly")
		}

		if r.Header.Get("Content-Type") != "application/vnd.api+json" {
			t.Error("Content-Type header not set correctly")
		}

		// Send response
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {"id": "123"}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	resp, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

// TestHTTPClientPost tests POST requests
func TestHTTPClientPost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("Method = %q, want POST", r.Method)
		}

		// Read and verify body
		body, _ := io.ReadAll(r.Body)
		var data map[string]interface{}
		_ = json.Unmarshal(body, &data)

		if data["name"] != "test" {
			t.Error("Request body not sent correctly")
		}

		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data": {"id": "456"}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	resp, err := client.Do(context.Background(), http.MethodPost, "/test", map[string]string{"name": "test"}, nil)

	if err != nil {
		t.Fatalf("Post() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusCreated)
	}
}

// TestHTTPClientPatch tests PATCH requests
func TestHTTPClientPatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" {
			t.Errorf("Method = %q, want PATCH", r.Method)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	resp, err := client.Do(context.Background(), http.MethodPatch, "/test", map[string]string{"name": "updated"}, nil)

	if err != nil {
		t.Fatalf("Patch() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

// TestHTTPClientDelete tests DELETE requests
func TestHTTPClientDelete(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("Method = %q, want DELETE", r.Method)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	resp, err := client.Do(context.Background(), http.MethodDelete, "/test", nil, nil)

	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}
}

// TestHTTPClientDeleteWithBody tests DELETE with a request body (JSON:API relationship delete)
func TestHTTPClientDeleteWithBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("Method = %s, want DELETE", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("Authorization header = %q, want %q", r.Header.Get("Authorization"), "Bearer test-token")
		}

		// Verify body is present
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("Failed to read body: %v", err)
		}
		if len(body) == 0 {
			t.Error("Expected body in DELETE request, got empty body")
		}

		// Verify it's valid JSON
		var data map[string]interface{}
		if err := json.Unmarshal(body, &data); err != nil {
			t.Errorf("Body is not valid JSON: %v", err)
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	body := map[string]interface{}{
		"data": []map[string]interface{}{
			{"id": "ws-123", "type": "workspaces"},
		},
	}
	resp, err := client.Do(context.Background(), http.MethodDelete, "/test", body, nil)

	if err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}
}

// TestHTTPClient401Error tests 401 Unauthorized responses
func TestHTTPClient401Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errors": [{"title": "Unauthorized", "detail": "Invalid token"}]}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err == nil {
		t.Fatal("Expected error, got nil")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("Error type = %T, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("StatusCode = %d, want 401", apiErr.StatusCode)
	}

	if !errors.Is(err, ErrUnauthorized) {
		t.Error("Error should match ErrUnauthorized sentinel")
	}
}

// TestHTTPClient404Error tests 404 Not Found responses
func TestHTTPClient404Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors": [{"title": "Not Found"}]}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err == nil {
		t.Fatal("Expected error, got nil")
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("Error type = %T, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusNotFound {
		t.Errorf("StatusCode = %d, want 404", apiErr.StatusCode)
	}

	if !errors.Is(err, ErrNotFound) {
		t.Error("Error should match ErrNotFound sentinel")
	}
}

// TestHTTPClientRetryOn429 tests retry logic for 429 responses
func TestHTTPClientRetryOn429(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	// Use mock sleep to make test fast
	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(5), withSleepFunc(func(time.Duration) {}))
	resp, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if attempts != 3 {
		t.Errorf("Expected 3 attempts, got %d", attempts)
	}

	if resp.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want %d", resp.StatusCode, http.StatusOK)
	}
}

// TestParseRetryAfter tests the Retry-After header parser.
func TestParseRetryAfter(t *testing.T) {
	tests := []struct {
		name     string
		header   string
		expected time.Duration
	}{
		{name: "empty header", header: "", expected: 0},
		{name: "integer seconds", header: "30", expected: 30 * time.Second},
		{name: "one second", header: "1", expected: time.Second},
		{name: "zero seconds", header: "0", expected: 0},
		{name: "negative integer", header: "-5", expected: 0},
		{name: "invalid string", header: "soon", expected: 0},
		{name: "past HTTP-date", header: "Thu, 01 Jan 1970 00:00:00 GMT", expected: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseRetryAfter(tt.header)
			if got != tt.expected {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", tt.header, got, tt.expected)
			}
		})
	}

	t.Run("future HTTP-date", func(t *testing.T) {
		future := time.Now().Add(10 * time.Second).UTC().Format(http.TimeFormat)
		got := parseRetryAfter(future)
		if got <= 0 || got > 11*time.Second {
			t.Errorf("parseRetryAfter(future date) = %v, expected ~10s", got)
		}
	})
}

// TestHTTPClientRetryAfterHeader verifies that the Retry-After header value is used
// as the sleep duration instead of exponential backoff when present on a 429 response.
func TestHTTPClientRetryAfterHeader(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 2 {
			w.Header().Set("Retry-After", "42")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	var sleptFor time.Duration
	client := NewHTTPClient(server.URL, "test-token",
		WithRetryMax(3),
		withSleepFunc(func(d time.Duration) { sleptFor = d }),
	)
	resp, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if sleptFor != 42*time.Second {
		t.Errorf("sleep duration = %v, want 42s (from Retry-After header)", sleptFor)
	}
}

// TestHTTPClientRetryOn5xx tests retry logic for 5xx responses (when enabled)
func TestHTTPClientRetryOn5xx(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts < 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	// Use mock sleep to make test fast
	client := NewHTTPClient(
		server.URL,
		"test-token",
		WithRetryMax(5),
		WithRetryServerErrors(true),
		withSleepFunc(func(time.Duration) {}),
	)
	resp, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if attempts != 2 {
		t.Errorf("Expected 2 attempts, got %d", attempts)
	}
}

// TestHTTPClientNoRetryOn5xxByDefault tests that 5xx doesn't retry by default
func TestHTTPClientNoRetryOn5xxByDefault(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors": [{"title": "Server Error"}]}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(5))
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err == nil {
		t.Fatal("Expected error, got nil")
	}

	if attempts != 1 {
		t.Errorf("Should only attempt once (no retry on 5xx by default), got %d attempts", attempts)
	}
}

// TestHTTPClientMaxRetriesExhausted tests behavior when max retries are exhausted
func TestHTTPClientMaxRetriesExhausted(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts++
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	// Use mock sleep to make test fast
	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(2), withSleepFunc(func(time.Duration) {}))
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	if err == nil {
		t.Fatal("Expected error after exhausting retries")
	}

	// Initial attempt + 2 retries = 3 total attempts
	if attempts != 3 {
		t.Errorf("Expected 3 attempts (1 initial + 2 retries), got %d", attempts)
	}

	// After exhausting retries on 429, the caller gets the last response as an *APIError.
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Errorf("Expected a 429 *APIError after exhausted retries, got %T: %v", err, err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Error("Error should match ErrTooManyRequests sentinel")
	}
}

// TestTooManyRequestsErrorRetryAfter verifies that RetryAfter is populated
// from the Retry-After header when retries are exhausted.
func TestTooManyRequestsErrorRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token",
		WithRetryMax(1),
		withSleepFunc(func(time.Duration) {}),
	)
	_, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("Expected *APIError, got %T: %v", err, err)
	}
	if apiErr.RetryAfter != 60*time.Second {
		t.Errorf("RetryAfter = %v, want 60s", apiErr.RetryAfter)
	}
	if !strings.Contains(err.Error(), "retry after") {
		t.Errorf("Error message should mention retry after, got: %s", err.Error())
	}
}

// TestHTTPClientContextCancellation tests context cancellation
func TestHTTPClientContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	_, err := client.Do(ctx, http.MethodGet, "/test", nil, nil)

	if err == nil {
		t.Fatal("Expected error from cancelled context")
	}

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Expected context.Canceled, got: %v", err)
	}
}

// TestWithTimeoutProducesContextError verifies that WithTimeout causes a
// context.DeadlineExceeded error (not an opaque url.Error) on timeout.
func TestWithTimeoutProducesContextError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithTimeout(50*time.Millisecond), WithRetryMax(0))
	_, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected context.DeadlineExceeded, got %T: %v", err, err)
	}
}

// TestHTTPClientCustomHeaders tests custom headers
func TestHTTPClientCustomHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Custom") != "value" {
			t.Error("Custom header not set")
		}

		if r.Header.Get("X-Request") != "specific" {
			t.Error("Request-specific header not set")
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewHTTPClient(
		server.URL,
		"test-token",
		WithRetryMax(0),
		WithHeaders(map[string]string{"X-Custom": "value"}),
	)

	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, map[string]string{"X-Request": "specific"})

	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
}

// TestHTTPClientLogger checks what the client logs: request attempts at debug level with
// the request context, retries at warn level, and no error records for returned errors.
func TestHTTPClientLogger(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	rec := &recordingHandler{}
	c := NewHTTPClient(server.URL, "secret-token",
		WithLogger(slog.New(rec)),
		WithRetryMax(1),
		withSleepFunc(func(time.Duration) {}),
	)
	ctx := context.WithValue(context.Background(), ctxKey{}, "trace-1")
	if _, err := c.Do(ctx, http.MethodGet, "/test", nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}

	got := make([]string, 0, len(rec.records))
	for _, r := range rec.records {
		got = append(got, r.Level.String()+" "+r.Message)
	}
	want := []string{
		"DEBUG sending request", "DEBUG received response", // 429
		"WARN retrying request",
		"DEBUG sending request", "DEBUG received response", // 404, returned as an error, not logged as one
	}
	if !slices.Equal(got, want) {
		t.Errorf("records = %q, want %q", got, want)
	}
	for i, ctx := range rec.contexts {
		if ctx.Value(ctxKey{}) != "trace-1" {
			t.Errorf("record %d was logged without the request context", i)
		}
	}
	for _, r := range rec.records {
		r.Attrs(func(a slog.Attr) bool {
			if strings.Contains(a.Value.String(), "secret-token") {
				t.Errorf("%q logged the token in %s", r.Message, a.Key)
			}
			return true
		})
	}
}

type ctxKey struct{}

// recordingHandler is a slog.Handler that keeps every record and its context.
type recordingHandler struct {
	mu       sync.Mutex
	records  []slog.Record
	contexts []context.Context
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordingHandler) Handle(ctx context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	h.contexts = append(h.contexts, ctx)
	return nil
}
func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

// TestShouldRetry tests the shouldRetry logic
func TestShouldRetry(t *testing.T) {
	tests := []struct {
		name              string
		method            string
		statusCode        int
		retryServerErrors bool
		want              bool
	}{
		{"429 GET", http.MethodGet, 429, false, true},
		{"429 POST: rejected before processing", http.MethodPost, 429, false, true},
		{"429 PATCH with server errors enabled", http.MethodPatch, 429, true, true},
		{"500 GET without server errors enabled", http.MethodGet, 500, false, false},
		{"500 GET with server errors enabled", http.MethodGet, 500, true, true},
		{"503 PUT with server errors enabled", http.MethodPut, 503, true, true},
		{"503 DELETE with server errors enabled", http.MethodDelete, 503, true, true},
		{"503 POST: may have been applied", http.MethodPost, 503, true, false},
		{"503 PATCH: may have been applied", http.MethodPatch, 503, true, false},
		{"400 never retries", http.MethodGet, 400, true, false},
		{"404 never retries", http.MethodGet, 404, true, false},
		{"200 never retries", http.MethodGet, 200, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &HTTPClient{retryServerErrors: tt.retryServerErrors}
			if got := client.shouldRetry(tt.method, tt.statusCode); got != tt.want {
				t.Errorf("shouldRetry(%s, %d) = %v, want %v", tt.method, tt.statusCode, got, tt.want)
			}
		})
	}
}

// TestUserAgentDefault tests that default User-Agent is set
func TestUserAgentDefault(t *testing.T) {
	var capturedUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	if capturedUA == "" {
		t.Error("User-Agent header was not set")
	}

	if !strings.Contains(capturedUA, "go-scalr") {
		t.Errorf("User-Agent should contain 'go-scalr', got: %s", capturedUA)
	}

	t.Logf("Default User-Agent: %s", capturedUA)
}

// TestUserAgentCustom tests WithUserAgent option
func TestUserAgentCustom(t *testing.T) {
	var capturedUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	customUA := "MyCustomClient/1.0.0"
	client := NewHTTPClient(
		server.URL,
		"test-token",
		WithRetryMax(0),
		WithUserAgent(customUA),
	)

	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	if capturedUA != customUA {
		t.Errorf("User-Agent = %q, want %q", capturedUA, customUA)
	}

	t.Logf("Custom User-Agent: %s", capturedUA)
}

// TestUserAgentWithAppInfo tests WithAppInfo option
func TestUserAgentWithAppInfo(t *testing.T) {
	var capturedUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(
		server.URL,
		"test-token",
		WithRetryMax(0),
		WithAppInfo("terraform-provider-scalr", "3.9.0"),
	)

	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	// Should contain both app and client
	if !strings.Contains(capturedUA, "terraform-provider-scalr/3.9.0") {
		t.Errorf("User-Agent should contain 'terraform-provider-scalr/3.9.0', got: %s", capturedUA)
	}

	if !strings.Contains(capturedUA, "go-scalr") {
		t.Errorf("User-Agent should contain 'go-scalr', got: %s", capturedUA)
	}

	// App should come before client
	appIndex := strings.Index(capturedUA, "terraform-provider-scalr")
	clientIndex := strings.Index(capturedUA, "go-scalr")
	if appIndex > clientIndex {
		t.Errorf("App should come before client in User-Agent, got: %s", capturedUA)
	}

	t.Logf("App User-Agent: %s", capturedUA)
}

// TestUserAgentCanBeOverridden tests that custom headers can override User-Agent
func TestUserAgentCanBeOverridden(t *testing.T) {
	var capturedUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL, "test-token", WithRetryMax(0))

	// Pass User-Agent in custom headers (should override)
	customHeaders := map[string]string{
		"User-Agent": "OverriddenAgent/1.0.0",
	}

	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, customHeaders)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	if capturedUA != "OverriddenAgent/1.0.0" {
		t.Errorf("User-Agent should be overridden, got: %s", capturedUA)
	}

	t.Logf("Overridden User-Agent: %s", capturedUA)
}

// TestUserAgentPreservedInWithHeader tests that UserAgent is copied in WithHeader
func TestUserAgentPreservedInWithHeader(t *testing.T) {
	var capturedUA string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	originalClient := NewHTTPClient(
		server.URL,
		"test-token",
		WithRetryMax(0),
		WithAppInfo("myapp", "1.0.0"),
	)

	// Create new client with additional header
	newClient := originalClient.WithHeader("X-Custom", "value")

	_, err := newClient.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}

	// User-Agent should be preserved
	if !strings.Contains(capturedUA, "myapp/1.0.0") {
		t.Errorf("User-Agent should be preserved in WithHeader, got: %s", capturedUA)
	}

	if !strings.Contains(capturedUA, "go-scalr") {
		t.Errorf("User-Agent should contain go-scalr, got: %s", capturedUA)
	}

	t.Logf("Preserved User-Agent: %s", capturedUA)
}

func TestIsRetryableNetworkError(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		retryable bool
	}{
		{
			name:      "context canceled",
			err:       context.Canceled,
			retryable: false,
		},
		{
			name:      "context deadline exceeded",
			err:       context.DeadlineExceeded,
			retryable: false,
		},
		{
			name:      "DNS not found",
			err:       &net.DNSError{IsNotFound: true},
			retryable: false,
		},
		{
			name:      "DNS temporary",
			err:       &net.DNSError{IsTemporary: true},
			retryable: true,
		},
		{
			name:      "x509 certificate invalid",
			err:       x509.CertificateInvalidError{},
			retryable: false,
		},
		{
			name:      "x509 unknown authority",
			err:       x509.UnknownAuthorityError{},
			retryable: false,
		},
		{
			name:      "generic error is retryable",
			err:       errors.New("connection reset by peer"),
			retryable: true,
		},
		{
			name:      "wrapped context canceled",
			err:       &net.OpError{Err: context.Canceled},
			retryable: false,
		},
		{
			name:      "wrapped DNS not found",
			err:       &net.OpError{Err: &net.DNSError{IsNotFound: true}},
			retryable: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isRetryableNetworkError(tt.err)
			if got != tt.retryable {
				t.Errorf("isRetryableNetworkError(%v) = %v, want %v", tt.err, got, tt.retryable)
			}
		})
	}
}

// TestHTTPClientClose verifies that Close() does not panic and drains idle connections.
func TestHTTPClientClose(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data": {}}`))
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(0))
	resp, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	_ = resp.Body.Close()

	// Close must not panic; idle connection should be released.
	c.Close()
}

// TestHTTPClientMultiError verifies that all JSON:API errors are kept, in the message
// and as structured data, not just the first one.
func TestHTTPClientMultiError(t *testing.T) {
	body := `{"errors":[{"title":"first","detail":"d1"},{"title":"second","detail":"d2"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(0))
	_, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	msg := err.Error()
	if !strings.Contains(msg, "first") || !strings.Contains(msg, "second") {
		t.Errorf("expected both errors in message, got: %s", msg)
	}

	// Every JSON:API error is available as structured data.
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As(*APIError) failed for %T", err)
	}
	if len(apiErr.Errors) != 2 || apiErr.Errors[0].Detail != "d1" || apiErr.Errors[1].Detail != "d2" {
		t.Errorf("Errors = %+v, want both JSON:API errors", apiErr.Errors)
	}
}

// TestHTTPClientNonRetryableDNSError verifies that a permanent DNS error does not
// trigger retries — the client should fail immediately.
func TestHTTPClientNonRetryableDNSError(t *testing.T) {
	// Use an invalid domain that will produce a permanent DNS failure.
	client := NewHTTPClient("http://this.hostname.does.not.exist.invalid", "token",
		WithRetryMax(5),
		WithTimeout(5*time.Second),
		withSleepFunc(func(time.Duration) { t.Error("sleep called — retry happened unexpectedly") }),
	)
	_, err := client.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// TestResponseBodyReadableAfterDo guards against cancelling the attempt's context when Do
// returns: the caller must be able to read a body larger than the transport's buffers.
func TestResponseBodyReadableAfterDo(t *testing.T) {
	const size = 2 << 20
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", size))
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(0))
	resp, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		t.Fatalf("read body after %d bytes: %v", n, err)
	}
	if n != size {
		t.Errorf("read %d bytes, want %d", n, size)
	}
}

// TestTimeoutCoversBodyRead checks that WithTimeout bounds reading the body, not only
// receiving the headers.
func TestTimeoutCoversBodyRead(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush() //nolint:forcetypeassert // httptest's ResponseWriter is a Flusher
		<-release                // stall mid-body
	}))
	defer server.Close()
	defer close(release)

	c := NewHTTPClient(server.URL, "token", WithTimeout(50*time.Millisecond), WithRetryMax(0))
	resp, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if _, err := io.ReadAll(resp.Body); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("read error = %v, want context.DeadlineExceeded", err)
	}
}

// TestAttemptTimeoutIsRetried checks that WithTimeout applies per attempt: an attempt that
// times out is retried with a fresh limit.
func TestAttemptTimeoutIsRetried(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			<-r.Context().Done() // first attempt hangs until the client gives up
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token",
		WithTimeout(50*time.Millisecond),
		WithRetryMax(1),
		withSleepFunc(func(time.Duration) {}),
	)
	resp, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if n := calls.Load(); n != 2 {
		t.Errorf("server saw %d attempts, want 2", n)
	}
}

// TestRetryBackoffRespectsContext checks that cancelling the caller's context interrupts
// the wait between retries instead of sleeping it out.
func TestRetryBackoffRespectsContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(3))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	_, err := c.Do(ctx, http.MethodGet, "/test", nil, nil)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf(
			"Do returned after %v; the 30s Retry-After outlasts the deadline, so it should give up at once",
			elapsed,
		)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	if !errors.Is(err, ErrTooManyRequests) {
		t.Errorf("error = %v, want it to keep the last attempt's ErrTooManyRequests", err)
	}
}

// TestRetryBackoffCancelledKeepsLastError checks that a context ended during the wait
// before a retry returns the context's error together with the last attempt's.
func TestRetryBackoffCancelledKeepsLastError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewHTTPClient(server.URL, "token",
		WithRetryMax(3),
		WithRetryServerErrors(true),
		withSleepFunc(func(time.Duration) { cancel() }),
	)

	_, err := c.Do(ctx, http.MethodGet, "/test", nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if !errors.Is(err, ErrServerError) {
		t.Errorf("error = %v, want it to keep the last attempt's ErrServerError", err)
	}
}

// TestNegativeRetryMaxSendsOnce checks that a negative retry count disables retries
// instead of sending nothing.
func TestNegativeRetryMaxSendsOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(-1))
	_, err := c.Do(context.Background(), http.MethodGet, "/test", nil, nil)
	if !errors.Is(err, ErrTooManyRequests) {
		t.Errorf("error = %v, want ErrTooManyRequests", err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("server got %d requests, want 1", n)
	}
}

// dropConnection closes the connection without responding, after the request has
// reached the server: the client can't tell whether it was applied.
func dropConnection(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Fatal("ResponseWriter does not support hijacking")
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		t.Fatalf("hijack: %v", err)
	}
	_ = conn.Close()
}

// TestNetworkErrorRetryByMethod checks that a request that reached the server and then
// lost its connection is retried only for idempotent methods.
func TestNetworkErrorRetryByMethod(t *testing.T) {
	tests := []struct {
		method       string
		wantAttempts int32
	}{
		{http.MethodGet, 3},
		{http.MethodPut, 3},
		{http.MethodDelete, 3},
		{http.MethodPost, 1},
		{http.MethodPatch, 1},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				dropConnection(t, w)
			}))
			defer server.Close()

			c := NewHTTPClient(server.URL, "token", WithRetryMax(2), withSleepFunc(func(time.Duration) {}))
			if _, err := c.Do(context.Background(), tt.method, "/test", nil, nil); err == nil {
				t.Fatal("expected an error")
			}
			if got := attempts.Load(); got != tt.wantAttempts {
				t.Errorf("server saw %d attempts, want %d", got, tt.wantAttempts)
			}
		})
	}
}

// TestDialErrorRetriedForAnyMethod checks that a request that never reached the server
// (failed to connect) is retried even when it isn't idempotent.
func TestDialErrorRetriedForAnyMethod(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	var dials atomic.Int32
	dialer := &net.Dialer{}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if dials.Add(1) == 1 {
				return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("connection refused")}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
	c := NewHTTPClient(server.URL, "token",
		WithHTTPClient(&http.Client{Transport: transport}),
		WithRetryMax(2),
		withSleepFunc(func(time.Duration) {}),
	)

	resp, err := c.Do(context.Background(), http.MethodPost, "/test", map[string]string{"name": "x"}, nil)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if got := requests.Load(); got != 1 {
		t.Errorf("server saw %d requests, want 1", got)
	}
	if got := dials.Load(); got != 2 {
		t.Errorf("dialed %d times, want 2", got)
	}
}

// TestNonIdempotentAttemptTimeoutNotRetried checks that a POST whose attempt timed out
// (it may have been applied) is not sent again.
func TestNonIdempotentAttemptTimeoutNotRetried(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		// The server only notices the client hanging up once the body has been read.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token",
		WithTimeout(50*time.Millisecond),
		WithRetryMax(2),
		withSleepFunc(func(time.Duration) {}),
	)
	_, err := c.Do(context.Background(), http.MethodPost, "/test", map[string]string{"name": "x"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("server saw %d attempts, want 1", got)
	}
}

// TestServerErrorRetryByMethod checks that 5xx responses are retried (when enabled) only
// for idempotent methods, and that the error keeps its type and status either way.
func TestServerErrorRetryByMethod(t *testing.T) {
	tests := []struct {
		method       string
		wantAttempts int32
	}{
		{http.MethodGet, 3},
		{http.MethodPost, 1},
		{http.MethodPatch, 1},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(
					w,
					`{"errors": [{"status": "503", "title": "Unavailable", "detail": "maintenance"}]}`,
				)
			}))
			defer server.Close()

			c := NewHTTPClient(server.URL, "token",
				WithRetryMax(2),
				WithRetryServerErrors(true),
				withSleepFunc(func(time.Duration) {}),
			)
			_, err := c.Do(context.Background(), tt.method, "/test", nil, nil)

			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("errors.As(*APIError) failed for %T: %v", err, err)
			}
			if apiErr.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("StatusCode = %d, want 503", apiErr.StatusCode)
			}
			if !errors.Is(err, ErrServerError) {
				t.Errorf("errors.Is(ErrServerError) = false for %v", err)
			}
			if !strings.Contains(err.Error(), "maintenance") {
				t.Errorf("error %q lost the JSON:API detail", err)
			}
			if got := attempts.Load(); got != tt.wantAttempts {
				t.Errorf("server saw %d attempts, want %d", got, tt.wantAttempts)
			}
		})
	}
}

// TestRetriesExhaustedKeepTypedError checks that the last rate-limit response is returned
// as an *APIError with its JSON:API errors and Retry-After once retries run out.
func TestRetriesExhaustedKeepTypedError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"errors": [{"status": "429", "title": "Too Many Requests", "detail": "slow down"}]}`)
	}))
	defer server.Close()

	c := NewHTTPClient(server.URL, "token", WithRetryMax(1), withSleepFunc(func(time.Duration) {}))
	_, err := c.Do(context.Background(), http.MethodPost, "/test", nil, nil)

	if !errors.Is(err, ErrTooManyRequests) {
		t.Errorf("errors.Is(ErrTooManyRequests) = false for %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As(*APIError) failed for %T: %v", err, err)
	}
	if apiErr.RetryAfter != 7*time.Second {
		t.Errorf("RetryAfter = %v, want 7s", apiErr.RetryAfter)
	}
	if len(apiErr.Errors) != 1 || apiErr.Errors[0].Detail != "slow down" {
		t.Errorf("Errors = %+v, want the JSON:API error with detail %q", apiErr.Errors, "slow down")
	}
}
