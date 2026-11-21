package generator

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/iancoleman/strcase"
)

//go:embed templates/operations.tpl
var operationsTemplate string

// generateOperations generates resource client files
func (g *Generator) generateOperations(doc *openapi3.T, outputDir string) error {
	// Group operations by resource
	resourceOps := make(map[string][]Operation)
	specOps := make(map[string]bool)

	for path, pathItem := range doc.Paths.Map() {
		for method, op := range pathItem.Operations() {
			if op == nil {
				continue
			}
			specOps[op.OperationID] = true
			if g.skipped(op) {
				continue
			}
			if !isSupportedMethod(method) {
				return fmt.Errorf("unsupported HTTP method %s for path %s", method, path)
			}

			resource := g.resourceName(op)
			if resource == "" {
				return fmt.Errorf(
					"operation %s (%s %s) has no x-resource: set operations.%s.resource in naming.toml or add it to skip",
					op.OperationID,
					strings.ToUpper(method),
					path,
					op.OperationID,
				)
			}
			operation, err := g.parseOperation(path, method, op, doc, g.specResourceName(op), resource)
			if err != nil {
				return err
			}
			resourceOps[resource] = append(resourceOps[resource], operation)
		}
	}

	if err := g.checkNamingConfig(specOps, resourceOps); err != nil {
		return err
	}

	// Each resource's operations reside in its own package
	tmpl, err := template.New("operations").Funcs(template.FuncMap{
		"trimPrefix": strings.TrimPrefix,
		"contains":   strings.Contains,
	}).Parse(operationsTemplate)
	if err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	for resource, ops := range resourceOps {
		resourceDir := filepath.Join(outputDir, packageName(resource))
		if err := os.MkdirAll(resourceDir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", resourceDir, err)
		}

		fileName := strcase.ToSnake(resource) + ".gen.go"
		filePath := filepath.Join(resourceDir, fileName)

		// Sort operations by name
		sort.Slice(ops, func(i, j int) bool {
			return ops[i].Name < ops[j].Name
		})

		data := ResourceClientData{
			PackageName:  packageName(resource),
			ResourceName: resource,
			ImportPath:   g.importPath,
			Operations:   ops,
		}

		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			return fmt.Errorf("failed to execute template for %s: %w", resource, err)
		}

		if err := os.WriteFile(filePath, buf.Bytes(), 0644); err != nil {
			return fmt.Errorf("failed to write %s: %w", fileName, err)
		}
	}

	return nil
}

// ResourceClientData holds template data for a resource client
type ResourceClientData struct {
	PackageName  string
	ResourceName string
	ImportPath   string // Import path of the generated root package
	Operations   []Operation
}

// Operation represents an API operation
type Operation struct {
	OperationID          string
	Name                 string
	Method               string
	Path                 string
	Description          string
	PathParameters       []Parameter
	QueryParams          []QueryParam  // Options fields, except filters
	Filters              []FilterField // filter[...] parameters, generated as the fields of FilterType
	FilterType           string        // Name of the filter struct, e.g. ListWorkspacesFilter
	Returns              string        // Return type
	RequestType          string        // Request body type (schemas.WorkspaceRequest, schemas.TagRelationshipFieldsetsListingDocument, etc.)
	IsRelationshipOp     bool          // Is this a relationship operation (needs special handling)
	RelationshipType     string        // JSON:API type of the IDs a relationship operation sends, e.g. "tags"
	BodyName             string        // Name of the request body parameter: "ids" for relationship operations, else "req"
	IsList               bool          // Is this a listing operation
	HasBody              bool          // Has request body
	ReturnsData          bool          // Returns data (vs void)
	ReturnsStream        bool          // Returns the response body as a stream (no JSON schema): io.ReadCloser
	ReturnsRelationships bool          // Whether the return type has relationships field
	UsesPlainJSON        bool          // True if request body is plain JSON (not JSON:API)
	Unwrapped            bool          // Plain JSON response without a "data" envelope: decoded directly into the return type
	Paginated            bool          // List operation with page[number] and page[size]: generated as an iterator plus a Page method
	ItemType             string        // Element type of a list operation, e.g. schemas.Workspace
	RawName              string        // Name of the method returning the undecoded response (unexported for paginated lists)
}

// Parameter represents an operation path parameter
type Parameter struct {
	Name   string
	GoName string
	Type   string
}

