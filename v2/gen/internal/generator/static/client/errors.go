// Package client provides the HTTP client and error types for the Scalr API.
package client

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Sentinel errors for classes of API errors. Match them with errors.Is:
//
//	if errors.Is(err, client.ErrNotFound) { ... }
//
// Every non-2xx response is returned as an *APIError, which matches the sentinel for its status.
var (
	// ErrBadRequest matches a 400 Bad Request response.
	ErrBadRequest = errors.New("bad request")

	// ErrUnauthorized matches a 401 Unauthorized response.
	ErrUnauthorized = errors.New("unauthorized")

	// ErrForbidden matches a 403 Forbidden response.
	ErrForbidden = errors.New("forbidden")

	// ErrNotFound matches a 404 Not Found response.
	ErrNotFound = errors.New("not found")

	// ErrConflict matches a 409 Conflict response.
	ErrConflict = errors.New("conflict")

	// ErrUnprocessableEntity matches a 422 Unprocessable Entity response.
	ErrUnprocessableEntity = errors.New("unprocessable entity")

	// ErrTooManyRequests matches a 429 Too Many Requests response.
	ErrTooManyRequests = errors.New("too many requests")

	// ErrServerError matches any 5xx response.
	ErrServerError = errors.New("server error")
)

// ErrNoContent is returned by operations that return content when the server answered
// 204 No Content instead, e.g. a run log that isn't available yet.
var ErrNoContent = errors.New("no content")

// APIError is returned for any non-2xx response from the API.
//
// Use errors.Is with the sentinels above to check the kind of error, and errors.As to
// get the details:
//
//	var apiErr *client.APIError
//	if errors.As(err, &apiErr) {
//		for _, e := range apiErr.Errors {
//			log.Printf("%s: %s", e.Source.Pointer, e.Detail)
//		}
//	}
type APIError struct {
	// StatusCode is the HTTP status code of the response.
	StatusCode int
	// Method is the HTTP method of the request, e.g. "GET".
	Method string
	// Path is the request path relative to the API base URL, without the query string.
	Path string
	// Errors holds every JSON:API error object from the response body.
	// It is empty when the body is not a JSON:API error document.
	Errors []JSONAPIError
	// Body is the raw response body (at most 1 MiB) when it is not a JSON:API error
	// document, e.g. an HTML page from a proxy. It is empty otherwise.
	Body string
	// Header holds the response headers, e.g. request IDs and rate-limit headers.
	Header http.Header
	// RetryAfter is the delay requested by the Retry-After header; zero if absent.
	RetryAfter time.Duration
}

// maxBodyInMessage limits how much of a non-JSON:API body Error includes.
const maxBodyInMessage = 256

// Error formats the request, the status and the error details, e.g.
//
//	GET /workspaces/ws-1: 404 Not Found: Not found: Workspace ws-1 not found
func (e *APIError) Error() string {
	var b strings.Builder
	if e.Method != "" || e.Path != "" {
		fmt.Fprintf(&b, "%s %s: ", e.Method, e.Path)
	}
	fmt.Fprintf(&b, "%d %s", e.StatusCode, http.StatusText(e.StatusCode))

	switch {
	case len(e.Errors) > 0:
		msgs := make([]string, len(e.Errors))
		for i := range e.Errors {
			msgs[i] = e.Errors[i].Error()
		}
		b.WriteString(": ")
		b.WriteString(strings.Join(msgs, "; "))
	case e.Body != "":
		body := strings.Join(strings.Fields(e.Body), " ")
		if len(body) > maxBodyInMessage {
			body = body[:maxBodyInMessage] + "…"
		}
		b.WriteString(": ")
		b.WriteString(body)
	}
	if e.RetryAfter > 0 {
		fmt.Fprintf(&b, " (retry after %s)", e.RetryAfter)
	}
	return b.String()
}

// Is reports whether the error matches target, one of the sentinel errors of this package.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrBadRequest:
		return e.StatusCode == http.StatusBadRequest
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case ErrForbidden:
		return e.StatusCode == http.StatusForbidden
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound
	case ErrConflict:
		return e.StatusCode == http.StatusConflict
	case ErrUnprocessableEntity:
		return e.StatusCode == http.StatusUnprocessableEntity
	case ErrTooManyRequests:
		return e.StatusCode == http.StatusTooManyRequests
	case ErrServerError:
		return e.StatusCode >= 500 && e.StatusCode <= 599
	default:
		return false
	}
}
