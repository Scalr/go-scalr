package client

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTPClient handles HTTP requests
type HTTPClient struct {
	baseURL           string
	token             string
	httpClient        *http.Client
	retryMax          int
	timeout           time.Duration
	defaultHeaders    map[string]string
	retryServerErrors bool
	logger            Logger
	userAgent         string
	sleep             func(context.Context, time.Duration) error // Waits between retries; replaced in tests
}

// HTTPClientOption is a functional option for configuring an HTTPClient.
type HTTPClientOption func(*HTTPClient)

// WithRetryMax sets the maximum number of retries. Default: 5
func WithRetryMax(n int) HTTPClientOption {
	return func(c *HTTPClient) {
		c.retryMax = n
	}
}

// WithRetryServerErrors enables retrying on 5xx server errors (in addition to 429)
func WithRetryServerErrors(retry bool) HTTPClientOption {
	return func(c *HTTPClient) {
		c.retryServerErrors = retry
	}
}

// WithLogger sets a custom logger for the HTTP client
func WithLogger(logger Logger) HTTPClientOption {
	return func(c *HTTPClient) {
		c.logger = logger
	}
}

// WithTimeout sets the time limit for a single attempt of a request, from sending it
// until its response body is closed. Each retry gets a fresh limit; use the context
// passed to the operation to bound the call as a whole. Zero means no limit. Default: 30 seconds
func WithTimeout(timeout time.Duration) HTTPClientOption {
	return func(c *HTTPClient) {
		c.timeout = timeout
	}
}

// WithHTTPClient sets a custom HTTP client
func WithHTTPClient(client *http.Client) HTTPClientOption {
	return func(c *HTTPClient) {
		c.httpClient = client
	}
}

// WithHeaders sets custom headers to be included in all requests
func WithHeaders(headers map[string]string) HTTPClientOption {
	return func(c *HTTPClient) {
		if c.defaultHeaders == nil {
			c.defaultHeaders = make(map[string]string)
		}
		for k, v := range headers {
			c.defaultHeaders[k] = v
		}
	}
}

// WithUserAgent sets a custom User-Agent header.
// This replaces the default User-Agent.
// For appending application info to the default User-Agent, use WithAppInfo instead.
func WithUserAgent(userAgent string) HTTPClientOption {
	return func(c *HTTPClient) {
		c.userAgent = userAgent
	}
}

// WithAppInfo appends application information to the User-Agent header.
// This is the preferred way for applications to identify themselves
// and preserve the go-scalr client information.
//
// Example:
//
//	WithAppInfo("terraform-provider-scalr", "v3.9.0")
//	Result: "terraform-provider-scalr/v3.9.0 go-scalr/v2.0.0-rc1 (Go 1.24; darwin/arm64)"
func WithAppInfo(appName, appVersion string) HTTPClientOption {
	return func(c *HTTPClient) {
		c.userAgent = UserAgentWithApp(appName, appVersion)
	}
}

// withSleepFunc replaces the wait between retries with fn (for testing only - not exported).
// The wait still reports a cancelled context.
func withSleepFunc(fn func(time.Duration)) HTTPClientOption {
	return func(c *HTTPClient) {
		c.sleep = func(ctx context.Context, d time.Duration) error {
			fn(d)
			return ctx.Err()
		}
	}
}

// sleepContext waits for d or until ctx is done, whichever comes first.
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// NewHTTPClient creates a new HTTP client
func NewHTTPClient(baseURL, token string, opts ...HTTPClientOption) *HTTPClient {
	// Clone the default transport and raise MaxIdleConnsPerHost to match MaxIdleConns.
	// Because this client talks to a single host, the default cap of 2 idle connections per host
	// would cause connection thrashing under concurrent use.
	//nolint:forcetypeassert // DefaultTransport is always *http.Transport; this is a well-known Go idiom.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = transport.MaxIdleConns

	client := &HTTPClient{
		baseURL:        baseURL,
		token:          token,
		retryMax:       5,
		timeout:        30 * time.Second,
		httpClient:     &http.Client{Transport: transport},
		defaultHeaders: make(map[string]string),
		logger:         NewNoOpLogger(), // Default: no logging
		userAgent:      UserAgent(),     // Default User-Agent
		sleep:          sleepContext,
	}

	for _, opt := range opts {
		opt(client)
	}

	// Do NOT set httpClient.Timeout: it may belong to the caller (WithHTTPClient).
	// The timeout is applied per attempt as a context deadline in Do instead, so
	// timeouts surface as context.DeadlineExceeded.

	return client
}

