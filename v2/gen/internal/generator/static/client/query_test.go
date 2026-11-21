package client

import "testing"

type testSort string

func TestDesc(t *testing.T) {
	if got := Desc(testSort("name")); got != "-name" {
		t.Errorf("Desc(name) = %q, want -name", got)
	}
}

func TestJoinValues(t *testing.T) {
	tests := []struct {
		in   []testSort
		want string
	}{
		{nil, ""},
		{[]testSort{"name"}, "name"},
		{[]testSort{"name", Desc(testSort("created-at"))}, "name,-created-at"},
	}
	for _, tt := range tests {
		if got := JoinValues(tt.in); got != tt.want {
			t.Errorf("JoinValues(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
