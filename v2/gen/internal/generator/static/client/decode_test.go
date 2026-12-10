package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDecodeJSON(t *testing.T) {
	tests := []struct {
		contentType string
		wantErr     string
	}{
		{"application/vnd.api+json", ""},
		{"application/json; charset=utf-8", ""},
		{"application/problem+json", ""},
		{"", ""}, // servers that omit the header are trusted
		{"text/csv", `unexpected response content type "text/csv"`},
		{"text/html; charset=utf-8", "unexpected response content type"},
	}
	for _, tt := range tests {
		t.Run(tt.contentType, func(t *testing.T) {
			resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"name": "x"}`))}
			if tt.contentType != "" {
				resp.Header.Set("Content-Type", tt.contentType)
			}
			var v struct{ Name string }
			err := DecodeJSON(resp, &v)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("DecodeJSON: %v", err)
			case tt.wantErr == "" && v.Name != "x":
				t.Errorf("Name = %q, want x", v.Name)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// TestCloseBodyReusesConnection checks that closing a body the caller didn't read to the
// end still lets the next request reuse the connection.
func TestCloseBodyReusesConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// A chunked body whose tail arrives after the JSON value: the decoder returns
		// before reading it, so only draining reaches the end of the body.
		_, _ = io.WriteString(w, `{"name": "x"}`)
		_ = http.NewResponseController(w).Flush()
		time.Sleep(20 * time.Millisecond)
		_, _ = io.WriteString(w, "\n")
	}))
	defer server.Close()

	var conns atomic.Int32
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if !info.Reused {
			conns.Add(1)
		}
	}}
	ctx := httptrace.WithClientTrace(context.Background(), trace)
	c := NewHTTPClient(server.URL, "token", WithRetryMax(0))
	for range 3 {
		resp, err := c.Do(ctx, http.MethodGet, "/", nil, nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		var v struct{ Name string }
		if err := DecodeJSON(resp, &v); err != nil {
			t.Fatalf("DecodeJSON: %v", err)
		}
		CloseBody(resp.Body)
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("opened %d connections, want 1 reused for all requests", n)
	}
}

func TestCloseBodyStopsAtLimit(t *testing.T) {
	body := &countingReader{r: strings.NewReader(strings.Repeat("x", 2*maxDrain))}
	CloseBody(body)
	if body.n > maxDrain {
		t.Errorf("read %d bytes, want at most %d", body.n, maxDrain)
	}
	if !body.closed {
		t.Error("body not closed")
	}
}

type countingReader struct {
	r      io.Reader
	n      int
	closed bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func (c *countingReader) Close() error {
	c.closed = true
	return nil
}
