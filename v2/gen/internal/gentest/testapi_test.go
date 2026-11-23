package gentest_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi"
	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi/client"
	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi/ops/tag"
	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi/ops/widget"
	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi/schemas"
	"github.com/scalr/go-scalr/v2/gen/internal/gentest/testapi/value"
)

const (
	basePath  = "/api/test/v1"
	testToken = "test-token"
)

// recordedRequest is what the fake API saw for one request.
type recordedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   []byte
}

// fakeAPI is an httptest server that records every request and answers with handler.
type fakeAPI struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (f *fakeAPI) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// last returns the only recorded request, failing the test if there isn't exactly one.
func (f *fakeAPI) last(t *testing.T) recordedRequest {
	t.Helper()
	reqs := f.recorded()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	return reqs[0]
}

// newClient starts a fake API backed by handler and returns a generated client pointed at it.
// Retries are disabled so every test sees exactly the requests it caused; opts are applied
// after the defaults and can override that.
func newClient(t *testing.T, handler http.HandlerFunc, opts ...client.HTTPClientOption) (*testapi.Client, *fakeAPI) {
	t.Helper()
	api := &fakeAPI{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		api.mu.Lock()
		api.requests = append(api.requests, recordedRequest{
			Method: r.Method,
			Path:   strings.TrimPrefix(r.URL.Path, basePath),
			Query:  r.URL.Query(),
			Header: r.Header.Clone(),
			Body:   body,
		})
		api.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	c := testapi.NewClient(
		strings.TrimPrefix(srv.URL, "https://"),
		testToken,
		append([]client.HTTPClientOption{
			client.WithHTTPClient(srv.Client()),
			client.WithRetryMax(0),
		}, opts...)...,
	)
	t.Cleanup(c.Close)
	return c, api
}

// respond returns a handler that writes status and body as a JSON:API response.
func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if body != "" {
			w.Header().Set("Content-Type", "application/vnd.api+json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// assertJSONEqual compares two JSON documents semantically.
func assertJSONEqual(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got invalid JSON %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want invalid JSON %q: %v", want, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("JSON mismatch\n got: %s\nwant: %s", got, want)
	}
}

const widgetDoc = `{
  "data": {
    "type": "widgets",
    "id": "wg-1",
    "attributes": {
      "name": "alpha",
      "label": null,
      "priority": 3,
      "status": "active",
      "kind": "premium",
      "created-at": "2026-01-02T03:04:05Z"
    },
    "relationships": {
      "account": {"data": {"type": "accounts", "id": "acc-1"}},
      "tags": {"data": [{"type": "tags", "id": "tag-1"}]},
      "owner": {"data": {"type": "users", "id": "user-1"}}
    }
  },
  "included": [
    {"type": "accounts", "id": "acc-1", "attributes": {"name": "Main"}},
    {"type": "tags", "id": "tag-1", "attributes": {"name": "prod"}}
  ]
}`

// TestRequestMethodAndPath checks that every kind of operation sends the HTTP method
// and path declared in the spec.
func TestRequestMethodAndPath(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name       string
		call       func(*testapi.Client) error
		status     int
		body       string
		wantMethod string
		wantPath   string
	}{
		{
			name: "list page",
			call: func(c *testapi.Client) error {
				_, err := c.Widgets.ListPage(ctx, nil)
				return err
			},
			status: http.StatusOK, body: `{"data": []}`,
			wantMethod: http.MethodGet, wantPath: "/widgets",
		},
		{
			name: "get",
			call: func(c *testapi.Client) error {
				_, err := c.Widgets.Get(ctx, "wg-1", nil)
				return err
			},
			status: http.StatusOK, body: widgetDoc,
			wantMethod: http.MethodGet, wantPath: "/widgets/wg-1",
		},
		{
			name: "create",
			call: func(c *testapi.Client) error {
				_, err := c.Widgets.Create(ctx, &schemas.WidgetRequest{}, nil)
				return err
			},
			status: http.StatusCreated, body: widgetDoc,
			wantMethod: http.MethodPost, wantPath: "/widgets",
		},
		{
			name: "update",
			call: func(c *testapi.Client) error {
				_, err := c.Widgets.Update(ctx, "wg-1", &schemas.WidgetRequest{}, nil)
				return err
			},
			status: http.StatusOK, body: widgetDoc,
			wantMethod: http.MethodPatch, wantPath: "/widgets/wg-1",
		},
		{
			name:       "delete",
			call:       func(c *testapi.Client) error { return c.Widgets.Delete(ctx, "wg-1", nil) },
			status:     http.StatusNoContent,
			wantMethod: http.MethodDelete, wantPath: "/widgets/wg-1",
		},
		{
			name:       "action without body",
			call:       func(c *testapi.Client) error { return c.Widgets.Lock(ctx, "wg-1", nil) },
			status:     http.StatusNoContent,
			wantMethod: http.MethodPost, wantPath: "/widgets/wg-1/actions/lock",
		},
		{
			name: "action with plain JSON body",
			call: func(c *testapi.Client) error {
				return c.Widgets.Configure(ctx, "wg-1", &schemas.WidgetConfigRequest{}, nil)
			},
			status:     http.StatusNoContent,
			wantMethod: http.MethodPost, wantPath: "/widgets/wg-1/actions/configure",
		},
		{
			name: "plain text response",
			call: func(c *testapi.Client) error {
				body, err := c.Widgets.GetLogs(ctx, "wg-1", nil)
				if err == nil {
					_ = body.Close()
				}
				return err
			},
			status: http.StatusOK, body: "log line",
			wantMethod: http.MethodGet, wantPath: "/widgets/wg-1/logs",
		},
		{
			name: "list relationship",
			call: func(c *testapi.Client) error {
				_, err := c.Widgets.ListTags(ctx, "wg-1", nil)
				return err
			},
			status: http.StatusOK, body: `{"data": []}`,
			wantMethod: http.MethodGet, wantPath: "/widgets/wg-1/relationships/tags",
		},
		{
			name: "add relationship",
			call: func(c *testapi.Client) error {
				return c.Widgets.AddTags(ctx, "wg-1", []string{"tag-1"}, nil)
			},
			status:     http.StatusNoContent,
			wantMethod: http.MethodPost, wantPath: "/widgets/wg-1/relationships/tags",
		},
		{
			name: "delete relationship",
			call: func(c *testapi.Client) error {
				return c.Widgets.DeleteTags(ctx, "wg-1", []string{"tag-1"}, nil)
			},
			status:     http.StatusNoContent,
			wantMethod: http.MethodDelete, wantPath: "/widgets/wg-1/relationships/tags",
		},
		{
			name: "escaped path parameter",
			call: func(c *testapi.Client) error {
				_, err := c.Tags.Get(ctx, "a/b c", &tag.GetOptions{Filter: tag.GetFilter{Account: "acc-1"}})
				return err
			},
			status: http.StatusOK, body: `{"data": {"type": "tags", "id": "a/b c", "attributes": {"name": "x"}}}`,
			wantMethod: http.MethodGet, wantPath: "/tags/a/b c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, api := newClient(t, respond(tt.status, tt.body))
			if err := tt.call(c); err != nil {
				t.Fatalf("call: %v", err)
			}
			req := api.last(t)
			if req.Method != tt.wantMethod {
				t.Errorf("method = %s, want %s", req.Method, tt.wantMethod)
			}
			if req.Path != tt.wantPath {
				t.Errorf("path = %q, want %q", req.Path, tt.wantPath)
			}
		})
	}
}

