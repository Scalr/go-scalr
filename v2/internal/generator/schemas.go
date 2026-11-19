package generator

import (
	"bytes"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/template"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/iancoleman/strcase"
)

//go:embed templates/schema.tpl
var schemaTemplate string

//go:embed templates/simple_schema.tpl
var simpleSchemaTemplate string

//go:embed templates/document_schema.tpl
var documentSchemaTemplate string

//go:embed templates/plain_schema.tpl
var plainSchemaTemplate string

// generateSchemas generates all schema types
func (g *Generator) generateSchemas(doc *openapi3.T, outputDir string) error {
	tmpl, err := template.New("schema").Funcs(template.FuncMap{"omitOption": omitOption}).Parse(schemaTemplate)
	if err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	// Collect all top-level schema names to avoid collisions with nested structs
	topLevelSchemas := make(map[string]bool)
	for name := range doc.Components.Schemas {
		topLevelSchemas[name] = true
	}

	// Collect canonical resource names from x-resource in operations
	// These are the "main" schemas for each resource
	canonicalResources := make(map[string]bool)
	for _, pathItem := range doc.Paths.Map() {
		for _, op := range pathItem.Operations() {
			if op == nil {
				continue
			}
			if resource := g.resourceName(op); resource != "" {
				canonicalResources[resource] = true
			}
		}
	}

	// Build mapping of JSON:API type -> Schema name
	// This is used for relationships to find the correct Go type
	// When multiple schemas share the same JSON:API type, prefer the one referenced in x-resource
	g.typeToSchemaMap = make(map[string]string)
	for name, schemaRef := range doc.Components.Schemas {
		if schemaRef.Value == nil || !isResourceSchema(schemaRef.Value) {
			continue
		}

		// Extract the JSON:API type from the schema's type field
		typeName := extractTypeName(schemaRef.Value)
		if typeName != "" {
			// If type is already mapped, prefer the canonical resource (from x-resource)
			if existing, ok := g.typeToSchemaMap[typeName]; ok {
				// Replace if current schema is canonical and existing is not
				if canonicalResources[name] && !canonicalResources[existing] {
					g.typeToSchemaMap[typeName] = name
				}
				// Keep existing if it's canonical or both/neither are canonical
			} else {
				// First time seeing this type
				g.typeToSchemaMap[typeName] = name
			}
		}
	}

	// Collect schema names used in request bodies
	requestBodySchemas := make(map[string]bool)
	plainRequestSchemas := make(map[string]bool) // plain JSON (not JSON:API) request bodies
	for _, pathItem := range doc.Paths.Map() {
		for _, op := range pathItem.Operations() {
			if op == nil || op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}

			// Check JSON:API content
			content := op.RequestBody.Value.Content.Get("application/vnd.api+json")
			plain := false
			if content == nil {
				content = op.RequestBody.Value.Content.Get("application/json")
				plain = true
			}

			if content != nil && content.Schema != nil && content.Schema.Ref != "" {
				schemaName := refName(content.Schema.Ref)
				if plain {
					plainRequestSchemas[schemaName] = true
				} else {
					requestBodySchemas[schemaName] = true
				}
			}
		}
	}

	// Generate each resource schema into the schemas directory
	for name, schemaRef := range doc.Components.Schemas {
		if schemaRef.Value == nil {
			continue
		}

		// Skip non-JSON:API resource schemas (they don't have 'type' field)
		if !isResourceSchema(schemaRef.Value) {
			continue
		}

		fileName := strcase.ToSnake(name) + ".gen.go"
		filePath := filepath.Join(outputDir, fileName)

		data := g.buildSchemaData(name, schemaRef.Value, topLevelSchemas)

		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			return fmt.Errorf("failed to execute template for %s: %w", name, err)
		}

		if err := os.WriteFile(filePath, buf.Bytes(), 0644); err != nil {
			return fmt.Errorf("failed to write %s: %w", fileName, err)
		}
	}

	// Collect all schemas referenced by Document schemas
	referencedSchemas := make(map[string]bool)
	for name := range requestBodySchemas {
		schemaRef := doc.Components.Schemas[name]
		if schemaRef == nil || schemaRef.Value == nil {
			continue
		}

		// Collect schemas referenced in the data field
		if dataProp := schemaRef.Value.Properties["data"]; dataProp != nil {
			if dataProp.Ref != "" {
				parts := strings.Split(dataProp.Ref, "/")
				referencedSchemas[parts[len(parts)-1]] = true
			} else if dataProp.Value != nil && dataProp.Value.Items != nil && dataProp.Value.Items.Ref != "" {
				parts := strings.Split(dataProp.Value.Items.Ref, "/")
				referencedSchemas[parts[len(parts)-1]] = true
			}
		}
	}

	// Generate Document schemas used in request bodies
	for name := range requestBodySchemas {
		schemaRef := doc.Components.Schemas[name]
		if schemaRef == nil || schemaRef.Value == nil {
			continue
		}

		// Skip if already generated (it's a resource schema)
		if isResourceSchema(schemaRef.Value) {
			continue
		}

		// Generate Document schema
		if err := g.generateDocumentSchema(name, schemaRef.Value, outputDir); err != nil {
			return fmt.Errorf("failed to generate document schema %s: %w", name, err)
		}
	}

	// Generate referenced schemas (like TagRelationship)
	for name := range referencedSchemas {
		schemaRef := doc.Components.Schemas[name]
		if schemaRef == nil || schemaRef.Value == nil {
			continue
		}

		// Skip if already generated
		if isResourceSchema(schemaRef.Value) {
			continue
		}

		// Generate simple schema
		if err := g.generateSimpleSchema(name, schemaRef.Value, outputDir); err != nil {
			return fmt.Errorf("failed to generate simple schema %s: %w", name, err)
		}
	}

	return g.generatePlainSchemas(doc, plainRequestSchemas, outputDir)
}

