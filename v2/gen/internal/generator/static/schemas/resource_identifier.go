// Package schemas holds the Scalr API's resources and the request and response types of its
// operations.
package schemas

// ResourceIdentifier is a related resource of a type the API publishes no schema for.
// Only its identity is known.
type ResourceIdentifier struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}
