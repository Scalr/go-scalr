package generator

import (
	"fmt"
	"log"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Generator generates Go API client from OpenAPI specs
type Generator struct {
	outputDir       string
	names           namer             // Spec names to Go identifiers
	importPath      string            // Import path of the generated root package, e.g. github.com/scalr/go-scalr/v2/scalr
	pkgName         string            // Last element of importPath
	typeToSchemaMap map[string]string // JSON:API type to Schema name mapping ("workspaces" -> "Workspace")
	basePath        string            // /api/iacp/v3
	serverVariable  string
	preferHeader    string // Value for Prefer header if required

	files map[string][]byte // Generated files by path relative to outputDir, see emit
}

// New creates a generator that writes the client into outputDir.
// importPath is the Go import path of outputDir (e.g. github.com/scalr/go-scalr/v2/scalr);
// generated packages import each other through it, and its last element is the root package name.
// naming configures how spec names are spelled in Go (see LoadNamingConfig).
func New(outputDir, importPath string, naming NamingConfig) *Generator {
	return &Generator{
		outputDir:       outputDir,
		names:           newNamer(naming),
		importPath:      importPath,
		pkgName:         path.Base(importPath),
		typeToSchemaMap: make(map[string]string),
		files:           make(map[string][]byte),
	}
}

// Generate generates the API client.
//
// The whole client is generated and formatted in memory first; the output directory is
// only changed once that succeeded, so a failed run leaves it as it was.
func (g *Generator) Generate(specPath string) error {
	log.Printf("Reading OpenAPI spec from %s", specPath)

	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	loader.ReadFromURIFunc = func(l *openapi3.Loader, u *url.URL) ([]byte, error) {
		if strings.Contains(u.Path, "/examples/") || strings.HasPrefix(u.Path, "examples/") {
			// Ignore the examples.
			return []byte("value: {}"), nil
		}
		return openapi3.DefaultReadFromURI(l, u)
	}

	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		return fmt.Errorf("failed to load spec: %w", err)
	}
	if doc.Components == nil {
		doc.Components = &openapi3.Components{} // optional in the spec, assumed below
	}

	log.Printf("Loaded %d schemas, %d paths", len(doc.Components.Schemas), len(doc.Paths.Map()))

	// Examples don't affect the generated code (and external ones aren't even loaded, see above).
	if err := doc.Validate(loader.Context, openapi3.DisableExamplesValidation()); err != nil {
		return fmt.Errorf("invalid spec: %w", err)
	}

	if err := g.names.normalizeSchemaNames(doc); err != nil {
		return fmt.Errorf("failed to normalize schema names: %w", err)
	}

	if err := g.parseSpecMetadata(doc); err != nil {
		return fmt.Errorf("failed to parse spec metadata: %w", err)
	}

	log.Printf("Detected API base path: %s", g.basePath)
	if g.preferHeader != "" {
		log.Printf("Detected \"Prefer\" header: %q", g.preferHeader)
	}

	log.Println("Generating schemas...")
	if err := g.generateSchemas(doc, "schemas"); err != nil {
		return fmt.Errorf("failed to generate schemas: %w", err)
	}

	log.Println("Generating operations...")
	if err := g.generateOperations(doc, "ops"); err != nil {
		return fmt.Errorf("failed to generate operations: %w", err)
	}

	log.Println("Generating main client...")
	if err := g.generateClient(doc, "."); err != nil {
		return fmt.Errorf("failed to generate client: %w", err)
	}

	log.Println("Generating common files...")
	if err := g.generateStatic("."); err != nil {
		return fmt.Errorf("failed to generate common files: %w", err)
	}

	log.Println("Formatting generated code...")
	if err := g.formatOutput(); err != nil {
		return fmt.Errorf("failed to format code: %w", err)
	}

	log.Printf("Writing %d files to %s", len(g.files), g.outputDir)
	if err := g.writeOutput(); err != nil {
		return fmt.Errorf("failed to write output: %w", err)
	}

	log.Println("Generation completed.")
	return nil
}

