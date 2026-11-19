package client

import (
	"encoding/json"
	"fmt"
)

// JSONAPIError represents a JSON:API error object
type JSONAPIError struct {
	Title  string              `json:"title"`
	Status string              `json:"status"`
	Detail string              `json:"detail"`
	Source *JSONAPIErrorSource `json:"source"`
	Code   string              `json:"code"`
}

// JSONAPIErrorSource represents the source of a JSON:API error
type JSONAPIErrorSource struct {
	Pointer   string `json:"pointer"`
	Parameter string `json:"parameter"`
}

// Error implements the error interface
func (e *JSONAPIError) Error() string {
	msg := e.Title
	if e.Detail != "" {
		msg = fmt.Sprintf("%s: %s", e.Title, e.Detail)
	}
	if e.Source != nil && e.Source.Pointer != "" {
		msg = fmt.Sprintf("%s (%s)", msg, e.Source.Pointer)
	}
	return msg
}

// jsonapiDocument represents a JSON:API document
type jsonapiDocument struct {
	Data     json.RawMessage   `json:"data"`
	Included []json.RawMessage `json:"included"`
	Meta     json.RawMessage   `json:"meta"`
	Errors   []*JSONAPIError   `json:"errors"`
}