// generatePlainSchemas generates the structs of plain JSON (not JSON:API) bodies: a
// tri-state …Request variant for request bodies, and a plain struct for response bodies
// and the schemas they refer to.
func (g *Generator) generatePlainSchemas(doc *openapi3.T, requests map[string]bool, outputDir string) error {
	generated := make(map[string]string) // Go type name -> schema
	generate := func(schema, typeName string, request bool) error {
		ref := doc.Components.Schemas[schema]
		if ref == nil || ref.Value == nil {
			return fmt.Errorf("plain JSON schema %s is not defined", schema)
		}
		if other, dup := generated[typeName]; dup {
			return fmt.Errorf("schemas %s and %s both generate type %s", other, schema, typeName)
		}
		generated[typeName] = schema
		return g.generatePlainSchema(typeName, ref.Value, request, outputDir)
	}

	for _, name := range slices.Sorted(maps.Keys(requests)) {
		if err := generate(name, plainRequestName(name), true); err != nil {
			return err
		}
	}

	// Response schemas, then the schemas they refer to.
	var queue []string
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op == nil || op.Responses == nil || g.skipped(op) {
				continue
			}
			if resp := successResponse(op.Responses); resp != nil && resp.Value != nil {
				if name, _, _, ok := plainJSONSchema(resp.Value, doc); ok {
					queue = append(queue, name)
				}
			}
		}
	}
	seen := make(map[string]bool)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		ref := doc.Components.Schemas[name]
		if seen[name] || ref == nil || ref.Value == nil || isResourceSchema(ref.Value) {
			continue // JSON:API resources are generated already
		}
		seen[name] = true
		if err := generate(name, name, false); err != nil {
			return err
		}
		for _, prop := range ref.Value.Properties {
			if prop.Ref != "" {
				queue = append(queue, refName(prop.Ref))
			} else if prop.Value != nil && prop.Value.Items != nil && prop.Value.Items.Ref != "" {
				queue = append(queue, refName(prop.Value.Items.Ref))
			}
		}
	}
	return nil
}

// generatePlainSchema writes the struct of a plain JSON schema. Request variants wrap
// every field in value.Value with omitzero, like JSON:API request structs, so a field can
// be left out, set, or sent as null.
func (g *Generator) generatePlainSchema(
	typeName string,
	schema *openapi3.Schema,
	request bool,
	outputDir string,
) error {
	names := slices.Sorted(maps.Keys(schema.Properties))
	fields := make([]string, 0, len(names))
	for _, name := range names {
		prop := schema.Properties[name]
		if prop == nil || prop.Value == nil {
			continue
		}
		goName := g.names.goName(g.sanitizeGoName(name))
		if request {
			base := *prop.Value
			base.Nullable = false
			fields = append(
				fields,
				fmt.Sprintf("%s *value.Value[%s] `json:\"%s,omitzero\"`", goName, g.schemaToGoType(&base), name),
			)
		} else {
			fields = append(fields, fmt.Sprintf("%s %s `json:\"%s,omitempty\"`", goName, g.schemaToGoType(prop.Value), name))
		}
	}

	tmpl, err := template.New("plain").Parse(plainSchemaTemplate)
	if err != nil {
		return fmt.Errorf("failed to parse plain schema template: %w", err)
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, struct {
		Name, Description, ImportPath string
		Fields                        []string
		UsesValue                     bool
	}{typeName, cleanDescription(schema.Description), g.importPath, fields, request && len(fields) > 0})
	if err != nil {
		return fmt.Errorf("failed to execute plain schema template for %s: %w", typeName, err)
	}
	return os.WriteFile(filepath.Join(outputDir, strcase.ToSnake(typeName)+".gen.go"), buf.Bytes(), 0o644)
}