// Close releases idle connections held by the underlying transport.
// Call this when the client is no longer needed to free resources promptly.
func (c *HTTPClient) Close() {
	c.httpClient.CloseIdleConnections()
}

// WithHeader creates a new HTTPClient with an additional default header
func (c *HTTPClient) WithHeader(key, value string) *HTTPClient {
	newClient := &HTTPClient{
		baseURL:           c.baseURL,
		token:             c.token,
		retryMax:          c.retryMax,
		timeout:           c.timeout,
		httpClient:        c.httpClient,
		defaultHeaders:    make(map[string]string),
		retryServerErrors: c.retryServerErrors,
		logger:            c.logger,
		userAgent:         c.userAgent,
		sleep:             c.sleep,
	}

	// Copy existing default headers
	for k, v := range c.defaultHeaders {
		newClient.defaultHeaders[k] = v
	}

	// Add new header
	newClient.defaultHeaders[key] = value

	return newClient
}

// Do performs a request with the given HTTP method. A nil body sends no request body.
// Generated operations call Do with the method from the OpenAPI spec, so the method
// sent always matches the spec, whether or not the operation has a request body.
func (c *HTTPClient) Do(
	ctx context.Context,
	method, path string,
	body interface{},
	headers map[string]string,
) (*http.Response, error) {
	url := c.baseURL + path

	// Log request start
	c.logger.Debug("Starting HTTP request",
		"method", method,
		"path", path,
		"url", sanitizeURL(url),
	)

	// Marshal the body once; retries reuse the same bytes.
	var marshaledBody []byte
	var bodyReader io.Reader
	if body != nil {
		var err error
		marshaledBody, err = json.Marshal(body)
		if err != nil {
			c.logger.Error("Failed to marshal request body",
				"error", err,
				"method", method,
				"path", path,
			)
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(marshaledBody)

		c.logger.Debug("Request body prepared",
			"method", method,
			"path", path,
			"bodySize", len(marshaledBody),
		)
	}

	var lastErr error            // why the last attempt failed; returned once retries run out
	var lastStatusCode int       // status of the last retried response, for logging
	var retryAfter time.Duration // server-requested delay before the next attempt

	for attempt := 0; attempt <= c.retryMax; attempt++ {
		if attempt > 0 {
			var backoff time.Duration
			if retryAfter > 0 {
				// Honour the server's requested delay
				backoff = retryAfter
				retryAfter = 0
			} else {
				// Exponential backoff with jitter: base * 2^attempt + jitter
				// e.g., attempt 1: 1-2s, attempt 2: 2-4s, attempt 3: 4-8s
				base := time.Second
				maxBackoff := base * time.Duration(math.Pow(2, float64(attempt)))
				jitter := time.Duration(rand.Int63n(int64(maxBackoff)))
				backoff = maxBackoff + jitter

				// Cap backoff at 32 seconds
				if backoff > 32*time.Second {
					backoff = 32*time.Second + time.Duration(rand.Int63n(int64(time.Second)))
				}
			}

			// Log retry attempt
			c.logger.Warn("Retrying HTTP request",
				"attempt", attempt,
				"maxRetries", c.retryMax,
				"method", method,
				"path", path,
				"lastStatus", lastStatusCode,
				"backoff", backoff.String(),
			)

			if err := c.sleep(ctx, backoff); err != nil {
				c.logger.Error("Request cancelled during retry backoff",
					"method", method,
					"path", path,
					"error", err,
				)
				return nil, err
			}

			// Reset body reader for retry (reuse already-marshaled bytes)
			if marshaledBody != nil {
				bodyReader = bytes.NewReader(marshaledBody)
			}
		}

		// Each attempt gets its own deadline. It is released when the response body is
		// closed (success), or before Do moves on (error or retry).
		attemptCtx, cancel := c.attemptContext(ctx)

		req, err := http.NewRequestWithContext(attemptCtx, method, url, bodyReader)
		if err != nil {
			cancel()
			c.logger.Error("Failed to create HTTP request",
				"error", err,
				"method", method,
				"path", path,
			)
			return nil, fmt.Errorf("failed to create request: %w", err)
		}

		// Set default headers
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("User-Agent", c.userAgent)
		// Defaults to JSON:API content type. Some operations may override this if needed.
		req.Header.Set("Content-Type", "application/vnd.api+json")
		req.Header.Set("Accept", "application/vnd.api+json")

		// Set client default headers
		for key, value := range c.defaultHeaders {
			req.Header.Set(key, value)
		}

		// Set custom headers (can override default headers)
		for key, value := range headers {
			req.Header.Set(key, value)
		}

		c.logger.Debug("Sending HTTP request",
			"method", method,
			"path", path,
		)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			cancel()
			// The caller's context ended: never retry.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !c.shouldRetryNetworkError(method, err) {
				c.logger.Error("Non-retryable network error",
					"error", err,
					"method", method,
					"path", path,
				)
				return nil, fmt.Errorf("request failed: %w", err)
			}
			lastErr = err
			c.logger.Error("HTTP request failed",
				"error", err,
				"method", method,
				"path", path,
				"attempt", attempt,
			)
			continue
		}

		c.logger.Debug("Received HTTP response",
			"method", method,
			"path", path,
			"status", resp.StatusCode,
			"statusText", resp.Status,
		)

		if resp.StatusCode >= 400 {
			// Decoding reads and closes the body, so the connection can be reused.
			apiErr := c.responseError(resp)
			cancel()

			if c.shouldRetry(method, resp.StatusCode) {
				lastErr = apiErr
				lastStatusCode = resp.StatusCode
				if resp.StatusCode == http.StatusTooManyRequests {
					retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
				}
				c.logger.Warn("Retryable error response",
					"method", method,
					"path", path,
					"status", resp.StatusCode,
					"retryAfter", retryAfter.String(),
					"error", apiErr,
				)
				continue
			}

			c.logger.Error("HTTP request returned error",
				"method", method,
				"path", path,
				"status", resp.StatusCode,
				"error", apiErr,
			)
			return nil, apiErr
		}

		c.logger.Info("HTTP request completed successfully",
			"method", method,
			"path", path,
			"status", resp.StatusCode,
			"attempts", attempt+1,
		)

		resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
		return resp, nil
	}

	// All retries exhausted
	c.logger.Error("HTTP request failed after all retries",
		"method", method,
		"path", path,
		"maxRetries", c.retryMax,
		"lastError", lastErr,
		"lastStatus", lastStatusCode,
	)

	// lastErr keeps the type of the last failure (e.g. *TooManyRequestsError, *HTTPError)
	// so callers can still match it with errors.Is/As.
	return nil, fmt.Errorf("request failed after %d retries: %w", c.retryMax, lastErr)
}

