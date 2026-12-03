package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"boring-budget/internal/domain"
)

// Schema is a JSON Schema document (draft 2020-12 subset). It marshals as-is
// for tools/list and validates call arguments with Validate.
//
// Supported keywords: type (string or list), properties, required,
// additionalProperties (false only), enum, const, minimum, minLength,
// maxLength, pattern, items, minItems, maxItems, uniqueItems, description,
// default. Unknown keywords are rejected by the registry tests, not here.
type Schema map[string]any

// SchemaError reports the first argument that violates a tool input schema.
type SchemaError struct {
	Path    string
	Message string
}

func (e *SchemaError) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return e.Path + " " + e.Message
}

// Validate checks raw JSON arguments against the schema.
func (s Schema) Validate(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return &SchemaError{Message: "arguments must be valid JSON"}
	}
	if decoder.More() {
		return &SchemaError{Message: "arguments must be a single JSON value"}
	}
	return validateValue(s, value, "")
}

func validateValue(schema Schema, value any, path string) error {
	if expected, ok := schema["const"]; ok && !jsonEqual(expected, value) {
		return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must equal %v", expected)}
	}

	if rawType, ok := schema["type"]; ok {
		types := schemaTypes(rawType)
		matched := false
		for _, typ := range types {
			if matchesType(typ, value) {
				matched = true
				break
			}
		}
		if !matched {
			return &SchemaError{Path: pathOrRoot(path), Message: "must be " + strings.Join(types, " or ")}
		}
	}

	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, candidate := range enum {
			if jsonEqual(candidate, value) {
				found = true
				break
			}
		}
		if !found {
			return &SchemaError{Path: pathOrRoot(path), Message: "must be one of: " + joinEnum(enum)}
		}
	}

	switch typed := value.(type) {
	case map[string]any:
		return validateObject(schema, typed, path)
	case []any:
		return validateArray(schema, typed, path)
	case string:
		return validateString(schema, typed, path)
	case json.Number:
		return validateNumber(schema, typed, path)
	}
	return nil
}

func validateObject(schema Schema, value map[string]any, path string) error {
	properties, _ := schema["properties"].(map[string]Schema)

	if required, ok := schema["required"].([]string); ok {
		for _, name := range required {
			if _, present := value[name]; !present {
				return &SchemaError{Path: joinPath(path, name), Message: "is required"}
			}
		}
	}

	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		propSchema, known := properties[key]
		if !known {
			if additional, ok := schema["additionalProperties"].(bool); ok && !additional {
				return &SchemaError{Path: joinPath(path, key), Message: "is not an allowed property"}
			}
			continue
		}
		if err := validateValue(propSchema, value[key], joinPath(path, key)); err != nil {
			return err
		}
	}
	return nil
}