// parseOperation parses an OpenAPI operation
func (g *Generator) parseOperation(
	path, method string,
	op *openapi3.Operation,
	doc *openapi3.T,
	specResource string, // x-resource from the spec, used to recognize the resource's own schemas
	resource string, // resource the operation is generated in (may be overridden in naming.toml)
) (Operation, error) {
	operation := Operation{
		OperationID: op.OperationID,
		Method:      strings.ToUpper(method),
		Path:        path,
		Description: cleanDescription(op.Description),
	}

	// Parse path parameters
	for _, paramRef := range op.Parameters {
		if paramRef.Value == nil {
			continue
		}
		param := paramRef.Value
		if param.In != openapi3.ParameterInPath {
			continue
		}
		operation.PathParameters = append(operation.PathParameters, Parameter{
			GoName: g.sanitizeGoName(param.Name),
			Name:   param.Name,
			Type:   "string",
		})
	}

	// Check if has request body and extract request type
	if op.RequestBody != nil && op.RequestBody.Value != nil {
		operation.HasBody = true
		reqType, isRelationship, usesPlainJSON := g.getRequestBodyType(
			op.RequestBody.Value,
			doc,
			specResource,
			path,
			method,
		)
		operation.RequestType = reqType
		operation.IsRelationshipOp = isRelationship
		operation.UsesPlainJSON = usesPlainJSON
		operation.BodyName = "req"
		if isRelationship {
			operation.BodyName = "ids"
			operation.RelationshipType = relationshipResourceType(op.RequestBody.Value, doc)
			if operation.RelationshipType == "" {
				return Operation{}, fmt.Errorf(
					"%s: cannot determine the JSON:API type of the relationship",
					op.OperationID,
				)
			}
		}
	}

	// Determine return type from response
	if responses := op.Responses; responses != nil {
		switch resp := successResponse(responses); {
		case resp != nil && resp.Value != nil:
			operation.ReturnsData = true
			returnType, isStream, unwrapped := g.getResponseType(resp.Value, doc, path, method)
			operation.Returns = returnType
			operation.ReturnsStream = isStream
			operation.Unwrapped = unwrapped
			operation.IsList = strings.Contains(operation.Returns, "[]")
			operation.ReturnsRelationships = g.schemaHasRelationships(resp.Value, doc)
		case hasRedirect(responses):
			// Only a redirect, e.g. to a file in blob storage: the HTTP client follows it,
			// and the content is returned as a stream.
			operation.ReturnsData = true
			operation.ReturnsStream = true
			operation.Returns = "io.ReadCloser"
		}
	}

	// The method name depends on whether the operation is a list, and the per-operation
	// types (options, filters, enums) are named after the method.
	operation.Name = g.names.methodName(g.names.goName(op.OperationID), resource, operation.IsList)
	if o, ok := g.names.cfg.Operations[op.OperationID]; ok && o.Name != "" {
		operation.Name = o.Name
	}

	qps, filters, err := g.parseQueryParams(operation.Name, op.Parameters)
	if err != nil {
		return Operation{}, err
	}
	operation.QueryParams = qps
	operation.Filters = filters
	if len(filters) > 0 {
		operation.FilterType = operation.Name + "Filter"
	}

	operation.ItemType = strings.TrimPrefix(operation.Returns, "[]*")
	operation.Paginated = operation.IsList && operation.ReturnsData &&
		hasQueryParam(operation.QueryParams, "page[number]") && hasQueryParam(operation.QueryParams, "page[size]") &&
		!strings.Contains(operation.Returns, "interface{}")
	// The undecoded response is an implementation detail: every operation returns its content.
	operation.RawName = lowerFirst(operation.Name) + "Raw"

	return operation, nil
}

// hasQueryParam reports whether params contains a parameter with the given name.
func hasQueryParam(params []QueryParam, name string) bool {
	for _, p := range params {
		if p.Name == name {
			return true
		}
	}
	return false
}

// lowerFirst lowercases the first letter of an identifier, unexporting it.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// successResponse picks the response an operation returns on success: the first 2xx
// response with content (200, 201, 202, 203), or else a 200/201 without declared content.
func successResponse(responses *openapi3.Responses) *openapi3.ResponseRef {
	for _, code := range []int{200, 201, 202, 203} {
		if r := responses.Status(code); r != nil && r.Value != nil && len(r.Value.Content) > 0 {
			return r
		}
	}
	if r := responses.Status(200); r != nil {
		return r
	}
	return responses.Status(201)
}