func TestEmptyPathParameterIsRejected(t *testing.T) {
	c, api := newClient(t, respond(http.StatusNoContent, ""))
	if err := c.Widgets.Lock(context.Background(), "", nil); err == nil {
		t.Fatal("expected an error for an empty path parameter")
	}
	if n := len(api.recorded()); n != 0 {
		t.Errorf("sent %d requests, want 0", n)
	}
}

func TestRequestHeaders(t *testing.T) {
	ctx := context.Background()
	c, api := newClient(t, respond(http.StatusNoContent, ""))

	if err := c.Widgets.Lock(ctx, "wg-1", nil); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	if err := c.Widgets.Configure(ctx, "wg-1", &schemas.WidgetConfigRequest{Mode: value.Set("fast")}, nil); err != nil {
		t.Fatalf("Configure: %v", err)
	}
	reqs := api.recorded()

	for _, req := range reqs {
		if got, want := req.Header.Get("Authorization"), "Bearer "+testToken; got != want {
			t.Errorf("%s: Authorization = %q, want %q", req.Path, got, want)
		}
		if got := req.Header.Get("Prefer"); got != "profile=preview" {
			t.Errorf("%s: Prefer = %q, want the spec default %q", req.Path, got, "profile=preview")
		}
		if got := req.Header.Get("User-Agent"); !strings.HasPrefix(got, "go-scalr/") {
			t.Errorf("%s: User-Agent = %q, want go-scalr/ prefix", req.Path, got)
		}
	}
	if got := reqs[0].Header.Get("Content-Type"); got != "application/vnd.api+json" {
		t.Errorf("JSON:API operation Content-Type = %q", got)
	}
	if got := reqs[1].Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("plain JSON operation Content-Type = %q", got)
	}
}

