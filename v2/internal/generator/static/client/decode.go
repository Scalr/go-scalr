package client

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"
)

// DecodeJSON decodes a JSON or JSON:API response body into v. A response that isn't JSON,
// e.g. CSV requested through a format parameter or an HTML page from a proxy, fails with
// a clear error instead of a JSON syntax error.
func DecodeJSON(resp *http.Response, v any) error {
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
			return fmt.Errorf("unexpected response content type %q, want JSON", ct)
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}