// isResourceSchema checks if a schema is a JSON:API resource
func isResourceSchema(schema *openapi3.Schema) bool {
	if schema.Properties == nil {
		return false
	}
	// JSON:API resources have 'type', 'id', 'attributes', 'relationships'
	_, hasType := schema.Properties["type"]
	_, hasAttrs := schema.Properties["attributes"]
	return hasType && hasAttrs
}

// extractTypeName extracts the JSON:API type name from the schema's type field enum
func extractTypeName(schema *openapi3.Schema) string {
	if schema.Properties == nil {
		return ""
	}

	typeField := schema.Properties["type"]
	if typeField == nil || typeField.Value == nil {
		return ""
	}

	// The type field should have an enum with a single value
	if len(typeField.Value.Enum) > 0 {
		if typeName, ok := typeField.Value.Enum[0].(string); ok {
			return typeName
		}
	}

	return ""
}

// SchemaData holds template data for a schema
type SchemaData struct {
	ImportPath           string // Import path of the generated root package
	Name                 string
	TypeName             string // JSON:API type name (e.g., "workspaces")
	Description          string
	Attributes           []Attribute
	Relationships        []Relationship
	LinksFields          []NestedField // non-nil = generate typed ${Name}Links struct
	LinksIsMap           bool          // true = use map[string]string (generic links)
	NestedStructs        []NestedStruct
	RequestNestedStructs []NestedStruct
	EnumTypes            []EnumType
}

// EnumType represents an enum type definition
type EnumType struct {
	Name        string
	Description string
	BaseType    string // "string" or "int"
	Values      []EnumValue
}

// EnumValue represents a single enum constant
type EnumValue struct {
	Name        string
	Value       string
	Description string
}

// Attribute represents a schema attribute
type Attribute struct {
	Name         string
	JSONName     string
	ResponseType string // Type for response structs (plain types)
	RequestType  string // Type for request structs (Value wrapped)
	Description  string
	ReadOnly     bool
}

// NestedStruct represents a nested object structure within attributes
type NestedStruct struct {
	Name        string
	Description string
	Fields      []NestedField
	EnumTypes   []EnumType
}

// NestedField represents a field in a nested struct
type NestedField struct {
	Name        string
	JSONName    string
	Type        string
	Description string
	ReadOnly    bool
}

// Relationship represents a schema relationship
type Relationship struct {
	Name        string
	JSONName    string
	Type        string // The target schema type
	Description string
	ToMany      bool
	ReadOnly    bool // If true, only include in response, not in request
}

