package jsonapi

import (
	"encoding/json"
	"testing"

	"github.com/scalr/go-scalr/v2/gen/internal/generator/static/value"
)

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRelationshipObjects(t *testing.T) {
	tests := []struct {
		name string
		got  any
		want string
	}{
		{"to-one", ToOne("environments", value.Set("env-1")), `{"data":{"type":"environments","id":"env-1"}}`},
		{"to-one null", ToOne("environments", value.Null[string]()), `{"data":null}`},
		{
			"to-many",
			ToMany("tags", value.Set([]string{"t1", "t2"})),
			`{"data":[{"type":"tags","id":"t1"},{"type":"tags","id":"t2"}]}`,
		},
		{"to-many null clears", ToMany("tags", value.Null[[]string]()), `{"data":[]}`},
		{"identifiers", Identifiers("tags", []string{"t1"}), `{"data":[{"type":"tags","id":"t1"}]}`},
	}
	for _, tt := range tests {
		if got := marshal(t, tt.got); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

// Resource types shaped like the generated ones.
type account struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Name string `json:"name"`
	} `json:"attributes"`
	Relationships accountRelationships `json:"relationships"`
}

type accountRelationships struct {
	Owner *user `json:"owner"`
	Peer  *account
}

func (r *accountRelationships) UnmarshalJSON(data []byte) error {
	var raw struct {
		Owner struct{ Data *user }    `json:"owner"`
		Peer  struct{ Data *account } `json:"peer"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	r.Owner, r.Peer = raw.Owner.Data, raw.Peer.Data
	return nil
}

type user struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Email string `json:"email"`
	} `json:"attributes"`
}

type widgetRelationships struct {
	Account *account
	Users   []*user
	Missing *user
}

func TestPopulateIncludes(t *testing.T) {
	rels := widgetRelationships{
		Account: &account{ID: "acc-1", Type: "accounts"},
		Users:   []*user{{ID: "u-1", Type: "users"}, {ID: "u-2", Type: "users"}},
		Missing: &user{ID: "u-9", Type: "users"},
	}
	included := []json.RawMessage{
		json.RawMessage(`{"type":"accounts","id":"acc-1","attributes":{"name":"Main"},
			"relationships":{"owner":{"data":{"type":"users","id":"u-1"}},"peer":{"data":{"type":"accounts","id":"acc-1"}}}}`),
		json.RawMessage(`{"type":"users","id":"u-1","attributes":{"email":"a@example.com"}}`),
	}
	if err := PopulateIncludes(&rels, included); err != nil {
		t.Fatal(err)
	}
	if rels.Account.Attributes.Name != "Main" {
		t.Errorf("account not populated: %+v", rels.Account)
	}
	if rels.Account.Relationships.Owner.Attributes.Email != "a@example.com" {
		t.Errorf("nested include not populated: %+v", rels.Account.Relationships.Owner)
	}
	if rels.Account.Relationships.Peer.Attributes.Name != "" {
		t.Error("self-reference was expanded; cycles must stop")
	}
	if rels.Users[0].Attributes.Email != "a@example.com" || rels.Users[1].Attributes.Email != "" {
		t.Errorf("users = %+v %+v", rels.Users[0], rels.Users[1])
	}
	if rels.Missing.ID != "u-9" {
		t.Error("a reference without an included resource must stay as is")
	}
}
