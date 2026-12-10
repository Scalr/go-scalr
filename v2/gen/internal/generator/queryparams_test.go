package generator

import (
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestEnumConsts(t *testing.T) {
	consts, err := testGenerator(t).enumConsts("ListXSort", []string{"name", "-name", "created-at", "account.owner"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(consts))
	for _, c := range consts {
		got = append(got, c.Name+"="+c.Value)
	}
	want := []string{
		"ListXSortAccountOwner=account.owner",
		"ListXSortCreatedAt=created-at",
		"ListXSortName=name",
		"ListXSortNameDesc=-name",
	}
	if !slices.Equal(got, want) {
		t.Errorf("consts = %v, want %v", got, want)
	}

	if _, err := testGenerator(t).enumConsts("ListXSort", []string{"created-at", "created_at"}); err == nil {
		t.Error("expected an error for values mapping to the same constant")
	}
}

func queryParam(name string, schema *openapi3.Schema) *openapi3.ParameterRef {
	return &openapi3.ParameterRef{Value: &openapi3.Parameter{
		Name: name, In: openapi3.ParameterInQuery, Schema: &openapi3.SchemaRef{Value: schema},
	}}
}

func TestParseQueryParamsKinds(t *testing.T) {
	arrayOf := func(items *openapi3.Schema) *openapi3.Schema {
		return &openapi3.Schema{Type: &openapi3.Types{openapi3.TypeArray}, Items: &openapi3.SchemaRef{Value: items}}
	}
	qps, filters, err := testGenerator(t).parseQueryParams("Op", openapi3.Parameters{
		queryParam("query", openapi3.NewStringSchema()),
		queryParam("force", openapi3.NewBoolSchema()),
		queryParam("vcs-user-id", openapi3.NewIntegerSchema()),
		queryParam("breakdown-by", arrayOf(openapi3.NewStringSchema())),
		queryParam("page[size]", openapi3.NewIntegerSchema()),
		queryParam("filter[environment][name]", openapi3.NewStringSchema()),
		queryParam("filter[archived]", openapi3.NewBoolSchema()),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(qps))
	for _, q := range qps {
		got = append(got, q.GoName+" "+q.Type)
	}
	want := []string{"Query string", "Force *bool", "VCSUserID *int", "BreakdownBy []string", "PageSize int"}
	if !slices.Equal(got, want) {
		t.Errorf("params = %v, want %v", got, want)
	}
	if !qps[3].Explode {
		t.Error("array parameter without explode should default to explode=true")
	}
	got = make([]string, 0, len(filters))
	for _, f := range filters {
		got = append(got, f.GoName+" "+f.Type+" "+f.Key)
	}
	want = []string{"Archived *bool filter[archived]", "EnvironmentName string filter[environment][name]"}
	if !slices.Equal(got, want) {
		t.Errorf("filters = %v, want %v", got, want)
	}
}

func TestParseQueryParamsRejectsUnsupportedTypes(t *testing.T) {
	_, _, err := testGenerator(t).parseQueryParams("Op", openapi3.Parameters{
		queryParam("ratio", openapi3.NewFloat64Schema()),
	})
	if err == nil || !strings.Contains(err.Error(), "ratio") {
		t.Errorf("err = %v, want an error naming the parameter", err)
	}
}
