package client

import (
	"encoding/json"
	"fmt"
	"io"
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

// maxDrain is how much of an unread response body CloseBody reads before closing it.
// Past that, opening a new connection is cheaper than reading the rest.
const maxDrain = 64 << 10

// CloseBody reads what is left of a response body (up to 64 KiB) and closes it, so the
// connection can be reused for the next request.
func CloseBody(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxDrain))
	_ = body.Close()
}