// responseError reads (up to 1 MiB) and closes an error response body and maps it
// to a typed error by status code, keeping every JSON:API error from the body.
func (c *HTTPClient) responseError(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return &HTTPError{
			StatusCode: resp.StatusCode,
			Message:    "failed to read error response",
			Err:        err,
		}
	}

	var doc JSONAPIDocument
	var underlyingErr error
	message := string(bodyBytes)
	if err := json.Unmarshal(bodyBytes, &doc); err == nil && len(doc.Errors) > 0 {
		msgs := make([]string, len(doc.Errors))
		errs := make([]error, len(doc.Errors))
		for i, e := range doc.Errors {
			msgs[i] = e.Error()
			errs[i] = e
		}
		message = strings.Join(msgs, "; ")
		underlyingErr = errors.Join(errs...)
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return &UnauthorizedError{Message: message, StatusCode: resp.StatusCode, Err: underlyingErr}
	case http.StatusForbidden:
		return &ForbiddenError{Message: message, StatusCode: resp.StatusCode, Err: underlyingErr}
	case http.StatusNotFound:
		return &NotFoundError{Message: message, StatusCode: resp.StatusCode, Err: underlyingErr}
	case http.StatusConflict:
		return &ConflictError{Message: message, StatusCode: resp.StatusCode, Err: underlyingErr}
	case http.StatusUnprocessableEntity:
		return &UnprocessableEntityError{Message: message, StatusCode: resp.StatusCode, Err: underlyingErr}
	case http.StatusTooManyRequests:
		return &TooManyRequestsError{
			Message:    message,
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Err:        underlyingErr,
		}
	default:
		return &HTTPError{StatusCode: resp.StatusCode, Message: message, Err: underlyingErr}
	}
}

