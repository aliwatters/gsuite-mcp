package common

import (
	"encoding/json"
	"fmt"
	"log"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolOption configures a tool built by [NewTool].
type ToolOption func(*toolDraft)

// PropertyOption configures one property in a tool input schema.
type PropertyOption func(map[string]any)

type toolDraft struct {
	name        string
	description string
	properties  map[string]any
	required    []string
	annotations *mcp.ToolAnnotations
}

// NewTool builds an MCP tool whose InputSchema is an explicit JSON Schema
// object (draft 2020-12). The schema is resolved with the same validator the
// official SDK uses, and NewTool panics if that schema is rejected: a bad
// schema is a registration bug, not a runtime tool error.
//
// [mcp.Server.AddTool] checks that the schema is a JSON object of type
// "object". It does not validate call arguments. Handlers keep the existing
// argument checks, including strict enum parsing.
func NewTool(name string, opts ...ToolOption) *mcp.Tool {
	draft := &toolDraft{
		name:       name,
		properties: map[string]any{},
		required:   []string{},
	}
	for _, opt := range opts {
		opt(draft)
	}
	schema := map[string]any{
		"type":       "object",
		"properties": draft.properties,
		"required":   slices.Clone(draft.required),
	}
	if err := validateInputSchema(name, schema); err != nil {
		log.Printf("%v", err)
		panic(err)
	}
	return &mcp.Tool{
		Name:        name,
		Description: draft.description,
		InputSchema: schema,
		Annotations: draft.annotations,
	}
}

func validateInputSchema(name string, schema map[string]any) error {
	raw, err := json.Marshal(schema)
	if err != nil {
		return fmt.Errorf("tool %s: marshal input schema: %w", name, err)
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("tool %s: input schema is not JSON Schema: %w", name, err)
	}
	if parsed.Type != "object" {
		return fmt.Errorf("tool %s: input schema type = %q, want %q", name, parsed.Type, "object")
	}
	if _, err := parsed.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true}); err != nil {
		return fmt.Errorf("tool %s: input schema rejected by JSON Schema validator: %w", name, err)
	}
	return nil
}

func setProperty(draft *toolDraft, name string, schema map[string]any) {
	if required, ok := schema["required"].(bool); ok && required {
		delete(schema, "required")
		if !slices.Contains(draft.required, name) {
			draft.required = append(draft.required, name)
		}
	}
	draft.properties[name] = schema
}

// WithDescription sets the tool description.
func WithDescription(description string) ToolOption {
	return func(draft *toolDraft) {
		draft.description = description
	}
}

// WithAnnotations sets MCP tool annotations (such as ReadOnlyHint).
func WithAnnotations(ann *mcp.ToolAnnotations) ToolOption {
	return func(draft *toolDraft) {
		if ann == nil {
			draft.annotations = nil
			return
		}
		cloned := *ann
		if ann.DestructiveHint != nil {
			cloned.DestructiveHint = new(*ann.DestructiveHint)
		}
		if ann.OpenWorldHint != nil {
			cloned.OpenWorldHint = new(*ann.OpenWorldHint)
		}
		draft.annotations = &cloned
	}
}

// WithReadOnlyHint marks the tool as read-only via [mcp.ToolAnnotations].
func WithReadOnlyHint() ToolOption {
	return func(draft *toolDraft) {
		if draft.annotations == nil {
			draft.annotations = &mcp.ToolAnnotations{ReadOnlyHint: true}
			return
		}
		draft.annotations.ReadOnlyHint = true
	}
}

// WithString adds a string property.
func WithString(name string, opts ...PropertyOption) ToolOption {
	return func(draft *toolDraft) {
		setProperty(draft, name, propertySchema("string", opts))
	}
}

// WithNumber adds a number property. JSON numbers arrive as float64.
func WithNumber(name string, opts ...PropertyOption) ToolOption {
	return func(draft *toolDraft) {
		setProperty(draft, name, propertySchema("number", opts))
	}
}

// WithBoolean adds a boolean property.
func WithBoolean(name string, opts ...PropertyOption) ToolOption {
	return func(draft *toolDraft) {
		setProperty(draft, name, propertySchema("boolean", opts))
	}
}

// WithObject adds an object property.
func WithObject(name string, opts ...PropertyOption) ToolOption {
	return func(draft *toolDraft) {
		setProperty(draft, name, propertySchema("object", opts))
	}
}

// WithArray adds an array property. Item schema is unset unless a property
// option such as [WithStringItems] sets it. An omitted items schema accepts
// any elements under JSON Schema draft 2020-12.
func WithArray(name string, opts ...PropertyOption) ToolOption {
	return func(draft *toolDraft) {
		setProperty(draft, name, propertySchema("array", opts))
	}
}

func propertySchema(jsonType string, opts []PropertyOption) map[string]any {
	schema := map[string]any{"type": jsonType}
	for _, opt := range opts {
		opt(schema)
	}
	return schema
}

// Description sets a property description.
func Description(description string) PropertyOption {
	return func(schema map[string]any) {
		schema["description"] = description
	}
}

// Required marks a property as required.
func Required() PropertyOption {
	return func(schema map[string]any) {
		schema["required"] = true
	}
}

// Enum restricts a string property to the given values.
func Enum(values ...string) PropertyOption {
	return func(schema map[string]any) {
		schema["enum"] = values
	}
}

// WithStringItems sets an array property's items schema to type string.
func WithStringItems(opts ...PropertyOption) PropertyOption {
	return func(schema map[string]any) {
		setArrayItemsSchema(schema, "string", opts)
	}
}

// WithObjectItems sets an array property's items schema to type object.
func WithObjectItems(opts ...PropertyOption) PropertyOption {
	return func(schema map[string]any) {
		setArrayItemsSchema(schema, "object", opts)
	}
}

func setArrayItemsSchema(schema map[string]any, itemType string, opts []PropertyOption) {
	items := map[string]any{"type": itemType}
	for _, opt := range opts {
		opt(items)
	}
	delete(items, "required")
	schema["items"] = items
}

// SchemaType returns the JSON Schema type of an input schema object.
func SchemaType(schema any) string {
	object, ok := schema.(map[string]any)
	if !ok || object == nil {
		return ""
	}
	kind, _ := object["type"].(string)
	return kind
}

// SchemaProperties returns the properties object of an input schema.
// Client-side schemas unmarshal as map[string]any. A missing properties
// object returns nil.
func SchemaProperties(schema any) map[string]any {
	object, ok := schema.(map[string]any)
	if !ok || object == nil {
		return nil
	}
	props, _ := object["properties"].(map[string]any)
	return props
}

// SchemaRequired returns required property names in schema order.
// Values produced by JSON unmarshaling are []any; values still held as the
// schema built by [NewTool] are []string.
func SchemaRequired(schema any) []string {
	object, ok := schema.(map[string]any)
	if !ok || object == nil {
		return nil
	}
	switch required := object["required"].(type) {
	case []string:
		return required
	case []any:
		names := make([]string, 0, len(required))
		for _, item := range required {
			name, ok := item.(string)
			if !ok {
				continue
			}
			names = append(names, name)
		}
		return names
	default:
		return nil
	}
}