// buildSchemaData builds template data from OpenAPI schema
func (g *Generator) buildSchemaData(name string, schema *openapi3.Schema, topLevelSchemas map[string]bool) SchemaData {
	data := SchemaData{
		ImportPath:  g.importPath,
		Name:        name,
		TypeName:    extractTypeName(schema),
		Description: cleanDescription(schema.Description),
	}

	// Process attributes
	if attrSchema := schema.Properties["attributes"]; attrSchema != nil && attrSchema.Value != nil {
		for attrName, attrRef := range attrSchema.Value.Properties {
			if attrRef.Value == nil {
				continue
			}

			// Check if this is a nested object that should be a struct
			var responseType, requestType string
			if attrRef.Value.Type.Is("object") && attrRef.Value.Properties != nil && len(attrRef.Value.Properties) > 0 {
				// Create nested structs for this object (both response and request versions)
				baseStructName := name + g.names.goName(attrName)

				// Avoid collision with top-level schemas
				if topLevelSchemas[baseStructName] {
					baseStructName = name + g.names.goName(attrName) + "Nested"
				}

				// Response version (plain types), with the structs of objects nested in it
				data.NestedStructs = append(data.NestedStructs,
					g.buildNestedStruct(baseStructName, baseStructName, attrRef.Value, false)...)

				// Add pointer if nullable for response type
				if attrRef.Value.Nullable {
					responseType = "*" + baseStructName
				} else {
					responseType = baseStructName
				}

				// Request version (Value types)
				requestStructName := baseStructName + "Request"
				// Its enum fields reuse the response struct's enum types. Read-only attributes
				// can't be sent, so they get no request variant.
				if !attrRef.Value.ReadOnly {
					data.RequestNestedStructs = append(data.RequestNestedStructs,
						g.buildNestedStruct(requestStructName, baseStructName, attrRef.Value, true)...)
				}

				// Request type: value.Value handles null, so inner type doesn't need pointer
				// value.Value already provides tri-state: unset/null/set
				requestType = "*value.Value[" + requestStructName + "]"
			} else if items := inlineObjectItems(attrRef.Value); items != nil {
				// Array of objects described inline: a struct for the elements
				elemName := g.names.elementTypeName(name, attrName)
				if topLevelSchemas[elemName] {
					elemName += "Nested"
				}
				data.NestedStructs = append(data.NestedStructs, g.buildNestedStruct(elemName, elemName, items, false)...)
				responseType = "[]" + elemName
				if attrRef.Value.Nullable {
					responseType = "*" + responseType
				}
				if !attrRef.Value.ReadOnly {
					data.RequestNestedStructs = append(data.RequestNestedStructs,
						g.buildNestedStruct(elemName+"Request", elemName, items, true)...)
				}
				requestType = "*value.Value[[]" + elemName + "Request]"
			} else {
				// Check if this is an enum field or array of enums
				var enumTypeName string

				// Case 1: Direct enum (e.g., status: enum[...])
				if len(attrRef.Value.Enum) > 0 {
					enumTypeName = name + g.names.goName(attrName)
					enumType := g.buildEnumType(enumTypeName, attrRef.Value)
					data.EnumTypes = append(data.EnumTypes, enumType)
				}

				// Case 2: Array of enums (e.g., types: array[enum[...]])
				if enumTypeName == "" && attrRef.Value.Type.Is("array") {
					if attrRef.Value.Items != nil && attrRef.Value.Items.Value != nil {
						if len(attrRef.Value.Items.Value.Enum) > 0 {
							enumTypeName = g.names.elementTypeName(name, attrName)
							enumType := g.buildEnumType(enumTypeName, attrRef.Value.Items.Value)
							data.EnumTypes = append(data.EnumTypes, enumType)
						}
					}
				}

				if enumTypeName != "" {
					if attrRef.Value.Type.Is("array") {
						// Array of enums: []EnumType
						responseType = "[]" + enumTypeName
						if attrRef.Value.Nullable {
							responseType = "*" + responseType
						}
						requestType = "*value.Value[[]" + enumTypeName + "]"
					} else {
						// Single enum: EnumType
						if attrRef.Value.Nullable {
							responseType = "*" + enumTypeName
						} else {
							responseType = enumTypeName
						}
						requestType = "*value.Value[" + enumTypeName + "]"
					}
				} else {
					// Use standard type
					responseType = g.schemaToGoType(attrRef.Value)

					// For request, get base type without nullable pointer
					// We need to call schemaToGoType with nullable=false to get base type
					baseAttrSchema := *attrRef.Value
					baseAttrSchema.Nullable = false
					baseType := g.schemaToGoType(&baseAttrSchema)

					requestType = "*value.Value[" + baseType + "]"
				}
			}

			attr := Attribute{
				Name:         g.names.goName(attrName),
				JSONName:     attrName,
				ResponseType: responseType,
				RequestType:  requestType,
				Description:  cleanDescription(attrRef.Value.Description),
				ReadOnly:     attrRef.Value.ReadOnly,
			}

			data.Attributes = append(data.Attributes, attr)
		}

		// Sort attributes by name for consistent output
		sort.Slice(data.Attributes, func(i, j int) bool {
			return data.Attributes[i].Name < data.Attributes[j].Name
		})

		// Sort enum types by name for consistent output
		sort.Slice(data.EnumTypes, func(i, j int) bool {
			return data.EnumTypes[i].Name < data.EnumTypes[j].Name
		})

		// Sort nested structs by name for consistent output
		sort.Slice(data.NestedStructs, func(i, j int) bool {
			return data.NestedStructs[i].Name < data.NestedStructs[j].Name
		})
		sort.Slice(data.RequestNestedStructs, func(i, j int) bool {
			return data.RequestNestedStructs[i].Name < data.RequestNestedStructs[j].Name
		})
	}

	// Process relationships
	if relSchema := schema.Properties["relationships"]; relSchema != nil && relSchema.Value != nil {
		for relName, relRef := range relSchema.Value.Properties {
			if relRef.Value == nil {
				continue
			}

			rel := g.parseRelationship(relName, relRef.Value)

			// Skip relationships with no type (schema not found)
			if rel.Type == "" {
				continue
			}

			// Mark read-only relationships (they'll be included in responses but not requests)
			if relRef.Value.ReadOnly {
				rel.ReadOnly = true
			}
			data.Relationships = append(data.Relationships, rel)
		}

		// Sort relationships by name for consistent output
		sort.Slice(data.Relationships, func(i, j int) bool {
			return data.Relationships[i].Name < data.Relationships[j].Name
		})
	}

	// Process links (response-only — never included in request structs)
	if linksRef := schema.Properties["links"]; linksRef != nil && linksRef.Value != nil {
		linksSchema := linksRef.Value
		if len(linksSchema.Properties) > 0 {
			for fieldName, fieldRef := range linksSchema.Properties {
				if fieldRef == nil || fieldRef.Value == nil {
					continue
				}
				data.LinksFields = append(data.LinksFields, NestedField{
					Name:        g.names.goName(fieldName),
					JSONName:    fieldName,
					Type:        g.schemaToGoType(fieldRef.Value),
					Description: cleanDescription(fieldRef.Value.Description),
				})
			}
			sort.Slice(data.LinksFields, func(i, j int) bool {
				return data.LinksFields[i].Name < data.LinksFields[j].Name
			})
		} else if linksSchema.AdditionalProperties.Has != nil {
			data.LinksIsMap = true
		}
	}

	return data
}

