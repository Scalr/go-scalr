package generator

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Query parameter kinds; each one is declared and encoded differently by the template.
const (
	kindString  = "string"  // string; sent when non-empty
	kindBool    = "bool"    // *bool; sent when non-nil
	kindInt     = "int"     // *int; sent when non-nil
	kindPage    = "page"    // int page[number]/page[size]; sent when > 0
	kindStrings = "strings" // []string; repeated or comma-joined depending on explode
	kindEnums   = "enums"   // []<typed enum> for sort/include; comma-joined
	kindFields  = "fields"  // map[string][]string sparse fieldsets; fields[type]=a,b
)

// QueryParam is a query parameter of an operation, other than a filter.
type QueryParam struct {
	Name        string // Parameter name in the spec, e.g. "page[size]"
	GoName      string // Field name in the options struct
	Type        string // Go type of the field
	Kind        string // One of the kind* constants
	Description string
	Required    bool
	Explode     bool        // kindStrings: repeat the parameter per value instead of joining with commas
	EnumType    string      // kindEnums: Go type of the values, e.g. ListWorkspacesSort
	EnumValues  []EnumConst // kindEnums: constants of EnumType
	ZeroCheck   string      // Go expression that is true when the field is unset
}

// FilterField is one filter[...] parameter of an operation, as a field of its filter struct.
type FilterField struct {
	Key         string // Parameter name in the spec, e.g. "filter[environment][name]"
	GoName      string // Field name in the filter struct, e.g. EnvironmentName
	Type        string // "string" or "*bool"
	Kind        string // kindString or kindBool
	Description string
	Required    bool
	ZeroCheck   string // Go expression that is true when the field is unset
}

// EnumConst is a named constant of a generated enum type.
type EnumConst struct {
	Name  string
	Value string
}

// parseQueryParams turns the query parameters of an operation into options fields and
// filter fields. Parameters it cannot represent fail generation instead of being skipped.
func (g *Generator) parseQueryParams(opName string, params openapi3.Parameters) ([]QueryParam, []FilterField, error) {
	qps := make([]QueryParam, 0, len(params))
	var filters []FilterField
	goNames := map[string]string{"Filter": "the filter struct"}
	filterNames := map[string]string{}

	for _, ref := range params {
		if ref == nil || ref.Value == nil || ref.Value.In != openapi3.ParameterInQuery {
			continue
		}
		p := ref.Value

		if strings.HasPrefix(p.Name, "filter[") {
			f, err := g.parseFilter(p)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", opName, err)
			}
			if other, dup := filterNames[f.GoName]; dup {
				return nil, nil, fmt.Errorf(
					"%s: filters %s and %s both map to field %s",
					opName,
					other,
					p.Name,
					f.GoName,
				)
			}
			filterNames[f.GoName] = p.Name
			filters = append(filters, f)
			continue
		}

		qp, err := g.parseQueryParam(opName, p)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", opName, err)
		}
		if other, dup := goNames[qp.GoName]; dup {
			return nil, nil, fmt.Errorf(
				"%s: parameters %s and %s both map to field %s",
				opName,
				other,
				p.Name,
				qp.GoName,
			)
		}
		goNames[qp.GoName] = p.Name
		qps = append(qps, qp)
	}

	sort.Slice(filters, func(i, j int) bool { return filters[i].GoName < filters[j].GoName })
	return qps, filters, nil
}

// parseFilter maps a filter[...] parameter to a filter struct field.
// filter[environment][name] becomes EnvironmentName.
func (g *Generator) parseFilter(p *openapi3.Parameter) (FilterField, error) {
	base := strings.TrimSuffix(strings.TrimPrefix(p.Name, "filter["), "]")
	f := FilterField{
		Key:         p.Name,
		GoName:      g.names.goName(strings.ReplaceAll(base, "][", "-")),
		Description: cleanDescription(p.Description),
		Required:    p.Required,
	}
	switch t := schemaType(p.Schema); t {
	case "", openapi3.TypeString:
		f.Kind, f.Type = kindString, "string"
		f.ZeroCheck = "opts.Filter." + f.GoName + ` == ""`
	case openapi3.TypeBoolean:
		f.Kind, f.Type = kindBool, "*bool"
		f.ZeroCheck = "opts.Filter." + f.GoName + " == nil"
	default:
		return FilterField{}, fmt.Errorf("filter %s has unsupported type %q", p.Name, t)
	}
	return f, nil
}

