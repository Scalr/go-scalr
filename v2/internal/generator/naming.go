package generator

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/iancoleman/strcase"
)

// namer turns spec names into Go identifiers, spelling configured words as initialisms.
type namer struct {
	initialisms map[string]string // lowercase word -> Go spelling, e.g. "oauth" -> "OAuth"
	cfg         NamingConfig
}

func newNamer(cfg NamingConfig) namer {
	n := namer{initialisms: make(map[string]string, len(cfg.Initialisms)), cfg: cfg}
	for _, w := range cfg.Initialisms {
		n.initialisms[strings.ToLower(w)] = w
	}
	return n
}

// goName converts a spec name (snake_case, kebab-case, camelCase, …) to an exported Go
// identifier with Go-style initialisms: "vcs-provider-id" becomes "VCSProviderID".
func (n namer) goName(s string) string {
	return n.fixInitialisms(strcase.ToCamel(s))
}

// lowerGoName is goName for unexported identifiers: "account-id" becomes "accountID",
// "url-path" becomes "urlPath".
func (n namer) lowerGoName(s string) string {
	words := splitWords(n.goName(s))
	if len(words) == 0 {
		return ""
	}
	words[0] = strings.ToLower(words[0])
	return strings.Join(words, "")
}

// fixInitialisms rewrites the words of a CamelCase identifier that are initialisms:
// "AccountId" becomes "AccountID", "AwsEventBridge" becomes "AWSEventBridge",
// "ProviderIds" becomes "ProviderIDs".
func (n namer) fixInitialisms(s string) string {
	words := splitWords(s)
	for i, w := range words {
		lw := strings.ToLower(w)
		if r, ok := n.initialisms[lw]; ok {
			words[i] = r
		} else if base, ok := strings.CutSuffix(lw, "s"); ok && len(base) > 1 {
			if r, ok := n.initialisms[base]; ok {
				words[i] = r + "s"
			}
		}
	}
	return strings.Join(words, "")
}

// enumValueName is the part of an enum constant's name derived from its value. Values
// are named by their meaningful part: a URI by its fragment
// ("http://www.w3.org/2001/04/xmldsig-more#rsa-sha256" → RSASHA256) and a range of
// numbers with "To" ("00:00-04:00" → 0000To0400).
func (n namer) enumValueName(v string) string {
	if u, err := url.Parse(v); err == nil && u.Scheme != "" && u.Fragment != "" {
		v = u.Fragment
	}
	return n.goName(numberRange.ReplaceAllString(v, "${1}To${2}"))
}

var numberRange = regexp.MustCompile(`(\d)-(\d)`)

// elementTypeName names the enum type of an array field's elements after the singular of
// the field: prefix + "environment-types" becomes prefix + EnvironmentType. A field name
// that isn't a plural gets an "Item" suffix instead.
func (n namer) elementTypeName(prefix, field string) string {
	name := n.goName(field)
	if s, ok := singular(name); ok {
		return prefix + s
	}
	return prefix + name + "Item"
}

// singular reverses the regular English plural of a CamelCase name's last word:
// EnvironmentTypes → EnvironmentType, Policies → Policy, Statuses → Status.
// It reports false if the name doesn't look plural.
func singular(name string) (string, bool) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, "ies"):
		return name[:len(name)-3] + "y", true
	case strings.HasSuffix(lower, "sses"), strings.HasSuffix(lower, "uses"), strings.HasSuffix(lower, "xes"),
		strings.HasSuffix(lower, "ches"), strings.HasSuffix(lower, "shes"):
		return name[:len(name)-2], true
	case strings.HasSuffix(lower, "s") && !strings.HasSuffix(lower, "ss") && len(name) > 1:
		return name[:len(name)-1], true
	default:
		return "", false
	}
}

