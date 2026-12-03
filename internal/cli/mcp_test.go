package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"boring-budget/internal/config"
	"boring-budget/internal/mcp"
)

const mcpInitializeLine = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n"

func runMCPCommand(t *testing.T, args []string, stdin string) string {
	t.Helper()
	cmd := NewRootCmd()
	out := &bytes.Buffer{}
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute %v: %v", args, err)
	}
	return out.String()
}

func TestMCPCommandServesStdio(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv(config.EnvDBPath, "")
	dbPath := filepath.Join(t.TempDir(), "flag.db")

	stdin := mcpInitializeLine +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"category_add","arguments":{"name":"Utilities"}}}` + "\n"
	raw := runMCPCommand(t, []string{"--db-path", dbPath, "mcp"}, stdin)

	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 protocol responses on stdout, got %d: %q", len(lines), raw)
	}
	var init map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	result := init["result"].(map[string]any)
	if result["protocolVersion"] != mcp.LatestProtocolVersion {
		t.Fatalf("unexpected initialize result: %v", result)
	}
	if !strings.Contains(lines[1], `"isError":false`) {
		t.Fatalf("category_add failed: %s", lines[1])
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("--db-path database not used: %v", err)
	}
}

func TestDBPathEnvFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	envPath := filepath.Join(t.TempDir(), "env.db")
	t.Setenv(config.EnvDBPath, envPath)

	runMCPCommand(t, []string{"mcp"}, mcpInitializeLine)
	if _, err := os.Stat(envPath); err != nil {
		t.Fatalf("%s database not used: %v", config.EnvDBPath, err)
	}

	flagPath := filepath.Join(t.TempDir(), "flag.db")
	runMCPCommand(t, []string{"--db-path", flagPath, "mcp"}, mcpInitializeLine)
	if _, err := os.Stat(flagPath); err != nil {
		t.Fatalf("--db-path must win over %s: %v", config.EnvDBPath, err)
	}
}