func TestQueryParameters(t *testing.T) {
	c, api := newClient(t, respond(http.StatusOK, `{"data": []}`))

	_, err := c.Widgets.ListPage(context.Background(), &widget.ListOptions{
		Query:    "needle",
		Archived: ptr(false),
		Sort:     []widget.ListSort{client.Desc(widget.ListSortPriority), widget.ListSortName},
		Include: []widget.ListInclude{
			widget.ListIncludeAccount,
			widget.ListIncludeAccountOwner,
		},
		Tag:         []string{"a", "b"},
		MinPriority: ptr(0),
		Fields:      map[string][]string{"widgets": {"name", "status"}},
		PageNumber:  2,
		PageSize:    50,
		Filter: widget.ListFilter{
			Name:            "alpha",
			Account:         "acc-1",
			Archived:        ptr(true),
			EnvironmentName: "prod",
		},
	})
	if err != nil {
		t.Fatalf("ListPage: %v", err)
	}

	want := url.Values{
		"query":                     {"needle"},
		"archived":                  {"false"}, // explicitly set, so sent even though false
		"sort":                      {"-priority,name"},
		"include":                   {"account,account.owner"},
		"tag":                       {"a", "b"}, // array without explode: false is repeated
		"min-priority":              {"0"},      // explicitly set, so sent even though zero
		"fields[widgets]":           {"name,status"},
		"page[number]":              {"2"},
		"page[size]":                {"50"},
		"filter[name]":              {"alpha"},
		"filter[account]":           {"acc-1"},
		"filter[archived]":          {"true"},
		"filter[environment][name]": {"prod"},
	}
	if got := api.last(t).Query; !reflect.DeepEqual(got, want) {
		t.Errorf("query mismatch\n got: %v\nwant: %v", got, want)
	}
}

func TestUnsetQueryParametersAreNotSent(t *testing.T) {
	for name, opts := range map[string]*widget.ListOptions{
		"nil options":   nil,
		"empty options": {},
	} {
		t.Run(name, func(t *testing.T) {
			c, api := newClient(t, respond(http.StatusOK, `{"data": []}`))
			if _, err := c.Widgets.ListPage(context.Background(), opts); err != nil {
				t.Fatalf("ListPage: %v", err)
			}
			if q := api.last(t).Query; len(q) != 0 {
				t.Errorf("query = %v, want none", q)
			}
		})
	}
}

func TestRequiredFilter(t *testing.T) {
	c, api := newClient(
		t,
		respond(http.StatusOK, `{"data": {"type": "tags", "id": "tag-1", "attributes": {"name": "x"}}}`),
	)

	for name, opts := range map[string]*tag.GetOptions{
		"nil options":  nil,
		"filter unset": {},
	} {
		if _, err := c.Tags.Get(context.Background(), "tag-1", opts); err == nil ||
			!strings.Contains(err.Error(), "filter[account] is required") {
			t.Errorf("%s: err = %v, want a required-filter error", name, err)
		}
	}
	if n := len(api.recorded()); n != 0 {
		t.Errorf("sent %d requests without the required filter, want 0", n)
	}

	opts := &tag.GetOptions{Filter: tag.GetFilter{Account: "acc-1"}}
	if _, err := c.Tags.Get(context.Background(), "tag-1", opts); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := api.last(t).Query.Get("filter[account]"); got != "acc-1" {
		t.Errorf("filter[account] = %q, want acc-1", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestRequestBodies(t *testing.T) {
	ctx := context.Background()

	t.Run("JSON:API resource with set, null and unset values", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusCreated, widgetDoc))
		_, err := c.Widgets.Create(ctx, &schemas.WidgetRequest{
			Attributes: schemas.WidgetAttributesRequest{
				Name:   value.Set("alpha"),
				Label:  value.Null[string](),
				Status: value.Set(schemas.WidgetStatusDisabled),
				// Priority and Kind are left unset and must not be sent.
			},
			Relationships: schemas.WidgetRelationshipsRequest{
				Account: value.Set("acc-1"),
				Tags:    value.Set([]string{"tag-1", "tag-2"}),
			},
		}, nil)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		assertJSONEqual(t, api.last(t).Body, `{
		  "data": {
		    "type": "widgets",
		    "attributes": {"name": "alpha", "label": null, "status": "disabled"},
		    "relationships": {
		      "account": {"data": {"type": "accounts", "id": "acc-1"}},
		      "tags": {"data": [{"type": "tags", "id": "tag-1"}, {"type": "tags", "id": "tag-2"}]}
		    }
		  }
		}`)
	})

	t.Run("zero and cleared values are omitted", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusOK, widgetDoc))
		priority := value.Set(5)
		priority.Clear()
		_, err := c.Widgets.Update(ctx, "wg-1", &schemas.WidgetRequest{
			Attributes: schemas.WidgetAttributesRequest{
				Name:     value.Set("alpha"),
				Label:    &value.Value[string]{},
				Priority: priority,
			},
			Relationships: schemas.WidgetRelationshipsRequest{
				Account: &value.Value[string]{},
			},
		}, nil)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		// A PATCH must not send null for fields the caller left unset: that would clear them.
		assertJSONEqual(t, api.last(t).Body, `{
		  "data": {
		    "type": "widgets",
		    "attributes": {"name": "alpha"},
		    "relationships": {}
		  }
		}`)
	})

	t.Run("relationship identifiers", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusNoContent, ""))
		if err := c.Widgets.AddTags(ctx, "wg-1", []string{"tag-1", "tag-2"}, nil); err != nil {
			t.Fatalf("AddTags: %v", err)
		}
		assertJSONEqual(
			t,
			api.last(t).Body,
			`{"data": [{"type": "tags", "id": "tag-1"}, {"type": "tags", "id": "tag-2"}]}`,
		)
	})

	t.Run("plain JSON without envelope", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusNoContent, ""))
		if err := c.Widgets.Configure(
			ctx,
			"wg-1",
			&schemas.WidgetConfigRequest{Mode: value.Set("fast"), Retries: value.Set(3)},
			nil,
		); err != nil {
			t.Fatalf("Configure: %v", err)
		}
		assertJSONEqual(t, api.last(t).Body, `{"mode": "fast", "retries": 3}`)
	})

	t.Run("no body", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusNoContent, ""))
		if err := c.Widgets.Lock(ctx, "wg-1", nil); err != nil {
			t.Fatalf("Lock: %v", err)
		}
		if body := api.last(t).Body; len(body) != 0 {
			t.Errorf("body = %q, want empty", body)
		}
	})
}

