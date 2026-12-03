package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite MCP golden files and docs contract")

const (
	toolsListGolden   = "testdata/tools_list.golden.json"
	toolsListContract = "../../docs/contracts/mcp-tools-list.json"
)

func toolsListJSON(t *testing.T) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(map[string]any{"tools": DefaultRegistry().Descriptors()}, "", "  ")
	if err != nil {
		t.Fatalf("marshal tools list: %v", err)
	}
	return append(raw, '\n')
}

// TestToolsListContractGolden pins the tools/list contract. Run
// `go test ./internal/mcp -run TestToolsListContractGolden -update` after an
// intentional change, then review the diff.
func TestToolsListContractGolden(t *testing.T) {
	got := toolsListJSON(t)

	if *updateGolden {
		for _, path := range []string{toolsListGolden, toolsListContract} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	for _, path := range []string{toolsListGolden, toolsListContract} {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v (run with -update)", path, err)
		}
		if !bytes.Equal(want, got) {
			t.Fatalf("tools/list contract drift in %s; run with -update and review.\ngot:\n%s", path, got)
		}
	}
}

func TestRegistryInvariants(t *testing.T) {
	t.Parallel()

	descriptors := DefaultRegistry().Descriptors()
	for _, tool := range descriptors {
		annotations := tool.Annotations
		if annotations.ReadOnlyHint == nil || annotations.DestructiveHint == nil || annotations.IdempotentHint == nil || annotations.OpenWorldHint == nil {
			t.Fatalf("%s: all annotation hints must be explicit", tool.Name)
		}
		readOnly := *annotations.ReadOnlyHint
		destructive := *annotations.DestructiveHint
		if readOnly && destructive {
			t.Fatalf("%s: read-only tool cannot be destructive", tool.Name)
		}

		isReadName := strings.HasSuffix(tool.Name, "_list") || strings.HasSuffix(tool.Name, "_show") || strings.HasPrefix(tool.Name, "report_")
		if isReadName != readOnly {
			t.Fatalf("%s: readOnlyHint=%v does not match tool naming", tool.Name, readOnly)
		}

		properties, _ := tool.InputSchema["properties"].(map[string]Schema)
		required, _ := tool.InputSchema["required"].([]string)
		if destructive {
			if _, ok := properties["confirm"]; !ok || !containsString(required, "confirm") {
				t.Fatalf("%s: destructive tools must require confirm", tool.Name)
			}
		}
		for _, name := range required {
			if _, ok := properties[name]; !ok {
				t.Fatalf("%s: required %q is not a property", tool.Name, name)
			}
		}
		checkSchemaKeywords(t, tool.Name, tool.InputSchema)
	}
}

var allowedSchemaKeywords = map[string]bool{
	"type": true, "properties": true, "required": true, "additionalProperties": true,
	"enum": true, "const": true, "minimum": true, "minLength": true, "maxLength": true,
	"pattern": true, "items": true, "minItems": true, "maxItems": true, "uniqueItems": true,
	"description": true, "default": true,
}

// checkSchemaKeywords makes sure every schema only uses keywords the
// validator enforces, so the advertised schema and the enforced one match.
func checkSchemaKeywords(t *testing.T, tool string, schema Schema) {
	t.Helper()
	for keyword, value := range schema {
		if !allowedSchemaKeywords[keyword] {
			t.Fatalf("%s: unsupported schema keyword %q", tool, keyword)
		}
		switch keyword {
		case "properties":
			for _, child := range value.(map[string]Schema) {
				checkSchemaKeywords(t, tool, child)
			}
		case "items":
			checkSchemaKeywords(t, tool, value.(Schema))
		}
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestRegistryRejectsInvalidTools(t *testing.T) {
	t.Parallel()

	handler := func(context.Context, *Env, json.RawMessage) (Result, error) { return Result{}, nil }
	valid := Tool{Name: "sample_show", Description: "d", InputSchema: objectSchema(nil), Annotations: readOnly(false), Handler: handler}

	registry := NewRegistry()
	if err := registry.Register(valid); err != nil {
		t.Fatalf("valid tool rejected: %v", err)
	}
	if err := registry.Register(valid); err == nil {
		t.Fatalf("duplicate tool accepted")
	}

	bad := []Tool{
		{Name: "Bad-Name", Description: "d", InputSchema: objectSchema(nil), Annotations: readOnly(false), Handler: handler},
		{Name: "no_handler", Description: "d", InputSchema: objectSchema(nil), Annotations: readOnly(false)},
		{Name: "open_schema", Description: "d", InputSchema: Schema{"type": "object"}, Annotations: readOnly(false), Handler: handler},
		{Name: "no_hints", Description: "d", InputSchema: objectSchema(nil), Handler: handler},
		{Name: "no_description", InputSchema: objectSchema(nil), Annotations: readOnly(false), Handler: handler},
	}
	for _, tool := range bad {
		if err := NewRegistry().Register(tool); err == nil {
			t.Fatalf("invalid tool %q accepted", tool.Name)
		}
	}
}

func TestHandlerPanicBecomesInternalError(t *testing.T) {
	t.Parallel()

	tool := Tool{
		Name: "boom_show", Description: "d", InputSchema: objectSchema(nil), Annotations: readOnly(false),
		Handler: func(context.Context, *Env, json.RawMessage) (Result, error) { panic("boom") },
	}
	result := callTool(context.Background(), &Env{}, tool, json.RawMessage(`{}`))
	if !result.IsError || result.StructuredContent.Error == nil || result.StructuredContent.Error.Code != "INTERNAL_ERROR" {
		t.Fatalf("panic not mapped to INTERNAL_ERROR: %+v", result)
	}
}

func TestSchemaValidateUnit(t *testing.T) {
	t.Parallel()

	schema := objectSchema(map[string]Schema{
		"id":   idSchema("id"),
		"note": Schema{"type": []string{"string", "null"}},
		"ok":   Schema{"type": "boolean", "const": true},
	}, "id")

	valid := []string{`{"id":1}`, `{"id":2,"note":null}`, `{"id":3,"note":"x","ok":true}`}
	for _, raw := range valid {
		if err := schema.Validate([]byte(raw)); err != nil {
			t.Fatalf("%s rejected: %v", raw, err)
		}
	}
	invalid := []string{`{}`, `{"id":0}`, `{"id":"1"}`, `{"id":1,"note":3}`, `{"id":1,"ok":false}`, `{"id":1,"x":1}`, `{"id":1} {}`, `nope`}
	for _, raw := range invalid {
		if err := schema.Validate([]byte(raw)); err == nil {
			t.Fatalf("%s accepted", raw)
		}
	}
}