// plainJSONSchema returns the name of the schema a plain JSON (application/json) response
// is decoded into, unwrapping a "data" envelope, and whether the response is a list of it
// and whether it has no envelope. ok is false if the response has no plain JSON schema.
func plainJSONSchema(resp *openapi3.Response, doc *openapi3.T) (name string, list, unwrapped, ok bool) {
	content := resp.Content.Get("application/json")
	if content == nil || content.Schema == nil || content.Schema.Ref == "" {
		return "", false, false, false
	}
	root := refName(content.Schema.Ref)
	if s := doc.Components.Schemas[root]; s != nil && s.Value != nil {
		if data := s.Value.Properties["data"]; data != nil {
			switch {
			case data.Ref != "":
				return refName(data.Ref), false, false, true
			case data.Value != nil && data.Value.Items != nil && data.Value.Items.Ref != "":
				return refName(data.Value.Items.Ref), true, false, true
			}
		}
	}
	return root, false, true, true
}

// refName is the schema name of a "#/components/schemas/Name" reference.
func refName(ref string) string {
	return ref[strings.LastIndex(ref, "/")+1:]
}

// getResponseType extracts the return type from a response.
// Returns (type, isPlainText, unwrapped); unwrapped is set for plain JSON without a "data" envelope.
func (g *Generator) getResponseType(
	resp *openapi3.Response,
	doc *openapi3.T,
	path, method string,
) (string, bool, bool) {
	// Check if this is a relationship endpoint (path contains /relationships/)
	isRelationshipEndpoint := strings.Contains(path, "/relationships/")

	// Check for JSON:API content
	if content := resp.Content.Get("application/vnd.api+json"); content != nil {
		if content.Schema != nil && content.Schema.Ref != "" {
			// Extract schema name from $ref
			parts := strings.Split(content.Schema.Ref, "/")
			documentSchemaName := parts[len(parts)-1]

			// Handle relationship listing endpoints (GET /resources/{id}/relationships/{name})
			if isRelationshipEndpoint && method == "GET" {
				// Extract the inner resource type from the relationship document
				itemType := g.extractRelationshipItemType(doc, documentSchemaName)
				if itemType != "" {
					// Return pointer slice for consistency with other list operations
					return "[]*schemas." + itemType, false, false
				}
				// Fallback: try schema name-based detection for edge cases
				if strings.Contains(documentSchemaName, "Relationship") &&
					strings.HasSuffix(documentSchemaName, "ListingDocument") {
					schemaName := strings.TrimSuffix(documentSchemaName, "FieldsetsListingDocument")
					if schemaRef := doc.Components.Schemas[schemaName]; schemaRef != nil {
						return "[]*schemas." + schemaName, false, false
					}
				}
			}

			// Remove "Document" or "ListingDocument" suffix for regular resources
			schemaName := documentSchemaName
			isList := false
			if strings.HasSuffix(schemaName, "ListingDocument") {
				schemaName = strings.TrimSuffix(schemaName, "ListingDocument")
				isList = true
			} else if strings.HasSuffix(schemaName, "Document") {
				schemaName = strings.TrimSuffix(schemaName, "Document")
			}

			// Check if schema actually exists in the spec
			if _, exists := doc.Components.Schemas[schemaName]; !exists {
				// Schema doesn't exist, use interface{}
				if isList {
					return "[]interface{}", false, false
				}
				return "interface{}", false, false
			}

			if isList {
				return "[]*schemas." + schemaName, false, false
			}
			return "*schemas." + schemaName, false, false
		}
	}

	// Plain JSON with a schema: typed like JSON:API responses
	if name, list, unwrapped, ok := plainJSONSchema(resp, doc); ok {
		if list {
			return "[]*schemas." + name, false, false
		}
		return "*schemas." + name, false, unwrapped
	}

	// Check for plain text / binary content (application/octet-stream, text/plain, etc.)
	// If no JSON:API content is found, assume it's plain text
	if len(resp.Content) > 0 {
		// Has content but not JSON:API - likely plain text or binary
		return "io.ReadCloser", true, false
	}

	// No content schema defined at all in OpenAPI spec
	// This typically means it returns plain text or binary data (like logs, files, etc.)
	// Common for endpoints that stream logs or download files
	return "io.ReadCloser", true, false
}