func TestResponseDecoding(t *testing.T) {
	ctx := context.Background()

	t.Run("resource with includes", func(t *testing.T) {
		c, _ := newClient(t, respond(http.StatusOK, widgetDoc))
		w, err := c.Widgets.Get(
			ctx,
			"wg-1",
			&widget.GetOptions{
				Include: []widget.GetInclude{widget.GetIncludeAccount, widget.GetIncludeTags},
			},
		)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}

		if w.ID != "wg-1" || w.Type != "widgets" {
			t.Errorf("identity = %s/%s, want widgets/wg-1", w.Type, w.ID)
		}
		a := w.Attributes
		if a.Name != "alpha" || a.Priority != 3 || a.Kind != "premium" {
			t.Errorf("attributes = %+v", a)
		}
		if a.Status != schemas.WidgetStatusActive {
			t.Errorf("status = %q, want %q", a.Status, schemas.WidgetStatusActive)
		}
		if a.Label != nil {
			t.Errorf("label = %q, want nil for JSON null", *a.Label)
		}
		if want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC); !a.CreatedAt.Equal(want) {
			t.Errorf("created-at = %v, want %v", a.CreatedAt, want)
		}

		acc := w.Relationships.Account
		if acc == nil || acc.ID != "acc-1" || acc.Attributes.Name != "Main" {
			t.Errorf("account = %+v, want acc-1 populated from included", acc)
		}
		tags := w.Relationships.Tags
		if len(tags) != 1 || tags[0].ID != "tag-1" || tags[0].Attributes.Name != "prod" {
			t.Errorf("tags = %+v, want tag-1 populated from included", tags)
		}
		if o := w.Relationships.Owner; o == nil || *o != (schemas.ResourceIdentifier{ID: "user-1", Type: "users"}) {
			t.Errorf("owner = %+v, want users/user-1", o)
		}
	})

	t.Run("plain text stream", func(t *testing.T) {
		c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "line 1\nline 2\n")
		})
		body, err := c.Widgets.GetLogs(ctx, "wg-1", nil)
		if err != nil {
			t.Fatalf("GetLogs: %v", err)
		}
		defer func() { _ = body.Close() }()
		got, err := io.ReadAll(body)
		if err != nil {
			t.Fatalf("read logs: %v", err)
		}
		if string(got) != "line 1\nline 2\n" {
			t.Errorf("logs = %q", got)
		}
	})

	t.Run("no content yet", func(t *testing.T) {
		c, _ := newClient(t, respond(http.StatusNoContent, ""))
		body, err := c.Widgets.GetLogs(ctx, "wg-1", nil)
		if !errors.Is(err, client.ErrNoContent) {
			t.Errorf("err = %v, want client.ErrNoContent", err)
		}
		if body != nil {
			t.Error("body is not nil")
		}
	})
	t.Run("large listing", func(t *testing.T) {
		// Larger than the transport's buffers, so decoding reads the body after Do has returned.
		ids := make([]string, 5000)
		for i := range ids {
			ids[i] = "wg-" + strconv.Itoa(i)
		}
		c, _ := newClient(t, respond(http.StatusOK, widgetPage(ids, 1, 1, len(ids), len(ids))))
		widgets, err := client.Collect(c.Widgets.List(ctx, nil))
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(widgets) != len(ids) {
			t.Errorf("got %d widgets, want %d", len(widgets), len(ids))
		}
	})

	t.Run("relationship listing", func(t *testing.T) {
		c, _ := newClient(
			t,
			respond(http.StatusOK, `{"data": [{"type": "tags", "id": "tag-1"}, {"type": "tags", "id": "tag-2"}]}`),
		)
		tags, err := c.Widgets.ListTags(ctx, "wg-1", nil)
		if err != nil {
			t.Fatalf("ListTags: %v", err)
		}
		ids := make([]string, 0, len(tags))
		for _, tg := range tags {
			ids = append(ids, tg.ID)
		}
		if !slices.Equal(ids, []string{"tag-1", "tag-2"}) {
			t.Errorf("tag IDs = %v", ids)
		}
	})
}