// Helper to get resource name from operation
func (g *Generator) resourceName(op *openapi3.Operation) string {
	if g.skipped(op) {
		return ""
	}
	if o, ok := g.names.cfg.Operations[op.OperationID]; ok && o.Resource != "" {
		return o.Resource
	}
	return g.specResourceName(op)
}

// specResourceName is the operation's x-resource from the spec, with Go initialisms.
func (g *Generator) specResourceName(op *openapi3.Operation) string {
	if resource, ok := op.Extensions["x-resource"].(string); ok {
		return g.names.fixInitialisms(resource)
	}
	return ""
}

// skipped reports whether naming.toml leaves the operation out of the client.
func (g *Generator) skipped(op *openapi3.Operation) bool {
	return slices.Contains(g.names.cfg.Skip, op.OperationID)
}

// IsGoReservedWord checks if a word is a Go reserved keyword
func IsGoReservedWord(word string) bool {
	reserved := map[string]bool{
		"break": true, "case": true, "chan": true, "const": true, "continue": true,
		"default": true, "defer": true, "else": true, "fallthrough": true, "for": true,
		"func": true, "go": true, "goto": true, "if": true, "import": true,
		"interface": true, "map": true, "package": true, "range": true, "return": true,
		"select": true, "struct": true, "switch": true, "type": true, "var": true,
	}
	return reserved[word]
}

// parseSpecMetadata extracts API configuration from the spec
func (g *Generator) parseSpecMetadata(doc *openapi3.T) error {
	if len(doc.Servers) == 0 {
		return fmt.Errorf("no servers defined in spec")
	}

	server := doc.Servers[0]
	serverURL := server.URL

	// "https://{Domain}/api/iacp/v3" -> "/api/iacp/v3"
	varStart := strings.Index(serverURL, "{")
	varEnd := strings.Index(serverURL, "}")
	if varStart == -1 || varEnd == -1 {
		return fmt.Errorf("invalid server URL format: %s", serverURL)
	}

	g.serverVariable = serverURL[varStart+1 : varEnd]

	pathStart := varEnd + 1
	if pathStart < len(serverURL) {
		g.basePath = serverURL[pathStart:]
	} else {
		g.basePath = ""
	}

	// Detect if Prefer header is required
	if doc.Components != nil && doc.Components.Parameters != nil {
		if preferParam := doc.Components.Parameters["PreferParam"]; preferParam != nil {
			param := preferParam.Value
			if param != nil {
				if param.In == "header" && param.Name == "Prefer" && param.Required {
					if param.Schema != nil && param.Schema.Value != nil {
						if defaultValue, ok := param.Schema.Value.Default.(string); ok {
							g.preferHeader = defaultValue
						}
					}
				}
			}
		}
	}

	return nil
}

// cleanDescription cleans up a description for use in comments
func cleanDescription(desc string) string {
	desc = strings.TrimSpace(desc)
	if desc == "" {
		return ""
	}
	// Replace newlines with spaces
	desc = strings.ReplaceAll(desc, "\n", " ")
	// Remove multiple spaces
	for strings.Contains(desc, "  ") {
		desc = strings.ReplaceAll(desc, "  ", " ")
	}
	return desc
}

// sanitizeGoName converts names to valid Go identifiers
// Returns result in lowerCamelCase, call strcase.ToCamel if needed
func (g *Generator) sanitizeGoName(name string) string {
	// Handle page[number] -> PageNumber
	if strings.Contains(name, "[") {
		name = strings.ReplaceAll(name, "[", " ")
		name = strings.ReplaceAll(name, "]", "")
	}
	// Handle filter[some-thing] -> filterSomeThing, account-id -> accountID
	name = g.names.lowerGoName(name)
	// Escape Go reserved words
	if IsGoReservedWord(name) {
		name += "_"
	}
	return name
}