// getRequestBodyType extracts the request body type from a request body
// Returns (requestType, isRelationshipOp, usesPlainJSON)
func (g *Generator) getRequestBodyType(
	reqBody *openapi3.RequestBody,
	doc *openapi3.T,
	resourceName, path, method string,
) (string, bool, bool) {
	// Check if this is a relationship endpoint (path contains /relationships/)
	isRelationshipEndpoint := strings.Contains(path, "/relationships/")

	// Check for JSON:API content first
	content := reqBody.Content.Get("application/vnd.api+json")
	usesPlainJSON := false
	if content == nil {
		// Fall back to plain JSON
		content = reqBody.Content.Get("application/json")
		usesPlainJSON = true // This is not a JSON:API request
	}

	if content != nil && content.Schema != nil && content.Schema.Ref != "" {
		// Extract schema name from $ref
		parts := strings.Split(content.Schema.Ref, "/")
		schemaName := parts[len(parts)-1]

		// Plain JSON bodies are sent as their schema's request variant (tri-state fields)
		if usesPlainJSON {
			return "*schemas." + plainRequestName(schemaName), false, true
		}

		// Check if it's a simple resource Document (e.g., WorkspaceDocument)
		// These should be unwrapped to *Request types
		if schemaName == resourceName+"Document" {
			return "*schemas." + resourceName + "Request", false, usesPlainJSON
		}

		// Handle relationship modification endpoints (POST/PATCH/DELETE /resources/{id}/relationships/{name})
		if isRelationshipEndpoint && (method == "POST" || method == "PATCH" || method == "DELETE") {
			// Extract the inner type from the Document schema
			itemType := g.extractRelationshipItemType(doc, schemaName)
			if itemType != "" {
				// The caller passes the IDs of the related resources
				return "[]string", true, usesPlainJSON
			}
			// Fallback: try schema name-based detection for edge cases
			if strings.Contains(schemaName, "Relationship") || strings.Contains(schemaName, "Fieldsets") {
				// Fallback to original document type if we can't extract
				return "*schemas." + schemaName, false, usesPlainJSON
			}
		}

		// For other Document types, also unwrap *Document -> *Request
		if strings.HasSuffix(schemaName, "Document") {
			baseName := strings.TrimSuffix(schemaName, "Document")
			return "*schemas." + baseName + "Request", false, usesPlainJSON
		}

		// Otherwise keep the schema name as-is (for non-Document schemas)
		return "*schemas." + schemaName, false, usesPlainJSON
	}

	// No $ref found, fall back to default pattern: *schemas.{Resource}Request
	// This is the standard for JSON:API resource operations
	return "*schemas." + resourceName + "Request", false, usesPlainJSON
}

// extractRelationshipItemType extracts the inner type from a relationship document
// e.g., TagRelationshipFieldsetsListingDocument -> "Tag"
func (g *Generator) extractRelationshipItemType(doc *openapi3.T, documentSchemaName string) string {
	schemaRef := doc.Components.Schemas[documentSchemaName]
	if schemaRef == nil || schemaRef.Value == nil {
		return ""
	}

	// Get the data property
	dataProp := schemaRef.Value.Properties["data"]
	if dataProp == nil || dataProp.Value == nil {
		return ""
	}

	// Check if it's an array
	if !dataProp.Value.Type.Is("array") {
		return ""
	}

	// Get the items type
	if dataProp.Value.Items == nil {
		return ""
	}

	// Extract schema name from $ref
	if dataProp.Value.Items.Ref != "" {
		parts := strings.Split(dataProp.Value.Items.Ref, "/")
		relationshipSchemaName := parts[len(parts)-1]

		// Get the relationship schema to extract its JSON:API type
		relationshipSchema := doc.Components.Schemas[relationshipSchemaName]
		if relationshipSchema != nil && relationshipSchema.Value != nil {
			// Look for the 'type' field in the relationship schema
			if typeProp := relationshipSchema.Value.Properties["type"]; typeProp != nil && typeProp.Value != nil {
				// Extract the type enum value
				if len(typeProp.Value.Enum) > 0 {
					if typeVal, ok := typeProp.Value.Enum[0].(string); ok && typeVal != "" {
						// Look up the resource schema for this JSON:API type
						if resourceSchema, exists := g.typeToSchemaMap[typeVal]; exists {
							return resourceSchema
						}
					}
				}
			}
		}

		// Fallback: try to strip "Relationship" suffix
		if strings.HasSuffix(relationshipSchemaName, "Relationship") {
			baseName := strings.TrimSuffix(relationshipSchemaName, "Relationship")

			// Check if the base resource schema exists
			if _, exists := doc.Components.Schemas[baseName]; exists {
				return baseName
			}
		}

		// Last resort: return the relationship schema name as-is
		return relationshipSchemaName
	}

	return ""
}