// widgetPage renders one page of a widget listing with JSON:API pagination metadata.
func widgetPage(ids []string, page, totalPages, pageSize, total int) string {
	data := make([]string, 0, len(ids))
	for _, id := range ids {
		data = append(data, `{"type": "widgets", "id": "`+id+`", "attributes": {"name": "`+id+`"}}`)
	}
	next := "null"
	if page < totalPages {
		next = strconv.Itoa(page + 1)
	}
	return `{"data": [` + strings.Join(data, ",") + `], "meta": {"pagination": {` +
		`"current-page": ` + strconv.Itoa(page) + `, "next-page": ` + next +
		`, "page-size": ` + strconv.Itoa(pageSize) + `, "total-pages": ` + strconv.Itoa(totalPages) +
		`, "total-count": ` + strconv.Itoa(total) + `}}}`
}

func TestPagination(t *testing.T) {
	pages := map[string]string{
		"1": widgetPage([]string{"wg-1", "wg-2"}, 1, 2, 2, 3),
		"2": widgetPage([]string{"wg-3"}, 2, 2, 2, 3),
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Query().Get("page[number]")]
		if !ok {
			http.Error(w, "unexpected page", http.StatusBadRequest)
			return
		}
		respond(http.StatusOK, body)(w, r)
	}
	opts := &widget.ListOptions{PageSize: 2, Filter: widget.ListFilter{Name: "x"}}

	// requests describes each request as number/size/filter.
	requests := func(api *fakeAPI) []string {
		recorded := api.recorded()
		got := make([]string, 0, len(recorded))
		for _, req := range recorded {
			q := req.Query
			got = append(got, q.Get("page[number]")+"/"+q.Get("page[size]")+"/"+q.Get("filter[name]"))
		}
		return got
	}
	ids := func(t *testing.T, seq iter.Seq2[*schemas.Widget, error]) []string {
		t.Helper()
		var got []string
		for w, err := range seq {
			if err != nil {
				t.Fatalf("iteration: %v", err)
			}
			got = append(got, w.ID)
		}
		return got
	}

	t.Run("iterator", func(t *testing.T) {
		c, api := newClient(t, handler)
		if got, want := ids(
			t,
			c.Widgets.List(context.Background(), opts),
		), []string{
			"wg-1",
			"wg-2",
			"wg-3",
		}; !slices.Equal(
			got,
			want,
		) {
			t.Errorf("IDs = %v, want %v", got, want)
		}
		if got, want := requests(api), []string{"1/2/x", "2/2/x"}; !slices.Equal(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
	})

	t.Run("iterator starts at PageNumber", func(t *testing.T) {
		c, api := newClient(t, handler)
		from2 := *opts
		from2.PageNumber = 2
		if got, want := ids(t, c.Widgets.List(context.Background(), &from2)), []string{"wg-3"}; !slices.Equal(
			got,
			want,
		) {
			t.Errorf("IDs = %v, want %v", got, want)
		}
		if got, want := requests(api), []string{"2/2/x"}; !slices.Equal(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
	})

	t.Run("iterator defaults to the maximum page size", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusOK, widgetPage([]string{"wg-1"}, 1, 1, 100, 1)))
		ids(t, c.Widgets.List(context.Background(), nil))
		if got, want := api.last(t).Query.Get("page[size]"), strconv.Itoa(client.MaxPageSize); got != want {
			t.Errorf("page[size] = %s, want %s", got, want)
		}
	})

	t.Run("iterator stops on break", func(t *testing.T) {
		c, api := newClient(t, handler)
		for _, err := range c.Widgets.List(context.Background(), opts) {
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			break
		}
		if n := len(api.recorded()); n != 1 {
			t.Errorf("fetched %d pages after break, want 1", n)
		}
	})

	t.Run("single page with metadata", func(t *testing.T) {
		c, api := newClient(t, handler)
		first := *opts
		first.PageNumber = 1
		page, err := c.Widgets.ListPage(context.Background(), &first)
		if err != nil {
			t.Fatalf("ListPage: %v", err)
		}
		var got []string
		for _, w := range page.Items {
			got = append(got, w.ID)
		}
		if want := []string{"wg-1", "wg-2"}; !slices.Equal(got, want) {
			t.Errorf("IDs = %v, want %v", got, want)
		}
		if !page.HasNext() || *page.Pagination.NextPage != 2 || page.Pagination.TotalCount != 3 {
			t.Errorf("Pagination = %+v, want next page 2 of 3 items", page.Pagination)
		}
		if got, want := requests(api), []string{"1/2/x"}; !slices.Equal(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
	})
}

