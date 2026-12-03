package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
)

// typed adapts a handler over a typed argument struct. Arguments are decoded
// strictly (unknown fields rejected) after schema validation.
func typed[T any](fn func(ctx context.Context, env *Env, args T) (Result, error)) Handler {
	return func(ctx context.Context, env *Env, raw json.RawMessage) (Result, error) {
		var args T
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&args); err != nil {
			return Result{}, &ToolError{
				Code:    "INVALID_ARGUMENT",
				Message: "arguments do not match the tool input schema",
				Details: map[string]any{"reason": err.Error()},
			}
		}
		return fn(ctx, env, args)
	}
}

// Optional tracks whether a JSON property was present and whether it was null,
// so update tools can tell "leave unchanged" (absent) from "clear" (null).
type Optional[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// UnmarshalJSON is only invoked when the property is present.
func (o *Optional[T]) UnmarshalJSON(raw []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		o.Null = true
		return nil
	}
	return json.Unmarshal(raw, &o.Value)
}

func normalizeDateBound(raw, field string, endOfDay bool) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	if t, err := time.Parse("2006-01-02", value); err == nil {
		if endOfDay {
			t = t.Add(24*time.Hour - time.Nanosecond)
		}
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	return "", &ToolError{
		Code:    "INVALID_ARGUMENT",
		Message: fmt.Sprintf("%s must be RFC3339 or YYYY-MM-DD", field),
		Details: map[string]any{"field": field, "value": raw},
	}
}

func normalizeIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	out := append([]int64(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func optionalID(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
}

func toWarnings(warnings []domain.Warning) []output.WarningPayload {
	out := make([]output.WarningPayload, 0, len(warnings))
	for _, warning := range warnings {
		out = append(out, output.WarningPayload{
			Code:    warning.Code,
			Message: warning.Message,
			Details: warning.Details,
		})
	}
	return out
}