// schemaHasRelationships checks if a response schema has relationships
func (g *Generator) schemaHasRelationships(resp *openapi3.Response, doc *openapi3.T) bool {
	// Check for JSON:API content
	if content := resp.Content.Get("application/vnd.api+json"); content != nil {
		if content.Schema != nil && content.Schema.Ref != "" {
			// Extract schema name from $ref
			parts := strings.Split(content.Schema.Ref, "/")
			schemaName := parts[len(parts)-1]

			// Remove "Document" or "ListingDocument" suffix
			if strings.HasSuffix(schemaName, "ListingDocument") {
				schemaName = strings.TrimSuffix(schemaName, "ListingDocument")
			} else if strings.HasSuffix(schemaName, "Document") {
				schemaName = strings.TrimSuffix(schemaName, "Document")
			}

			// Check if schema exists and has relationships
			if schemaRef, exists := doc.Components.Schemas[schemaName]; exists {
				if schemaRef.Value != nil {
					// Check if schema has a relationships property
					if schemaRef.Value.Properties != nil {
						if relProp := schemaRef.Value.Properties["relationships"]; relProp != nil &&
							relProp.Value != nil {
							// Has relationships property - check if it's not empty
							return len(relProp.Value.Properties) > 0
						}
					}
				}
			}
		}
	}

	return false
}

// isSupportedMethod reports whether the generator can emit an operation for the
// given HTTP method. Anything else fails generation instead of silently falling
// back to a different method.
func isSupportedMethod(method string) bool {
	switch strings.ToUpper(method) {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// checkNamingConfig fails generation when two operations of a resource get the same method
// name, or when naming.toml refers to operations or resources that no longer exist, so
// stale configuration and renames in the spec don't go unnoticed.
func (g *Generator) checkNamingConfig(specOps map[string]bool, resourceOps map[string][]Operation) error {
	var problems []string
	for resource, ops := range resourceOps {
		byName := make(map[string]string, len(ops))
		for _, op := range ops {
			if other, dup := byName[op.Name]; dup {
				problems = append(problems, fmt.Sprintf(
					"%s: operations %s and %s are both named %s; set a name for one of them in naming.toml",
					resource, other, op.OperationID, op.Name))
			}
			byName[op.Name] = op.OperationID
		}
	}
	for _, id := range g.names.cfg.Skip {
		if !specOps[id] {
			problems = append(problems, fmt.Sprintf("skip: operation %s is not in the spec", id))
		}
	}
	for id := range g.names.cfg.Operations {
		if !specOps[id] {
			problems = append(problems, fmt.Sprintf("operations.%s: operation is not in the spec", id))
		}
	}
	for resource := range g.names.cfg.Resources {
		if _, ok := resourceOps[resource]; !ok {
			problems = append(problems, fmt.Sprintf("resources.%s: resource has no operations", resource))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("naming:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// plainRequestName is the name of the request variant of a plain JSON schema:
// WorkspaceSchedule → WorkspaceScheduleRequest; names already ending in Request are kept.
func plainRequestName(schema string) string {
	if strings.HasSuffix(schema, "Request") {
		return schema
	}
	return schema + "Request"
}

// hasRedirect reports whether the responses declare a redirect status.
func hasRedirect(responses *openapi3.Responses) bool {
	for _, code := range []int{301, 302, 303, 307, 308} {
		if responses.Status(code) != nil {
			return true
		}
	}
	return false
}

// relationshipResourceType returns the JSON:API type of the resource identifiers in a
// relationship request body ({"data": [{"type": ..., "id": ...}]}), from the type enum of
// the identifier schema.
func relationshipResourceType(body *openapi3.RequestBody, doc *openapi3.T) string {
	content := body.Content.Get("application/vnd.api+json")
	if content == nil || content.Schema == nil || content.Schema.Ref == "" {
		return ""
	}
	document := doc.Components.Schemas[refName(content.Schema.Ref)]
	if document == nil || document.Value == nil {
		return ""
	}
	data := document.Value.Properties["data"]
	if data == nil || data.Value == nil || data.Value.Items == nil || data.Value.Items.Value == nil {
		return ""
	}
	typeProp := data.Value.Items.Value.Properties["type"]
	if typeProp == nil || typeProp.Value == nil || len(typeProp.Value.Enum) == 0 {
		return ""
	}
	t, _ := typeProp.Value.Enum[0].(string)
	return t
}