func TestErrorResponses(t *testing.T) {
	ctx := context.Background()
	jsonAPIErrors := func(details ...string) string {
		errs := make([]string, 0, len(details))
		for _, d := range details {
			errs = append(errs, `{"status": "422", "title": "Unprocessable Entity", "detail": "`+d+`",`+
				` "source": {"pointer": "/data/attributes/`+strings.Fields(d)[0]+`"}}`)
		}
		return `{"errors": [` + strings.Join(errs, ",") + `]}`
	}

	tests := []struct {
		name     string
		status   int
		body     string
		sentinel error // nil: no sentinel applies
		check    func(*testing.T, *client.APIError)
	}{
		{name: "400", status: http.StatusBadRequest, sentinel: client.ErrBadRequest},
		{name: "401", status: http.StatusUnauthorized, sentinel: client.ErrUnauthorized},
		{name: "403", status: http.StatusForbidden, sentinel: client.ErrForbidden},
		{name: "404", status: http.StatusNotFound, sentinel: client.ErrNotFound},
		{name: "409", status: http.StatusConflict, sentinel: client.ErrConflict},
		{name: "503", status: http.StatusServiceUnavailable, sentinel: client.ErrServerError},
		{
			name:     "422 keeps every JSON:API error",
			status:   http.StatusUnprocessableEntity,
			body:     jsonAPIErrors("name is required", "priority is invalid"),
			sentinel: client.ErrUnprocessableEntity,
			check: func(t *testing.T, apiErr *client.APIError) {
				pointers := make([]string, 0, len(apiErr.Errors))
				for _, e := range apiErr.Errors {
					pointers = append(pointers, e.Source.Pointer)
				}
				if want := []string{"/data/attributes/name", "/data/attributes/priority"}; !slices.Equal(
					pointers,
					want,
				) {
					t.Errorf("source pointers = %v, want %v", pointers, want)
				}
			},
		},
		{
			name:   "status without a sentinel keeps the raw body",
			status: http.StatusTeapot,
			body:   "short and stout",
			check: func(t *testing.T, apiErr *client.APIError) {
				if apiErr.Body != "short and stout" {
					t.Errorf("Body = %q", apiErr.Body)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newClient(t, respond(tt.status, tt.body))
			_, err := c.Widgets.Get(
				ctx,
				"wg-1",
				&widget.GetOptions{Include: []widget.GetInclude{widget.GetIncludeAccount}},
			)

			var apiErr *client.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("errors.As(*APIError) failed for %T: %v", err, err)
			}
			if apiErr.StatusCode != tt.status {
				t.Errorf("StatusCode = %d, want %d", apiErr.StatusCode, tt.status)
			}
			// The message names the request; the query string is left out.
			if prefix := "GET /widgets/wg-1: "; !strings.HasPrefix(err.Error(), prefix) {
				t.Errorf("error %q does not start with %q", err, prefix)
			}
			if tt.sentinel != nil && !errors.Is(err, tt.sentinel) {
				t.Errorf("errors.Is(%v) = false for %v", tt.sentinel, err)
			}
			if tt.check != nil {
				tt.check(t, apiErr)
			}
		})
	}
}

// TestCreateNotRepeatedAfterDroppedConnection checks that a create whose connection drops
// after it reached the server is not sent again: it may already have been applied.
func TestCreateNotRepeatedAfterDroppedConnection(t *testing.T) {
	c, api := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack() //nolint:forcetypeassert // httptest supports hijacking
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}, client.WithRetryMax(2))

	_, err := c.Widgets.Create(context.Background(), &schemas.WidgetRequest{
		Attributes: schemas.WidgetAttributesRequest{Name: value.Set("alpha")},
	}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := len(api.recorded()); n != 1 {
		t.Errorf("server saw %d create requests, want 1", n)
	}
}