// buildEnumType creates an enum type definition from a schema with enum values
func (g *Generator) buildEnumType(typeName string, schema *openapi3.Schema) EnumType {
	enumType := EnumType{
		Name:        typeName,
		Description: cleanDescription(schema.Description),
		BaseType:    "string",
	}

	if schema.Type.Is("integer") {
		enumType.BaseType = "int"
	}

	// Generate enum values
	for _, enumVal := range schema.Enum {
		var valStr string
		var constName string

		switch v := enumVal.(type) {
		case string:
			valStr = v
			constName = typeName + g.names.enumValueName(v)
		case int, int64, float64:
			valStr = fmt.Sprintf("%v", v)
			constName = typeName + g.names.goName(valStr)
		default:
			valStr = fmt.Sprintf("%v", v)
			constName = typeName + g.names.goName(valStr)
		}

		enumType.Values = append(enumType.Values, EnumValue{
			Name:  constName,
			Value: valStr,
		})
	}

	// Sort enum values by name for consistent output
	sort.Slice(enumType.Values, func(i, j int) bool {
		return enumType.Values[i].Name < enumType.Values[j].Name
	})

	return enumType
}

// buildNestedStruct creates a nested struct definition for an object attribute
// If useValue is true, all fields will be wrapped in value.Value (for request structs)
// If useValue is false, fields will use plain types (for response structs)
// buildNestedStruct builds a struct for a nested object, followed by the structs of the
// objects and arrays of objects nested in it. Enum and nested types are named after
// enumPrefix; only the response version (useValue false) declares enum types, so the
// request version (useValue true, same enumPrefix) refers to the same ones.
func (g *Generator) buildNestedStruct(name, enumPrefix string, schema *openapi3.Schema, useValue bool) []NestedStruct {
	var children []NestedStruct
	nested := NestedStruct{
		Name:        name,
		Description: cleanDescription(schema.Description),
	}

	// Process all properties of the nested object
	for fieldName, fieldRef := range schema.Properties {
		if fieldRef.Value == nil {
			continue
		}

		var fieldType string
		var enumTypeName string

		// Check for enums (same logic as in buildSchemaData)
		// Case 1: Direct enum
		if len(fieldRef.Value.Enum) > 0 {
			enumTypeName = enumPrefix + g.names.goName(fieldName)
			if !useValue {
				nested.EnumTypes = append(nested.EnumTypes, g.buildEnumType(enumTypeName, fieldRef.Value))
			}
		}

		// Case 2: Array of enums
		if enumTypeName == "" && fieldRef.Value.Type.Is("array") {
			if fieldRef.Value.Items != nil && fieldRef.Value.Items.Value != nil {
				if len(fieldRef.Value.Items.Value.Enum) > 0 {
					enumTypeName = g.names.elementTypeName(enumPrefix, fieldName)
					if !useValue {
						nested.EnumTypes = append(
							nested.EnumTypes,
							g.buildEnumType(enumTypeName, fieldRef.Value.Items.Value),
						)
					}
				}
			}
		}

		inline := ""
		switch {
		case enumTypeName != "":
		case fieldRef.Value.Type.Is("object") && len(fieldRef.Value.Properties) > 0:
			inline = enumPrefix + g.names.goName(fieldName)
			if useValue {
				if !fieldRef.Value.ReadOnly {
					children = append(children, g.buildNestedStruct(inline+"Request", inline, fieldRef.Value, true)...)
				}
				fieldType = "*value.Value[" + inline + "Request]"
			} else {
				children = append(children, g.buildNestedStruct(inline, inline, fieldRef.Value, false)...)
				fieldType = inline
				if fieldRef.Value.Nullable {
					fieldType = "*" + fieldType
				}
			}
		case inlineObjectItems(fieldRef.Value) != nil:
			items := inlineObjectItems(fieldRef.Value)
			inline = g.names.elementTypeName(enumPrefix, fieldName)
			if useValue {
				if !fieldRef.Value.ReadOnly {
					children = append(children, g.buildNestedStruct(inline+"Request", inline, items, true)...)
				}
				fieldType = "*value.Value[[]" + inline + "Request]"
			} else {
				children = append(children, g.buildNestedStruct(inline, inline, items, false)...)
				fieldType = "[]" + inline
				if fieldRef.Value.Nullable {
					fieldType = "*" + fieldType
				}
			}
		}

		switch {
		case inline != "":
			// Typed in the switch above.
		case enumTypeName != "":
			// Use enum type
			if fieldRef.Value.Type.Is("array") {
				// Array of enums
				if useValue {
					fieldType = "*value.Value[[]" + enumTypeName + "]"
				} else {
					fieldType = "[]" + enumTypeName
					if fieldRef.Value.Nullable {
						fieldType = "*" + fieldType
					}
				}
			} else {
				// Single enum
				if useValue {
					fieldType = "*value.Value[" + enumTypeName + "]"
				} else {
					if fieldRef.Value.Nullable {
						fieldType = "*" + enumTypeName
					} else {
						fieldType = enumTypeName
					}
				}
			}
		default:
			// Use standard type
			if useValue {
				// For request structs: value.Value handles null, so get base type without nullable pointer
				baseFieldSchema := *fieldRef.Value
				baseFieldSchema.Nullable = false
				baseType := g.schemaToGoType(&baseFieldSchema)
				fieldType = "*value.Value[" + baseType + "]"
			} else {
				// For response structs: include nullable pointer if needed
				fieldType = g.schemaToGoType(fieldRef.Value)
			}
		}

		field := NestedField{
			Name:        g.names.goName(fieldName),
			JSONName:    fieldName,
			Type:        fieldType,
			Description: cleanDescription(fieldRef.Value.Description),
			ReadOnly:    fieldRef.Value.ReadOnly,
		}

		nested.Fields = append(nested.Fields, field)
	}

	// Sort fields by name for consistent output
	sort.Slice(nested.Fields, func(i, j int) bool {
		return nested.Fields[i].Name < nested.Fields[j].Name
	})

	// Sort enum types by name for consistent output
	sort.Slice(nested.EnumTypes, func(i, j int) bool {
		return nested.EnumTypes[i].Name < nested.EnumTypes[j].Name
	})

	// Fields come from a map: sort the nested structs too, for consistent output.
	sort.Slice(children, func(i, j int) bool { return children[i].Name < children[j].Name })
	return append([]NestedStruct{nested}, children...)
}