// splitWords splits a CamelCase identifier into words. A run of capitals is one word
// ("AWSEvent" is AWS, Event), and digits form their own word ("Sha256" is Sha, 256).
func splitWords(s string) []string {
	r := []rune(s)
	var words []string
	start := 0
	for i := 1; i < len(r); i++ {
		prev, cur := r[i-1], r[i]
		var next rune
		if i+1 < len(r) {
			next = r[i+1]
		}
		boundary := (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(unicode.IsUpper(prev) && unicode.IsUpper(cur) && unicode.IsLower(next)) ||
			(unicode.IsDigit(prev) != unicode.IsDigit(cur))
		if boundary {
			words = append(words, string(r[start:i]))
			start = i
		}
	}
	if start < len(r) {
		words = append(words, string(r[start:]))
	}
	return words
}

// packageName is the Go package name of a resource: lowercase, without separators,
// e.g. "AWSEventBridgeIntegration" becomes "awseventbridgeintegration".
func packageName(resource string) string {
	return strings.ToLower(resource)
}

// clientField is the name of a resource's field in the root client: the plural of the
// resource (Workspaces), unless naming.toml sets another one.
func (n namer) clientField(resource string) string {
	if f := n.cfg.Resources[resource].Field; f != "" {
		return f
	}
	return n.plural(resource)
}

// methodName derives the Go method name of an operation from its CamelCase operation name
// and its resource. The resource name (or a configured alias, singular or plural) is dropped
// once, since the method lives in the resource's package, and lists use the verb List:
// GetWorkspaces → List, AddWorkspaceTags → AddTags, LockWorkspace → Lock, GetRunsQueue → ListQueue.
func (n namer) methodName(opName, resource string, isList bool) string {
	words := splitWords(opName)
	if len(words) < 2 {
		return opName
	}
	verb, rest := words[0], words[1:]
	if isList && verb == "Get" {
		verb = "List"
	}
	for _, name := range append([]string{resource}, n.cfg.Resources[resource].Aliases...) {
		// operationIds use regular plurals even for uncountable words (list_terraform_module_usages).
		if i, l := findForm(rest, englishPlural(name), name); i >= 0 {
			rest = append(rest[:i:i], rest[i+l:]...)
			break
		}
	}
	return verb + strings.Join(rest, "")
}

// findForm returns the position and length (in words) of the first of the given names
// found in words, or -1 if none occurs.
func findForm(words []string, names ...string) (int, int) {
	for _, name := range names {
		if i, l := findWords(words, splitWords(name)); i >= 0 {
			return i, l
		}
	}
	return -1, 0
}

// findWords returns the index of the first occurrence of seq in words and its length,
// or -1 if seq does not occur.
func findWords(words, seq []string) (int, int) {
	for i := 0; i+len(seq) <= len(words); i++ {
		match := true
		for j := range seq {
			if words[i+j] != seq[j] {
				match = false
				break
			}
		}
		if match {
			return i, len(seq)
		}
	}
	return -1, 0
}

// plural is the English plural of the last word of a CamelCase name, used for the
// resource fields of the root client: Workspace → Workspaces, AccessPolicy → AccessPolicies,
// Status → Statuses. Names already ending in "s" (SecurityRules) and uncountable last words
// (AIUsage) stay as they are.
func (n namer) plural(name string) string {
	words := splitWords(name)
	if len(words) > 0 && slices.Contains(n.cfg.Uncountable, words[len(words)-1]) {
		return name
	}
	return englishPlural(name)
}

// englishPlural applies the regular English plural rules, ignoring uncountable words.
func englishPlural(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, "y") && !strings.HasSuffix(lower, "ay") &&
		!strings.HasSuffix(lower, "ey") && !strings.HasSuffix(lower, "oy"):
		return name[:len(name)-1] + "ies"
	case strings.HasSuffix(lower, "ss"), strings.HasSuffix(lower, "us"), strings.HasSuffix(lower, "x"),
		strings.HasSuffix(lower, "sh"), strings.HasSuffix(lower, "ch"):
		return name + "es"
	case strings.HasSuffix(lower, "s"):
		return name
	default:
		return name + "s"
	}
}

const schemaRefPrefix = "#/components/schemas/"

// normalizeSchemaNames renames the component schemas of doc to Go-style names (initialisms
// fixed) and rewrites every reference to them, so the rest of the generator only sees the
// final type names.
func (n namer) normalizeSchemaNames(doc *openapi3.T) error {
	if doc.Components == nil {
		return nil
	}

	renames := make(map[string]string, len(doc.Components.Schemas))
	byNewName := make(map[string]string, len(doc.Components.Schemas))
	keys := make([]string, 0, len(doc.Components.Schemas))
	for name := range doc.Components.Schemas {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		newName := n.fixInitialisms(name)
		if other, dup := byNewName[newName]; dup {
			return fmt.Errorf("schemas %s and %s both map to the Go name %s", other, name, newName)
		}
		byNewName[newName] = name
		renames[name] = newName
	}

	schemas := make(openapi3.Schemas, len(doc.Components.Schemas))
	for name, ref := range doc.Components.Schemas {
		schemas[renames[name]] = ref
	}
	doc.Components.Schemas = schemas

	w := refRewriter{renames: renames, seen: map[*openapi3.Schema]bool{}}
	for _, ref := range doc.Components.Schemas {
		w.schema(ref)
	}
	for _, p := range doc.Components.Parameters {
		w.parameter(p)
	}
	for _, rb := range doc.Components.RequestBodies {
		w.requestBody(rb)
	}
	for _, r := range doc.Components.Responses {
		w.response(r)
	}
	for _, item := range doc.Paths.Map() {
		for _, p := range item.Parameters {
			w.parameter(p)
		}
		for _, op := range item.Operations() {
			for _, p := range op.Parameters {
				w.parameter(p)
			}
			w.requestBody(op.RequestBody)
			if op.Responses != nil {
				for _, r := range op.Responses.Map() {
					w.response(r)
				}
			}
		}
	}
	return nil
}

// refRewriter rewrites schema references according to renames, visiting each schema once.
type refRewriter struct {
	renames map[string]string
	seen    map[*openapi3.Schema]bool
}

func (w refRewriter) schema(ref *openapi3.SchemaRef) {
	if ref == nil {
		return
	}
	if name, ok := strings.CutPrefix(ref.Ref, schemaRefPrefix); ok {
		if newName, ok := w.renames[name]; ok {
			ref.Ref = schemaRefPrefix + newName
		}
	}
	s := ref.Value
	if s == nil || w.seen[s] {
		return
	}
	w.seen[s] = true
	for _, p := range s.Properties {
		w.schema(p)
	}
	w.schema(s.Items)
	w.schema(s.Not)
	w.schema(s.AdditionalProperties.Schema)
	for _, group := range []openapi3.SchemaRefs{s.AllOf, s.AnyOf, s.OneOf} {
		for _, sub := range group {
			w.schema(sub)
		}
	}
}

func (w refRewriter) parameter(ref *openapi3.ParameterRef) {
	if ref == nil || ref.Value == nil {
		return
	}
	w.schema(ref.Value.Schema)
	w.content(ref.Value.Content)
}

func (w refRewriter) requestBody(ref *openapi3.RequestBodyRef) {
	if ref != nil && ref.Value != nil {
		w.content(ref.Value.Content)
	}
}

func (w refRewriter) response(ref *openapi3.ResponseRef) {
	if ref != nil && ref.Value != nil {
		w.content(ref.Value.Content)
	}
}

func (w refRewriter) content(c openapi3.Content) {
	for _, mt := range c {
		if mt != nil {
			w.schema(mt.Schema)
		}
	}
}