// TestPaginationStopsOnEmptyPage checks that the iterator stops on an empty page even if
// the server still reports a next page. Past page 5 the fake server fails the request, so
// an iterator that keeps going fails the test instead of hanging it.
func TestPaginationStopsOnEmptyPage(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page[number]"))
		switch {
		case page == 1:
			respond(http.StatusOK, widgetPage([]string{"wg-1"}, 1, 100, 1, 100))(w, r)
		case page <= 5:
			respond(http.StatusOK, widgetPage(nil, page, 100, 1, 100))(w, r)
		default:
			http.Error(w, "iterator did not stop", http.StatusBadRequest)
		}
	}
	opts := &widget.ListOptions{PageSize: 1}
	wantPages := []string{"1", "2"}

	requestedPages := func(api *fakeAPI) []string {
		recorded := api.recorded()
		pages := make([]string, 0, len(recorded))
		for _, req := range recorded {
			pages = append(pages, req.Query.Get("page[number]"))
		}
		return pages
	}

	t.Run("iterator", func(t *testing.T) {
		c, api := newClient(t, handler)
		var ids []string
		for w, err := range c.Widgets.List(context.Background(), opts) {
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			ids = append(ids, w.ID)
		}
		if !slices.Equal(ids, []string{"wg-1"}) {
			t.Errorf("IDs = %v, want [wg-1]", ids)
		}
		if got := requestedPages(api); !slices.Equal(got, wantPages) {
			t.Errorf("requested pages = %v, want %v", got, wantPages)
		}
	})
}

// TestOperationPlacedByNamingConfig checks an operation without x-resource that naming.toml
// assigns to a resource (System) with a configured client field.
func TestOperationPlacedByNamingConfig(t *testing.T) {
	c, api := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "pong")
	})
	body, err := c.System.Ping(context.Background(), nil)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	defer func() { _ = body.Close() }()
	if got, _ := io.ReadAll(body); string(got) != "pong" {
		t.Errorf("Ping = %q, want pong", got)
	}
	if req := api.last(t); req.Method != http.MethodGet || req.Path != "/ping" {
		t.Errorf("request = %s %s, want GET /ping", req.Method, req.Path)
	}
}

// TestNestedEnumTypeIsSharedByRequestAndResponse checks that an enum inside a nested object
// has one type for both the response and the request struct, so a value read from the API
// can be sent back as is.
func TestNestedEnumTypeIsSharedByRequestAndResponse(t *testing.T) {
	var resp schemas.WidgetSettings
	resp.Modes = []schemas.WidgetSettingsMode{schemas.WidgetSettingsModeFast}

	// Compiles only if the request struct uses the same element type.
	req := schemas.WidgetSettingsRequest{Modes: value.Set(resp.Modes)}

	got, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, got, `{"modes": ["fast"]}`)
}