// inlineObjectItems returns the item schema of an array of objects described inline
// (with properties, not a $ref), or nil for any other schema.
func inlineObjectItems(s *openapi3.Schema) *openapi3.Schema {
	if s == nil || !s.Type.Is("array") || s.Items == nil || s.Items.Ref != "" || s.Items.Value == nil {
		return nil
	}
	if items := s.Items.Value; items.Type.Is("object") && len(items.Properties) > 0 {
		return items
	}
	return nil
}

// parseRelationship extracts relationship information
func (g *Generator) parseRelationship(name string, schema *openapi3.Schema) Relationship {
	rel := Relationship{
		Name:        g.names.goName(name),
		JSONName:    name,
		Description: cleanDescription(schema.Description),
	}

	// Look for data property
	dataSchema := schema.Properties["data"]
	if dataSchema == nil || dataSchema.Value == nil {
		return rel
	}

	// Check if to-many (array)
	if dataSchema.Value.Type.Is("array") {
		rel.ToMany = true
		if dataSchema.Value.Items != nil && dataSchema.Value.Items.Value != nil {
			if typeEnum := dataSchema.Value.Items.Value.Properties["type"]; typeEnum != nil && typeEnum.Value != nil {
				if len(typeEnum.Value.Enum) > 0 {
					resourceType := fmt.Sprintf("%v", typeEnum.Value.Enum[0])
					// Look up the schema name from the JSON:API type
					if schemaName, ok := g.typeToSchemaMap[resourceType]; ok {
						rel.Type = schemaName
					} else {
						// Type not found in schema map - this relationship type doesn't have a schema
						// This can happen for internal/admin-only types
						// Empty type means we'll skip generating this relationship
						rel.Type = ""
					}
				}
			}
		}
	} else {
		// To-one relationship
		if typeEnum := dataSchema.Value.Properties["type"]; typeEnum != nil && typeEnum.Value != nil {
			if len(typeEnum.Value.Enum) > 0 {
				resourceType := fmt.Sprintf("%v", typeEnum.Value.Enum[0])
				// Look up the schema name from the JSON:API type
				if schemaName, ok := g.typeToSchemaMap[resourceType]; ok {
					rel.Type = schemaName
				} else {
					// Type not found in schema map - this relationship type doesn't have a schema
					// This can happen for internal/admin-only types
					// Empty type means we'll skip generating this relationship
					rel.Type = ""
				}
			}
		}
	}

	return rel
}

