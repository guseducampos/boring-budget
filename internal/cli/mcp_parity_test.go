package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/mcp"
	"github.com/spf13/cobra"
)

// callMCPTool runs one tools/call through an in-process MCP server over the
// same database and returns the result envelope.
func callMCPTool(t *testing.T, db *sql.DB, name string, args map[string]any) map[string]any {
	t.Helper()
	server, err := mcp.NewServer(&mcp.Env{DB: db, Timezone: "UTC"}, mcp.DefaultRegistry())
	if err != nil {
		t.Fatalf("new mcp server: %v", err)
	}
	call, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		t.Fatalf("encode call: %v", err)
	}
	input := mcpInitializeLine + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + string(call) + "\n"
	out := &bytes.Buffer{}
	if err := server.Serve(context.Background(), strings.NewReader(input), out); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var resp map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &resp); err != nil {
		t.Fatalf("decode tools/call response: %v", err)
	}
	result := mustMap(t, resp["result"])
	return mustMap(t, result["structuredContent"])
}

func cliEnvelope(t *testing.T, db *sql.DB, newCmd func(*RootOptions) *cobra.Command, args ...string) map[string]any {
	t.Helper()
	raw := executeBudgetSurfaceRaw(t, db, newCmd, output.FormatJSON, args)
	envelope := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		t.Fatalf("decode cli %v: %v", args, err)
	}
	return envelope
}

func canonical(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

// TestMCPParityWithCLI runs the same fixture through the CLI (--output json)
// and through MCP tools and requires identical data and warnings.
func TestMCPParityWithCLI(t *testing.T) {
	t.Parallel()

	db := newCLITestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	seedBudgetScenario(t, db)
	mustOK(t, entryJSON(t, db, "add", "--type", "expense", "--amount", "12.00", "--currency", "USD", "--date", "2026-03-07", "--note", "other currency"))
	mustOK(t, savingsJSON(t, db, "transfer", "add", "--amount", "40.00", "--currency", "EUR", "--date", "2026-03-08", "--savings-account", "Broker B"))
	mustOK(t, savingsJSON(t, db, "entry", "add", "--amount", "2.50", "--currency", "EUR", "--date", "2026-03-09"))

	cases := []struct {
		name    string
		cli     func() map[string]any
		tool    string
		toolArg map[string]any
	}{
		{"report_monthly", func() map[string]any { return cliEnvelope(t, db, NewReportCmd, "monthly", "--month", "2026-03") }, "report_monthly", map[string]any{"month": "2026-03"}},
		{"balance_show", func() map[string]any {
			return cliEnvelope(t, db, NewBalanceCmd, "show", "--scope", "both", "--from", "2026-03-01", "--to", "2026-03-31")
		}, "balance_show", map[string]any{"scope": "both", "from": "2026-03-01", "to": "2026-03-31"}},
		{"savings_show", func() map[string]any {
			return cliEnvelope(t, db, NewSavingsCmd, "show", "--scope", "both", "--from", "2026-03-01", "--to", "2026-03-31")
		}, "savings_show", map[string]any{"scope": "both", "from": "2026-03-01", "to": "2026-03-31"}},
		{"entry_list", func() map[string]any { return cliEnvelope(t, db, NewEntryCmd, "list") }, "entry_list", map[string]any{}},
		{"report_budget", func() map[string]any { return cliEnvelope(t, db, NewBudgetCmd, "report", "--month", "2026-03") }, "report_budget", map[string]any{"month": "2026-03"}},
		{"savings_account_list", func() map[string]any {
			return cliEnvelope(t, db, NewSavingsCmd, "account", "list", "--as-of", "2026-03-31")
		}, "savings_account_list", map[string]any{"as_of": "2026-03-31"}},
		{"savings_movement_list", func() map[string]any { return cliEnvelope(t, db, NewSavingsCmd, "movement", "list") }, "savings_movement_list", map[string]any{}},
		{"tax_reserve_show", func() map[string]any { return cliEnvelope(t, db, NewTaxReserveCmd, "show", "--as-of", "2026-03-31") }, "tax_reserve_show", map[string]any{"as_of": "2026-03-31"}},
	}

	for _, tc := range cases {
		cliEnv := tc.cli()
		mcpEnv := callMCPTool(t, db, tc.tool, tc.toolArg)
		if ok, _ := cliEnv["ok"].(bool); !ok {
			t.Fatalf("%s: cli failed: %v", tc.name, cliEnv["error"])
		}
		if ok, _ := mcpEnv["ok"].(bool); !ok {
			t.Fatalf("%s: mcp failed: %v", tc.name, mcpEnv["error"])
		}
		for _, field := range []string{"data", "warnings"} {
			cliValue, mcpValue := canonical(t, cliEnv[field]), canonical(t, mcpEnv[field])
			if cliValue != mcpValue {
				t.Fatalf("%s: %s differs\ncli: %s\nmcp: %s", tc.name, field, cliValue, mcpValue)
			}
		}
		if tc.name == "entry_list" && !strings.Contains(canonical(t, mcpEnv["data"]), `"funded_by_savings"`) {
			t.Fatalf("entry_list should carry funded_by_savings: %s", canonical(t, mcpEnv["data"]))
		}
	}
}