func TestPlainJSONResponses(t *testing.T) {
	ctx := context.Background()

	t.Run("object without envelope", func(t *testing.T) {
		c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"runs-count": 7, "last-run-id": null}`)
		})
		stats, err := c.Widgets.GetStats(ctx, "wg-1", nil)
		if err != nil {
			t.Fatalf("GetStats: %v", err)
		}
		if stats.RunsCount != 7 || stats.LastRunID != nil {
			t.Errorf("stats = %+v", stats)
		}
	})

	t.Run("listing with data envelope and values of any type", func(t *testing.T) {
		c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(
				w,
				`{"data": [{"name": "url", "value": "https://x"}, {"name": "ids", "value": [1, 2]}]}`,
			)
		})
		outputs, err := c.Widgets.ListOutputs(ctx, "wg-1", nil)
		if err != nil {
			t.Fatalf("ListOutputs: %v", err)
		}
		if len(outputs) != 2 || outputs[0].Name != "url" {
			t.Fatalf("outputs = %+v", outputs)
		}
		// Values are kept as raw JSON for the caller to decode.
		var ids []int
		if err := json.Unmarshal(outputs[1].Value, &ids); err != nil || !slices.Equal(ids, []int{1, 2}) {
			t.Errorf("value = %s (%v), want [1,2]", outputs[1].Value, err)
		}
	})
}

func TestAcceptedResponseBody(t *testing.T) {
	c, api := newClient(t, respond(http.StatusAccepted, widgetDoc))
	w, err := c.Widgets.Refresh(context.Background(), "wg-1", nil)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if w.ID != "wg-1" {
		t.Errorf("ID = %q, want the widget from the 202 response", w.ID)
	}
	if req := api.last(t); req.Method != http.MethodPost || req.Path != "/widgets/wg-1/actions/refresh" {
		t.Errorf("request = %s %s", req.Method, req.Path)
	}
}

func TestPlainJSONRequestCanSendNull(t *testing.T) {
	c, api := newClient(t, respond(http.StatusNoContent, ""))
	err := c.Widgets.Configure(context.Background(), "wg-1", &schemas.WidgetConfigRequest{
		Mode: value.Null[string](), // clear it
		// Retries unset: not sent
	}, nil)
	if err != nil {
		t.Fatalf("Configure: %v", err)
	}
	assertJSONEqual(t, api.last(t).Body, `{"mode": null}`)
}

func TestUnexpectedContentType(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = io.WriteString(w, "id,name\nwg-1,alpha\n")
	})
	_, err := c.Widgets.Get(context.Background(), "wg-1", nil)
	if err == nil || !strings.Contains(err.Error(), `unexpected response content type "text/csv"`) {
		t.Errorf("err = %v, want an unexpected content type error", err)
	}
}

// TestRedirectedDownload checks a redirect-only operation: the client follows the redirect
// to another host and streams the file, without sending the API token there.
func TestRedirectedDownload(t *testing.T) {
	const content = "\x1f\x8b binary content"
	var blobAuth atomic.Value
	blob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blobAuth.Store(r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, content)
	}))
	t.Cleanup(blob.Close)
	// Both servers listen on 127.0.0.1. Go drops the token only when redirecting to another
	// host name (ports don't count), so address the blob server as localhost, like the
	// separate storage host it stands for.
	blobURL := strings.Replace(blob.URL, "127.0.0.1", "localhost", 1)

	c, api := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, blobURL+"/files/wg-1.tar.gz", http.StatusFound)
	})
	body, err := c.Widgets.Download(context.Background(), "wg-1", nil)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read download: %v", err)
	}
	if string(got) != content {
		t.Errorf("content = %q, want %q", got, content)
	}
	if auth := api.last(t).Header.Get("Authorization"); auth == "" {
		t.Error("the API request carried no token")
	}
	if auth, _ := blobAuth.Load().(string); auth != "" {
		t.Errorf("the token was forwarded to the redirect target: %q", auth)
	}
}

// TestNestedObjects checks objects the spec describes inline: an array of objects, an object
// nested two levels deep, and a free-form object, in responses and requests.
func TestNestedObjects(t *testing.T) {
	ctx := context.Background()

	t.Run("response", func(t *testing.T) {
		c, _ := newClient(t, respond(http.StatusOK, `{"data": {"type": "widgets", "id": "wg-1", "attributes": {
			"limits": [{"name": "cpu", "max": 4}],
			"settings": {"modes": ["safe"], "window": {"start": "01:00", "end": "05:00"}},
			"labels": {"team": "core", "tier": 1}
		}}}`))
		w, err := c.Widgets.Get(ctx, "wg-1", nil)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		a := w.Attributes
		if len(a.Limits) != 1 || a.Limits[0].Name != "cpu" || a.Limits[0].Max != 4 {
			t.Errorf("Limits = %+v", a.Limits)
		}
		if a.Settings.Window.Start != "01:00" || a.Settings.Window.End != "05:00" {
			t.Errorf("Settings.Window = %+v", a.Settings.Window)
		}
		if a.Labels["team"] != "core" {
			t.Errorf("Labels = %v", a.Labels)
		}
	})

	t.Run("request", func(t *testing.T) {
		c, api := newClient(t, respond(http.StatusOK, widgetDoc))
		_, err := c.Widgets.Update(ctx, "wg-1", &schemas.WidgetRequest{
			Attributes: schemas.WidgetAttributesRequest{
				Limits: value.Set([]schemas.WidgetLimitRequest{{Name: value.Set("cpu"), Max: value.Set(8)}}),
				Settings: value.Set(schemas.WidgetSettingsRequest{
					Window: value.Set(schemas.WidgetSettingsWindowRequest{Start: value.Set("02:00")}),
				}),
				Labels: value.Set(map[string]any{"team": "core"}),
			},
		}, nil)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		assertJSONEqual(t, api.last(t).Body, `{"data": {"type": "widgets", "attributes": {
			"limits": [{"name": "cpu", "max": 8}],
			"settings": {"window": {"start": "02:00"}},
			"labels": {"team": "core"}
		}, "relationships": {}}}`)
	})
}

func TestClearRelationships(t *testing.T) {
	c, api := newClient(t, respond(http.StatusOK, widgetDoc))
	_, err := c.Widgets.Update(context.Background(), "wg-1", &schemas.WidgetRequest{
		Relationships: schemas.WidgetRelationshipsRequest{
			Account: value.Null[string](),
			Tags:    value.Null[[]string](),
		},
	}, nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	assertJSONEqual(t, api.last(t).Body, `{"data": {"type": "widgets", "attributes": {},
		"relationships": {"account": {"data": null}, "tags": {"data": []}}}}`)
}

// TestRelationshipWithoutSchema checks that a relationship to a type the spec has no
// schema for can be set by ID.
func TestRelationshipWithoutSchema(t *testing.T) {
	c, api := newClient(t, respond(http.StatusOK, widgetDoc))
	_, err := c.Widgets.Update(context.Background(), "wg-1", &schemas.WidgetRequest{
		Relationships: schemas.WidgetRelationshipsRequest{Owner: value.Set("user-2")},
	}, nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	assertJSONEqual(t, api.last(t).Body, `{"data": {"type": "widgets", "attributes": {},
		"relationships": {"owner": {"data": {"type": "users", "id": "user-2"}}}}}`)
}