// attemptContext derives the context for a single attempt, bounded by the client timeout.
func (c *HTTPClient) attemptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return context.WithCancel(ctx)
}

// cancelOnClose releases an attempt's context once the caller closes the response body,
// so the attempt timeout keeps covering the body read and nothing outlives the response.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

// Close closes the body and releases the attempt's context.
func (b *cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// isRetryableNetworkError returns true if the error is a transient network condition
// worth retrying. Permanent failures (DNS not found, TLS certificate errors) return
// false so the caller gets an immediate result instead of waiting through backoff.
func isRetryableNetworkError(err error) bool {
	// Context cancellation/deadline exceeded is never retryable.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// DNS errors: only retry if the resolver itself says it's temporary.
	// A not-found or authoritative NXDOMAIN will never succeed on retry.
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.Temporary()
	}
	// TLS certificate errors are permanent — retrying won't fix an invalid cert.
	var certInvalid x509.CertificateInvalidError
	if errors.As(err, &certInvalid) {
		return false
	}
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return false
	}
	// All other network errors (connection reset, brief timeout, etc.) are
	// treated as transient and worth retrying.
	return true
}

// parseRetryAfter parses the Retry-After header value and returns the duration to wait.
// Supports both integer (seconds) and HTTP-date formats per RFC 7231.
// Returns 0 if the header is absent, malformed, or in the past.
func parseRetryAfter(header string) time.Duration {
	if header == "" {
		return 0
	}
	// Try integer format first (number of seconds)
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	// Try HTTP-date format
	if t, err := http.ParseTime(header); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

// shouldRetry reports whether an error response is worth retrying.
// A 429 means the server rejected the request without processing it, so it is safe
// to retry for any method. A 5xx may come after the server applied the request, so
// it is retried (when enabled) only for idempotent methods.
func (c *HTTPClient) shouldRetry(method string, statusCode int) bool {
	switch {
	case statusCode == http.StatusTooManyRequests:
		return true
	case statusCode >= 500:
		return c.retryServerErrors && isIdempotent(method)
	default:
		return false
	}
}

// shouldRetryNetworkError reports whether a failed attempt is worth retrying.
// The error must be transient (an attempt timeout or a retryable network error), and the
// retry must be safe: the method is idempotent, or the request never reached the server.
func (c *HTTPClient) shouldRetryNetworkError(method string, err error) bool {
	transient := errors.Is(err, context.DeadlineExceeded) || isRetryableNetworkError(err)
	return transient && (isIdempotent(method) || isDialError(err))
}

// isIdempotent reports whether repeating a request with this method has the same effect
// as sending it once. It follows net/http, which retries only these methods on its own.
func isIdempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

// isDialError reports whether err happened while connecting, i.e. before any part
// of the request was sent.
func isDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}