// parseQueryParam maps a non-filter query parameter to an options field.
func (g *Generator) parseQueryParam(opName string, p *openapi3.Parameter) (QueryParam, error) {
	qp := QueryParam{
		Name:        p.Name,
		GoName:      g.names.goName(g.sanitizeGoName(p.Name)),
		Description: cleanDescription(p.Description),
		Required:    p.Required,
	}

	switch {
	case p.Name == "fields":
		qp.Kind, qp.GoName, qp.Type = kindFields, "Fields", "map[string][]string"
		qp.Description = `Fields selects the attributes returned per resource type, e.g. {"workspaces": {"name"}}.`
	case p.Name == "page[number]" || p.Name == "page[size]" || strings.HasPrefix(p.Name, "page["):
		qp.Kind, qp.Type = kindPage, "int"
		switch p.Name {
		case "page[number]":
			qp.GoName = "PageNumber"
		case "page[size]":
			qp.GoName = "PageSize"
		}
	case p.Name == "sort" || p.Name == "include":
		values := enumValues(p.Schema)
		if len(values) == 0 {
			qp.Kind, qp.Type = kindStrings, "[]string"
			break
		}
		qp.Kind = kindEnums
		qp.EnumType = opName + g.names.goName(p.Name)
		qp.Type = "[]" + qp.EnumType
		consts, err := g.enumConsts(qp.EnumType, values)
		if err != nil {
			return QueryParam{}, fmt.Errorf("parameter %s: %w", p.Name, err)
		}
		qp.EnumValues = consts
	default:
		switch t := schemaType(p.Schema); t {
		case "", openapi3.TypeString:
			qp.Kind, qp.Type = kindString, "string"
		case openapi3.TypeBoolean:
			qp.Kind, qp.Type = kindBool, "*bool"
		case openapi3.TypeInteger:
			qp.Kind, qp.Type = kindInt, "*int"
		case openapi3.TypeArray:
			if it := schemaType(p.Schema.Value.Items); it != openapi3.TypeString {
				return QueryParam{}, fmt.Errorf("parameter %s is an array of unsupported type %q", p.Name, it)
			}
			qp.Kind, qp.Type = kindStrings, "[]string"
			// OpenAPI's default for query parameters is style=form, explode=true.
			qp.Explode = p.Explode == nil || *p.Explode
		default:
			return QueryParam{}, fmt.Errorf("parameter %s has unsupported type %q", p.Name, t)
		}
	}

	switch qp.Kind {
	case kindString:
		qp.ZeroCheck = "opts." + qp.GoName + ` == ""`
	case kindBool, kindInt:
		qp.ZeroCheck = "opts." + qp.GoName + " == nil"
	case kindPage:
		qp.ZeroCheck = "opts." + qp.GoName + " <= 0"
	default:
		qp.ZeroCheck = "len(opts." + qp.GoName + ") == 0"
	}
	return qp, nil
}

// schemaType returns the single type of a schema reference, or "" if it has none.
func schemaType(ref *openapi3.SchemaRef) string {
	if ref == nil || ref.Value == nil || ref.Value.Type == nil || len(*ref.Value.Type) == 0 {
		return ""
	}
	return (*ref.Value.Type)[0]
}

// enumValues returns the string enum values of an array parameter's items, or of the parameter itself.
func enumValues(ref *openapi3.SchemaRef) []string {
	if ref == nil || ref.Value == nil {
		return nil
	}
	s := ref.Value
	if s.Items != nil && s.Items.Value != nil {
		s = s.Items.Value
	}
	var values []string
	for _, v := range s.Enum {
		if str, ok := v.(string); ok {
			values = append(values, str)
		}
	}
	return values
}

// enumConsts names the constants of an enum type: TypeName + CamelCase(value), with a
// leading "-" (descending sort) named as a "Desc" suffix.
func (g *Generator) enumConsts(typeName string, values []string) ([]EnumConst, error) {
	consts := make([]EnumConst, 0, len(values))
	seen := map[string]string{}
	for _, v := range values {
		base, desc := strings.CutPrefix(v, "-")
		name := typeName + g.names.goName(strings.NewReplacer(".", "-", "/", "-").Replace(base))
		if desc {
			name += "Desc"
		}
		if other, dup := seen[name]; dup {
			return nil, fmt.Errorf("values %q and %q both map to constant %s", other, v, name)
		}
		seen[name] = v
		consts = append(consts, EnumConst{Name: name, Value: v})
	}
	sort.Slice(consts, func(i, j int) bool { return consts[i].Name < consts[j].Name })
	return consts, nil
}
