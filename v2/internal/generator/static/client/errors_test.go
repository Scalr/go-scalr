package client

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAPIErrorMessage(t *testing.T) {
	tests := []struct {
		name string
		err  *APIError
		want string
	}{
		{
			name: "JSON:API errors",
			err: &APIError{
				StatusCode: http.StatusUnprocessableEntity,
				Method:     http.MethodPatch,
				Path:       "/workspaces/ws-1",
				Errors: []JSONAPIError{
					{
						Title:  "Invalid value",
						Detail: "name is required",
						Source: &JSONAPIErrorSource{Pointer: "/data/attributes/name"},
					},
					{Title: "Invalid value", Detail: "bad priority"},
				},
			},
			want: "PATCH /workspaces/ws-1: 422 Unprocessable Entity: " +
				"Invalid value: name is required (/data/attributes/name); Invalid value: bad priority",
		},
		{
			name: "non-JSON:API body is collapsed onto one line",
			err: &APIError{
				StatusCode: http.StatusBadGateway,
				Method:     http.MethodGet,
				Path:       "/workspaces",
				Body:       "<html>\n  <h1>Bad gateway</h1>\n</html>\n",
			},
			want: "GET /workspaces: 502 Bad Gateway: <html> <h1>Bad gateway</h1> </html>",
		},
		{
			name: "long body is truncated",
			err: &APIError{
				StatusCode: http.StatusInternalServerError,
				Method:     http.MethodGet,
				Path:       "/x",
				Body:       strings.Repeat("a", 1000),
			},
			want: "GET /x: 500 Internal Server Error: " + strings.Repeat("a", maxBodyInMessage) + "…",
		},
		{
			name: "retry after",
			err: &APIError{
				StatusCode: http.StatusTooManyRequests,
				Method:     http.MethodGet,
				Path:       "/x",
				RetryAfter: 30 * time.Second,
			},
			want: "GET /x: 429 Too Many Requests (retry after 30s)",
		},
		{
			name: "status only",
			err:  &APIError{StatusCode: http.StatusNotFound},
			want: "404 Not Found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error()\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}
}

func TestAPIErrorIs(t *testing.T) {
	sentinels := []error{
		ErrBadRequest, ErrUnauthorized, ErrForbidden, ErrNotFound,
		ErrConflict, ErrUnprocessableEntity, ErrTooManyRequests, ErrServerError,
	}
	tests := []struct {
		status int
		want   error // the only sentinel that must match; nil for none
	}{
		{http.StatusBadRequest, ErrBadRequest},
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusConflict, ErrConflict},
		{http.StatusUnprocessableEntity, ErrUnprocessableEntity},
		{http.StatusTooManyRequests, ErrTooManyRequests},
		{http.StatusInternalServerError, ErrServerError},
		{http.StatusServiceUnavailable, ErrServerError},
		{http.StatusTeapot, nil},
		{http.StatusPreconditionFailed, nil},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			// Matching must also work through wrapping, as callers see errors after retries.
			err := fmt.Errorf("request failed after 2 retries: %w", &APIError{StatusCode: tt.status})
			for _, s := range sentinels {
				if got, want := errors.Is(err, s), errors.Is(s, tt.want); got != want {
					t.Errorf("errors.Is(%v) = %v, want %v", s, got, want)
				}
			}
		})
	}
}

func TestAPIErrorAs(t *testing.T) {
	src := &APIError{
		StatusCode: http.StatusUnprocessableEntity,
		Errors: []JSONAPIError{
			{Title: "Invalid value", Source: &JSONAPIErrorSource{Pointer: "/data/attributes/name"}},
		},
		Header: http.Header{"X-Request-Id": {"req-1"}},
	}
	err := fmt.Errorf("context: %w", src)

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("errors.As(*APIError) failed for %T", err)
	}
	if apiErr.Errors[0].Source.Pointer != "/data/attributes/name" {
		t.Errorf("Source.Pointer = %q", apiErr.Errors[0].Source.Pointer)
	}
	if got := apiErr.Header.Get("X-Request-Id"); got != "req-1" {
		t.Errorf("X-Request-Id = %q", got)
	}
}
