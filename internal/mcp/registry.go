package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"

	"boring-budget/internal/cli/output"
)

var toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Annotations are MCP tool behaviour hints. Pointers keep explicit false values
// in the wire format (MCP defaults destructiveHint to true when omitted).
type Annotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// Result is what a tool handler returns on success. Data becomes the
// envelope's data field; Warnings use the stable warning catalog.
type Result struct {
	Data     any
	Warnings []output.WarningPayload
}

// Handler executes a tool. args has already passed the tool's input schema.
type Handler func(ctx context.Context, env *Env, args json.RawMessage) (Result, error)

// Tool is one registered MCP tool.
type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema Schema
	Annotations Annotations
	Handler     Handler
}

// Descriptor is the tools/list wire representation of a tool.
type Descriptor struct {
	Name        string      `json:"name"`
	Title       string      `json:"title,omitempty"`
	Description string      `json:"description"`
	InputSchema Schema      `json:"inputSchema"`
	Annotations Annotations `json:"annotations"`
}

// Registry holds the tool set exposed by a server.
type Registry struct {
	tools map[string]Tool
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

// Register adds a tool. It returns an error for invalid or duplicate tools so
// misconfigured tool sets fail fast at startup and in tests.
func (r *Registry) Register(tool Tool) error {
	if !toolNamePattern.MatchString(tool.Name) {
		return fmt.Errorf("mcp registry: invalid tool name %q", tool.Name)
	}
	if _, exists := r.tools[tool.Name]; exists {
		return fmt.Errorf("mcp registry: duplicate tool %q", tool.Name)
	}
	if tool.Handler == nil {
		return fmt.Errorf("mcp registry: tool %q has no handler", tool.Name)
	}
	if tool.Description == "" {
		return fmt.Errorf("mcp registry: tool %q has no description", tool.Name)
	}
	if tool.InputSchema["type"] != "object" || tool.InputSchema["additionalProperties"] != false {
		return fmt.Errorf("mcp registry: tool %q input schema must be a closed object", tool.Name)
	}
	if tool.Annotations.ReadOnlyHint == nil || tool.Annotations.DestructiveHint == nil {
		return fmt.Errorf("mcp registry: tool %q must set readOnlyHint and destructiveHint", tool.Name)
	}
	if tool.Annotations.Title == "" {
		tool.Annotations.Title = tool.Title
	}
	r.tools[tool.Name] = tool
	return nil
}

// MustRegister is Register that panics; use it for built-in tool sets.
func (r *Registry) MustRegister(tools ...Tool) {
	for _, tool := range tools {
		if err := r.Register(tool); err != nil {
			panic(err)
		}
	}
}

// Lookup returns a tool by name.
func (r *Registry) Lookup(name string) (Tool, bool) {
	tool, ok := r.tools[name]
	return tool, ok
}

// Descriptors returns all tools sorted by name for deterministic listing.
func (r *Registry) Descriptors() []Descriptor {
	out := make([]Descriptor, 0, len(r.tools))
	for _, tool := range r.tools {
		out = append(out, Descriptor{
			Name:        tool.Name,
			Title:       tool.Title,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
			Annotations: tool.Annotations,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// callToolResult is the MCP CallToolResult wire shape.
type callToolResult struct {
	Content           []contentBlock  `json:"content"`
	StructuredContent output.Envelope `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// callTool validates arguments, runs the handler and wraps the outcome in the
// CLI JSON envelope. Validation and execution failures are tool errors
// (isError=true) so the calling model can see and correct them.
func callTool(ctx context.Context, env *Env, tool Tool, rawArgs json.RawMessage) callToolResult {
	args := bytes.TrimSpace(rawArgs)
	if len(args) == 0 || bytes.Equal(args, []byte("null")) {
		args = []byte("{}")
	}

	var envelope output.Envelope
	if err := tool.InputSchema.Validate(args); err != nil {
		envelope = errorEnvelope(err)
	} else if result, err := runHandler(ctx, env, tool, args); err != nil {
		envelope = errorEnvelope(err)
	} else {
		envelope = output.NewSuccessEnvelope(result.Data, result.Warnings)
	}

	text, err := json.Marshal(envelope)
	if err != nil {
		envelope = output.NewErrorEnvelope("INTERNAL_ERROR", "unexpected internal failure", map[string]any{}, nil)
		text, _ = json.Marshal(envelope)
	}

	return callToolResult{
		Content:           []contentBlock{{Type: "text", Text: string(text)}},
		StructuredContent: envelope,
		IsError:           !envelope.Ok,
	}
}

func runHandler(ctx context.Context, env *Env, tool Tool, args json.RawMessage) (result Result, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = &ToolError{Code: "INTERNAL_ERROR", Message: "unexpected internal failure", Details: map[string]any{}}
		}
	}()
	return tool.Handler(ctx, env, args)
}

func boolPtr(value bool) *bool { return &value }

// readOnly returns annotations for a tool that never modifies data.
func readOnly(openWorld bool) Annotations {
	return Annotations{
		ReadOnlyHint:    boolPtr(true),
		DestructiveHint: boolPtr(false),
		IdempotentHint:  boolPtr(true),
		OpenWorldHint:   boolPtr(openWorld),
	}
}

// additiveWrite returns annotations for a tool that only creates or updates
// records without removing data.
func additiveWrite(idempotent bool) Annotations {
	return Annotations{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(false),
		IdempotentHint:  boolPtr(idempotent),
		OpenWorldHint:   boolPtr(false),
	}
}

// destructiveWrite returns annotations for a tool that removes data. Such
// tools must also require a confirm: true argument.
func destructiveWrite() Annotations {
	return Annotations{
		ReadOnlyHint:    boolPtr(false),
		DestructiveHint: boolPtr(true),
		IdempotentHint:  boolPtr(true),
		OpenWorldHint:   boolPtr(false),
	}
}
