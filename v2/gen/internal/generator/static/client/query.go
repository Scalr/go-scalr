package client

import "strings"

// Desc returns the descending form of a sort value, e.g. Desc(workspace.ListWorkspacesSortName)
// sorts by name in descending order.
func Desc[T ~string](v T) T {
	return "-" + v
}

// JoinValues joins the values of a multi-value query parameter with commas, as JSON:API
// expects for sort and include.
func JoinValues[T ~string](values []T) string {
	s := make([]string, len(values))
	for i, v := range values {
		s[i] = string(v)
	}
	return strings.Join(s, ",")
}