// resolveAnyOf maps an anyOf variant list to a Go type using two rules:
//
//  1. All variants are string-typed (including string enums) → "string"
//     Handles patterns like `anyOf: [SomeEnum, string]` where the enum is
//     a documentation constraint on a string field.
//
//  2. Everything else (named $ref schemas, mixed primitives, external data) →
//     "json.RawMessage": the raw JSON for the caller to decode into whichever
//     concrete type applies, like go-github does for polymorphic event payloads.
func (g *Generator) resolveAnyOf(variants openapi3.SchemaRefs) string {
	if len(variants) == 0 {
		return "json.RawMessage"
	}
	for _, ref := range variants {
		if ref == nil || ref.Value == nil || !ref.Value.Type.Is("string") {
			return "json.RawMessage"
		}
	}
	return "string"
}

// schemaToGoType converts OpenAPI schema type to Go type
func (g *Generator) schemaToGoType(schema *openapi3.Schema) string {
	if schema.Title != "" {
		// Title is set when resolving $refs - use it as the type name
		// Check if nullable to add pointer
		if schema.Nullable {
			return "*" + schema.Title
		}
		return schema.Title
	}

	// Handle anyOf before the type switch.
	if len(schema.AnyOf) > 0 {
		result := g.resolveAnyOf(schema.AnyOf)
		if schema.Nullable {
			return "*" + result
		}
		return result
	}

	var baseType string

	if schema.Type.Is("array") {
		if schema.Items != nil {
			// Check if items has a $ref
			switch {
			case schema.Items.Ref != "":
				// Extract schema name from $ref
				parts := strings.Split(schema.Items.Ref, "/")
				schemaName := parts[len(parts)-1]
				baseType = "[]" + schemaName
			case schema.Items.Value != nil:
				// Otherwise recursively process the items schema
				itemType := g.schemaToGoType(schema.Items.Value)
				baseType = "[]" + itemType
			default:
				baseType = "[]json.RawMessage"
			}
		} else {
			baseType = "[]json.RawMessage"
		}

		// For slices, nullable means the slice itself can be nil
		if schema.Nullable {
			return "*" + baseType
		}
		return baseType
	}

	// Handle enums
	if len(schema.Enum) > 0 {
		baseType = "string" // Enums are strings for now
		if schema.Nullable {
			return "*" + baseType
		}
		return baseType
	}

	// Handle basic types
	switch {
	case schema.Type.Is("string"):
		if schema.Format == "date-time" {
			baseType = "time.Time"
		} else {
			baseType = "string"
		}
	case schema.Type.Is("integer"):
		baseType = "int"
	case schema.Type.Is("number"):
		baseType = "float64"
	case schema.Type.Is("boolean"):
		baseType = "bool"
	case schema.Type.Is("object"):
		if schema.AdditionalProperties.Schema != nil && schema.AdditionalProperties.Schema.Value != nil {
			// additionalProperties: <schema> — typed map
			baseType = "map[string]" + g.schemaToGoType(schema.AdditionalProperties.Schema.Value)
		} else {
			// additionalProperties: true or an object without properties: free-form
			baseType = "map[string]any"
		}
	default:
		// No type: any JSON value. RawMessage keeps it intact (null included) for the caller to decode.
		return "json.RawMessage"
	}

	// Add pointer if nullable
	if schema.Nullable {
		return "*" + baseType
	}

	return baseType
}

