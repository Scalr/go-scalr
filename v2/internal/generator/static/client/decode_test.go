package client

import (
	"io"
	"net/http"
	"strings"
	"testing"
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