func validateArray(schema Schema, value []any, path string) error {
	if minItems, ok := schema["minItems"].(int); ok && len(value) < minItems {
		return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must have at least %d items", minItems)}
	}
	if maxItems, ok := schema["maxItems"].(int); ok && len(value) > maxItems {
		return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must have at most %d items", maxItems)}
	}
	if unique, ok := schema["uniqueItems"].(bool); ok && unique {
		for i := range value {
			for j := i + 1; j < len(value); j++ {
				if jsonEqual(value[i], value[j]) {
					return &SchemaError{Path: pathOrRoot(path), Message: "items must be unique"}
				}
			}
		}
	}
	if items, ok := schema["items"].(Schema); ok {
		for i, item := range value {
			if err := validateValue(items, item, fmt.Sprintf("%s[%d]", pathOrRoot(path), i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateString(schema Schema, value string, path string) error {
	length := len([]rune(value))
	if minLength, ok := schema["minLength"].(int); ok && length < minLength {
		return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must be at least %d characters", minLength)}
	}
	if maxLength, ok := schema["maxLength"].(int); ok && length > maxLength {
		return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must be at most %d characters", maxLength)}
	}
	if pattern, ok := schema["pattern"].(string); ok {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return &SchemaError{Path: pathOrRoot(path), Message: "schema pattern is invalid"}
		}
		if !re.MatchString(value) {
			return &SchemaError{Path: pathOrRoot(path), Message: "must match pattern " + pattern}
		}
	}
	return nil
}

func validateNumber(schema Schema, value json.Number, path string) error {
	if minimum, ok := schema["minimum"].(int); ok {
		parsed, ok := new(big.Rat).SetString(value.String())
		if !ok || parsed.Cmp(big.NewRat(int64(minimum), 1)) < 0 {
			return &SchemaError{Path: pathOrRoot(path), Message: fmt.Sprintf("must be >= %d", minimum)}
		}
	}
	return nil
}

func schemaTypes(raw any) []string {
	switch typed := raw.(type) {
	case string:
		return []string{typed}
	case []string:
		return typed
	default:
		return nil
	}
}

func matchesType(typ string, value any) bool {
	switch typ {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := number.Int64()
		return err == nil
	default:
		return false
	}
}

func jsonEqual(a, b any) bool {
	left, errA := json.Marshal(normalizeForCompare(a))
	right, errB := json.Marshal(normalizeForCompare(b))
	return errA == nil && errB == nil && bytes.Equal(left, right)
}

func normalizeForCompare(value any) any {
	if number, ok := value.(json.Number); ok {
		if parsed, ok := new(big.Rat).SetString(number.String()); ok {
			return parsed.RatString()
		}
	}
	switch typed := value.(type) {
	case int:
		return big.NewRat(int64(typed), 1).RatString()
	case int64:
		return big.NewRat(typed, 1).RatString()
	}
	return value
}

func joinEnum(values []any) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprint(value))
	}
	return strings.Join(parts, "|")
}

func joinPath(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

func pathOrRoot(path string) string {
	if path == "" {
		return "arguments"
	}
	return path
}

// Schema builders keep tool definitions short and uniform.

func objectSchema(properties map[string]Schema, required ...string) Schema {
	if properties == nil {
		properties = map[string]Schema{}
	}
	schema := Schema{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		sorted := append([]string(nil), required...)
		sort.Strings(sorted)
		schema["required"] = sorted
	}
	return schema
}

func stringSchema(description string) Schema {
	return Schema{"type": "string", "description": description}
}

func nonEmptyStringSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "description": description}
}

func enumSchema(description string, values ...string) Schema {
	enum := make([]any, 0, len(values))
	for _, value := range values {
		enum = append(enum, value)
	}
	return Schema{"type": "string", "enum": enum, "description": description}
}

func idSchema(description string) Schema {
	return Schema{"type": "integer", "minimum": 1, "description": description}
}

func nullableIDSchema(description string) Schema {
	return Schema{"type": []string{"integer", "null"}, "minimum": 1, "description": description}
}

func idListSchema(description string) Schema {
	return Schema{
		"type":        "array",
		"items":       Schema{"type": "integer", "minimum": 1},
		"uniqueItems": true,
		"description": description,
	}
}

func booleanSchema(description string) Schema {
	return Schema{"type": "boolean", "description": description}
}

const (
	amountPattern   = `^[0-9]+(\.[0-9]+)?$`
	currencyPattern = `^[A-Za-z]{3}$`
	monthPattern    = `^[0-9]{4}-[0-9]{2}$`
)

func amountSchema(description string) Schema {
	return Schema{"type": "string", "pattern": amountPattern, "description": description}
}

func currencySchema(description string) Schema {
	return Schema{"type": "string", "pattern": currencyPattern, "description": description}
}

func dateSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "description": description + " (RFC3339 or YYYY-MM-DD)"}
}

func monthSchema(description string) Schema {
	return Schema{"type": "string", "pattern": monthPattern, "description": description + " (YYYY-MM)"}
}

// Free-text limits: notes are capped at noteMaxLength; names follow the
// domain name limits (domain.CategoryNameMaxLength).
const (
	noteMaxLength = 4096
	nameMaxLength = domain.CategoryNameMaxLength
)

func noteSchema(description string) Schema {
	return Schema{"type": "string", "maxLength": noteMaxLength, "description": description}
}

func nullableNoteSchema(description string) Schema {
	return Schema{"type": []string{"string", "null"}, "maxLength": noteMaxLength, "description": description}
}

func nameSchema(description string) Schema {
	return Schema{"type": "string", "minLength": 1, "maxLength": nameMaxLength, "description": description}
}