// generateDocumentSchema generates a simple Document schema (e.g., TagRelationshipFieldsetsListingDocument)
// These are wrapper types used in request/response bodies, or plain schemas (like Reason)
func (g *Generator) generateDocumentSchema(name string, schema *openapi3.Schema, outputDir string) error {
	fileName := strcase.ToSnake(name) + ".gen.go"
	filePath := filepath.Join(outputDir, fileName)

	// Build the struct
	var fields []string
	isJSONAPIDocument := false

	// Check if has data field (indicates JSON:API document)
	if dataProp := schema.Properties["data"]; dataProp != nil && dataProp.Value != nil {
		dataType := g.schemaToGoType(dataProp.Value)
		fields = append(fields, fmt.Sprintf("\tData %s `json:\"data,omitempty\"`", dataType))
		isJSONAPIDocument = true
	}

	// Add other common JSON:API document fields
	if _, ok := schema.Properties["included"]; ok {
		fields = append(fields, "\tIncluded []map[string]interface{} `json:\"included,omitempty\"`")
		isJSONAPIDocument = true
	}

	if _, ok := schema.Properties["links"]; ok {
		fields = append(fields, "\tLinks map[string]string `json:\"links,omitempty\"`")
		isJSONAPIDocument = true
	}

	if _, ok := schema.Properties["meta"]; ok {
		fields = append(fields, "\tMeta map[string]interface{} `json:\"meta,omitempty\"`")
		isJSONAPIDocument = true
	}

	// If not a JSON:API document, generate all properties (plain schema)
	if !isJSONAPIDocument {
		// Get all property names and sort them for consistent output
		propertyNames := make([]string, 0, len(schema.Properties))
		for fieldName := range schema.Properties {
			propertyNames = append(propertyNames, fieldName)
		}
		sort.Strings(propertyNames)

		for _, fieldName := range propertyNames {
			propRef := schema.Properties[fieldName]
			if propRef == nil || propRef.Value == nil {
				continue
			}

			goFieldName := g.names.goName(fieldName)
			fieldType := g.schemaToGoType(propRef.Value)
			jsonTag := fmt.Sprintf("`json:\"%s,omitempty\"`", fieldName)
			field := fmt.Sprintf("\t%s %s %s", goFieldName, fieldType, jsonTag)
			fields = append(fields, field)
		}
	}

	// Generate the file using template
	tmpl, err := template.New("document").Parse(documentSchemaTemplate)
	if err != nil {
		return fmt.Errorf("failed to parse document template: %w", err)
	}

	data := struct {
		Name        string
		Description string
		Fields      []string
	}{
		Name:        name,
		Description: cleanDescription(schema.Description),
		Fields:      fields,
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("failed to execute document template: %w", err)
	}

	return os.WriteFile(filePath, buf.Bytes(), 0644)
}

// generateSimpleSchema generates a simple schema (e.g., TagRelationship, resource identifiers)
// These are basic structs with a few fields, not full JSON:API resources
func (g *Generator) generateSimpleSchema(name string, schema *openapi3.Schema, outputDir string) error {
	fileName := strcase.ToSnake(name) + ".gen.go"
	filePath := filepath.Join(outputDir, fileName)

	// Build the struct fields
	fields := make([]string, 0, len(schema.Properties))
	hasID := false
	hasType := false
	var typeEnum string

	// Get all property names and sort them for consistent output
	// Exception: for JSON:API resources, put 'type' before 'id' (conventional order)
	propertyNames := make([]string, 0, len(schema.Properties))
	for fieldName := range schema.Properties {
		propertyNames = append(propertyNames, fieldName)
	}

	// Sort with custom comparator: type first, id second, rest alphabetically
	sort.Slice(propertyNames, func(i, j int) bool {
		a, b := propertyNames[i], propertyNames[j]

		// 'type' always comes first
		if a == "type" {
			return true
		}
		if b == "type" {
			return false
		}

		// 'id' comes second (after type)
		if a == "id" {
			return true
		}
		if b == "id" {
			return false
		}

		// Everything else alphabetically
		return a < b
	})

	for _, fieldName := range propertyNames {
		propRef := schema.Properties[fieldName]
		if propRef == nil || propRef.Value == nil {
			continue
		}

		goFieldName := g.names.goName(g.sanitizeGoName(fieldName))
		fieldType := g.schemaToGoType(propRef.Value)
		jsonTag := fmt.Sprintf("`json:\"%s,omitempty\"`", fieldName)

		field := fmt.Sprintf("\t%s %s %s", goFieldName, fieldType, jsonTag)
		fields = append(fields, field)

		// Track if this is a resource-like schema (has id and type)
		if fieldName == "id" {
			hasID = true
		}
		if fieldName == "type" {
			hasType = true
			// Extract type enum value if available
			if len(propRef.Value.Enum) > 0 {
				if typeVal, ok := propRef.Value.Enum[0].(string); ok {
					typeEnum = typeVal
				}
			}
		}
	}

	// Generate the file using template
	tmpl, err := template.New("simple").Parse(simpleSchemaTemplate)
	if err != nil {
		return fmt.Errorf("failed to parse simple schema template: %w", err)
	}

	data := struct {
		Name                   string
		Description            string
		Fields                 []string
		HasResourceLikeMethods bool
		TypeEnum               string
	}{
		Name:                   name,
		Description:            cleanDescription(schema.Description),
		Fields:                 fields,
		HasResourceLikeMethods: hasID && hasType,
		TypeEnum:               typeEnum,
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return fmt.Errorf("failed to execute simple schema template: %w", err)
	}

	return os.WriteFile(filePath, buf.Bytes(), 0644)
}

// omitOption returns the JSON tag option that leaves an unset field out of a request.
// value.Value fields use omitzero, which consults Value.IsZero, so a non-nil but unset
// Value (e.g. &value.Value[T]{} or one after Clear) is omitted too; omitempty would only
// omit a nil pointer. Other fields keep omitempty.
func omitOption(goType string) string {
	if strings.HasPrefix(goType, "*value.Value[") {
		return "omitzero"
	}
	return "omitempty"
}
