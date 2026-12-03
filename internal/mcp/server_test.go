package mcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlitestore "boring-budget/internal/store/sqlite"
)

// testSession drives an in-process server over io.Pipe, exactly like a host
// talking to `boring-budget mcp` over stdio.
type testSession struct {
	t      *testing.T
	in     *io.PipeWriter
	out    *bufio.Reader
	done   chan error
	nextID int
}

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlitestore.OpenAndMigrate(context.Background(), filepath.Join(t.TempDir(), "mcp-test.db"), sqlitestore.DefaultMigrationsDir)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newTestSession(t *testing.T) *testSession {
	t.Helper()
	server, err := NewServer(&Env{DB: newTestDB(t), Timezone: "UTC"}, DefaultRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}

	clientToServerR, clientToServerW := io.Pipe()
	serverToClientR, serverToClientW := io.Pipe()
	session := &testSession{
		t:    t,
		in:   clientToServerW,
		out:  bufio.NewReader(serverToClientR),
		done: make(chan error, 1),
	}
	go func() {
		err := server.Serve(context.Background(), clientToServerR, serverToClientW)
		_ = serverToClientW.Close()
		session.done <- err
	}()
	t.Cleanup(session.close)
	return session
}

func (s *testSession) close() {
	_ = s.in.Close()
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Errorf("serve returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		s.t.Errorf("server did not stop after stdin closed")
	}
}

func (s *testSession) send(line string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, line+"\n"); err != nil {
		s.t.Fatalf("write request: %v", err)
	}
}

func (s *testSession) readResponse() map[string]any {
	s.t.Helper()
	line, err := s.out.ReadBytes('\n')
	if err != nil {
		s.t.Fatalf("read response: %v", err)
	}
	var resp map[string]any
	if err := json.Unmarshal(line, &resp); err != nil {
		s.t.Fatalf("decode response %q: %v", line, err)
	}
	return resp
}

func (s *testSession) request(method string, params any) map[string]any {
	s.t.Helper()
	s.nextID++
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": s.nextID, "method": method, "params": params})
	if err != nil {
		s.t.Fatalf("encode request: %v", err)
	}
	s.send(string(raw))
	resp := s.readResponse()
	if id, _ := resp["id"].(float64); int(id) != s.nextID {
		s.t.Fatalf("response id mismatch: want %d got %v", s.nextID, resp["id"])
	}
	return resp
}

func (s *testSession) initialize(version string) map[string]any {
	s.t.Helper()
	resp := s.request("initialize", map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "test-client", "version": "0.0.0"},
	})
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return mustObject(s.t, resp["result"])
}

// call invokes a tool and returns (isError, envelope).
func (s *testSession) call(name string, args any) (bool, map[string]any) {
	s.t.Helper()
	resp := s.request("tools/call", map[string]any{"name": name, "arguments": args})
	if resp["error"] != nil {
		s.t.Fatalf("tools/call %s returned protocol error: %v", name, resp["error"])
	}
	result := mustObject(s.t, resp["result"])
	isError, _ := result["isError"].(bool)
	envelope := mustObject(s.t, result["structuredContent"])

	content, _ := result["content"].([]any)
	if len(content) != 1 {
		s.t.Fatalf("expected one content block, got %v", result["content"])
	}
	block := mustObject(s.t, content[0])
	var fromText map[string]any
	if err := json.Unmarshal([]byte(block["text"].(string)), &fromText); err != nil {
		s.t.Fatalf("content text is not the JSON envelope: %v", err)
	}
	if fromText["ok"] != envelope["ok"] {
		s.t.Fatalf("text and structured content disagree")
	}
	if isError == envelope["ok"].(bool) {
		s.t.Fatalf("isError=%v but ok=%v", isError, envelope["ok"])
	}
	return isError, envelope
}

func (s *testSession) mustCall(name string, args any) map[string]any {
	s.t.Helper()
	isError, envelope := s.call(name, args)
	if isError {
		s.t.Fatalf("%s failed: %v", name, envelope["error"])
	}
	return mustObject(s.t, envelope["data"])
}

func (s *testSession) mustFail(name string, args any, code string) map[string]any {
	s.t.Helper()
	isError, envelope := s.call(name, args)
	if !isError {
		s.t.Fatalf("%s expected %s, got success: %v", name, code, envelope["data"])
	}
	errObj := mustObject(s.t, envelope["error"])
	if errObj["code"] != code {
		s.t.Fatalf("%s expected code %s, got %v (%v)", name, code, errObj["code"], errObj["message"])
	}
	return errObj
}

func mustObject(t *testing.T, value any) map[string]any {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("expected object, got %T (%v)", value, value)
	}
	return object
}

func TestStdioSessionInitializeListCall(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)

	init := s.initialize(LatestProtocolVersion)
	if init["protocolVersion"] != LatestProtocolVersion {
		t.Fatalf("protocolVersion = %v", init["protocolVersion"])
	}
	capabilities := mustObject(t, init["capabilities"])
	if _, ok := capabilities["tools"]; !ok {
		t.Fatalf("tools capability missing: %v", capabilities)
	}
	if mustObject(t, init["serverInfo"])["name"] != ServerName {
		t.Fatalf("unexpected serverInfo: %v", init["serverInfo"])
	}

	if resp := s.request("ping", map[string]any{}); resp["error"] != nil {
		t.Fatalf("ping failed: %v", resp["error"])
	}

	list := mustObject(t, s.request("tools/list", map[string]any{})["result"])
	tools, _ := list["tools"].([]any)
	if len(tools) != len(DefaultRegistry().Descriptors()) || len(tools) == 0 {
		t.Fatalf("tools/list returned %d tools", len(tools))
	}

	category := mustObject(t, s.mustCall("category_add", map[string]any{"name": "Groceries"})["category"])
	categoryID := category["id"].(float64)
	label := mustObject(t, s.mustCall("label_add", map[string]any{"name": "weekly"})["label"])
	labelID := label["id"].(float64)

	if got := s.mustCall("category_list", map[string]any{})["count"]; got != float64(1) {
		t.Fatalf("category count = %v", got)
	}
	if got := s.mustCall("label_list", nil)["count"]; got != float64(1) {
		t.Fatalf("label count = %v", got)
	}

	s.mustCall("entry_add", map[string]any{"type": "income", "amount": "1000.00", "currency": "EUR", "date": "2026-01-01"})
	entry := mustObject(t, s.mustCall("entry_add", map[string]any{
		"type": "expense", "amount": "74.25", "currency": "EUR", "date": "2026-01-15",
		"category_id": categoryID, "label_ids": []any{labelID}, "note": "sample",
	})["entry"])
	if entry["amount_minor"] != float64(7425) || entry["payment_method"] != "cash" {
		t.Fatalf("unexpected entry: %v", entry)
	}
	entryID := entry["id"].(float64)

	listed := s.mustCall("entry_list", map[string]any{"type": "expense", "from": "2026-01-01", "to": "2026-01-31"})
	if listed["count"] != float64(1) {
		t.Fatalf("entry_list count = %v", listed["count"])
	}

	updated := mustObject(t, s.mustCall("entry_update", map[string]any{
		"id": entryID, "amount": "80.00", "currency": "EUR", "category_id": nil, "label_ids": []any{}, "note": nil,
	})["entry"])
	if updated["amount_minor"] != float64(8000) {
		t.Fatalf("amount not updated: %v", updated)
	}
	if _, ok := updated["category_id"]; ok {
		t.Fatalf("category not cleared: %v", updated)
	}
	if _, ok := updated["note"]; ok {
		t.Fatalf("note not cleared: %v", updated)
	}

	event := mustObject(t, s.mustCall("savings_transfer_add", map[string]any{"amount": "100", "currency": "EUR", "date": "2026-01-20"})["event"])
	if event["event_type"] != "transfer_to_savings" || event["amount_minor"] != float64(10000) {
		t.Fatalf("unexpected savings event: %v", event)
	}
	s.mustCall("savings_entry_add", map[string]any{"amount": "5", "currency": "EUR", "date": "2026-01-21"})
	savings := s.mustCall("savings_show", map[string]any{"scope": "lifetime"})
	lifetime := mustObject(t, savings["lifetime"])
	rows := lifetime["by_currency"].([]any)
	row := mustObject(t, rows[0])
	if row["savings_balance_minor"] != float64(10500) || row["general_balance_minor"] != float64(82000) {
		t.Fatalf("unexpected savings row: %v", row)
	}

	report := s.mustCall("report_monthly", map[string]any{"month": "2026-01"})
	if _, ok := report["general_balance"]; !ok {
		t.Fatalf("report missing general_balance: %v", report)
	}
	reportJSON, _ := json.Marshal(report)
	if strings.Contains(string(reportJSON), "_minor") {
		t.Fatalf("report payload must not expose *_minor fields: %s", reportJSON)
	}
	s.mustCall("report_range", map[string]any{"from": "2026-01-01", "to": "2026-01-31", "group_by": "week"})
	s.mustCall("report_bimonthly", map[string]any{"month": "2026-01"})
	s.mustCall("report_quarterly", map[string]any{"month": "2026-01"})

	balance := s.mustCall("balance_show", map[string]any{"scope": "both", "from": "2026-01-01", "to": "2026-01-31"})
	net := mustObject(t, mustObject(t, balance["lifetime"])["by_currency"].([]any)[0])
	if net["net_minor"] != float64(92000) {
		t.Fatalf("unexpected balance: %v", balance)
	}

	deleted := mustObject(t, s.mustCall("entry_delete", map[string]any{"id": entryID, "confirm": true})["deleted"])
	if deleted["entry_id"] != entryID {
		t.Fatalf("unexpected delete result: %v", deleted)
	}
	if got := s.mustCall("entry_list", map[string]any{"type": "expense"})["count"]; got != float64(0) {
		t.Fatalf("expense still listed after delete: %v", got)
	}
}

func TestProtocolVersionNegotiation(t *testing.T) {
	t.Parallel()

	for _, version := range SupportedProtocolVersions {
		if got := NegotiateProtocolVersion(version); got != version {
			t.Fatalf("supported %s negotiated to %s", version, got)
		}
	}
	if got := NegotiateProtocolVersion("1999-01-01"); got != LatestProtocolVersion {
		t.Fatalf("unknown version negotiated to %s", got)
	}

	s := newTestSession(t)
	if got := s.initialize("2025-06-18")["protocolVersion"]; got != "2025-06-18" {
		t.Fatalf("older supported version not echoed: %v", got)
	}
	other := newTestSession(t)
	if got := other.initialize("2099-01-01")["protocolVersion"]; got != LatestProtocolVersion {
		t.Fatalf("unsupported version must fall back to latest, got %v", got)
	}
}

func TestDeleteRequiresConfirm(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	entry := mustObject(t, s.mustCall("entry_add", map[string]any{"type": "expense", "amount": "3.10", "currency": "USD", "date": "2026-02-02"})["entry"])
	id := entry["id"]

	missing := s.mustFail("entry_delete", map[string]any{"id": id}, "INVALID_ARGUMENT")
	if mustObject(t, missing["details"])["field"] != "confirm" {
		t.Fatalf("missing confirm should point at confirm: %v", missing)
	}
	refused := s.mustFail("entry_delete", map[string]any{"id": id, "confirm": false}, "INVALID_ARGUMENT")
	if mustObject(t, refused["details"])["field"] != "confirm" {
		t.Fatalf("confirm=false should point at confirm: %v", refused)
	}
	if got := s.mustCall("entry_list", map[string]any{})["count"]; got != float64(1) {
		t.Fatalf("entry must survive refused deletes, count=%v", got)
	}
}

func TestSchemaValidationRejectsBadArguments(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	cases := []struct {
		name  string
		tool  string
		args  any
		field string
	}{
		{"unknown property", "entry_list", map[string]any{"limit": 5}, "limit"},
		{"missing required", "entry_add", map[string]any{"type": "expense", "amount": "1", "currency": "EUR"}, "date"},
		{"wrong type", "entry_add", map[string]any{"type": "expense", "amount": 12.5, "currency": "EUR", "date": "2026-01-01"}, "amount"},
		{"bad enum", "entry_add", map[string]any{"type": "transfer", "amount": "1", "currency": "EUR", "date": "2026-01-01"}, "type"},
		{"bad amount pattern", "entry_add", map[string]any{"type": "expense", "amount": "-1", "currency": "EUR", "date": "2026-01-01"}, "amount"},
		{"bad currency pattern", "entry_add", map[string]any{"type": "expense", "amount": "1", "currency": "EURO", "date": "2026-01-01"}, "currency"},
		{"id below minimum", "entry_update", map[string]any{"id": 0, "note": "x"}, "id"},
		{"non-integer id", "entry_update", map[string]any{"id": 1.5, "note": "x"}, "id"},
		{"bad month", "report_monthly", map[string]any{"month": "2026-1"}, "month"},
		{"duplicate label ids", "entry_list", map[string]any{"label_ids": []any{1, 1}}, "label_ids"},
		{"arguments not object", "category_list", []any{}, "arguments"},
	}
	for _, tc := range cases {
		errObj := s.mustFail(tc.tool, tc.args, "INVALID_ARGUMENT")
		if got := mustObject(t, errObj["details"])["field"]; got != tc.field {
			t.Fatalf("%s: expected field %q, got %v (%v)", tc.name, tc.field, got, errObj["message"])
		}
	}
}

func TestToolErrorsUseContractCodes(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	s.mustFail("entry_update", map[string]any{"id": 999, "note": "x"}, "NOT_FOUND")
	s.mustFail("entry_delete", map[string]any{"id": 999, "confirm": true}, "NOT_FOUND")
	s.mustFail("entry_add", map[string]any{"type": "expense", "amount": "1", "currency": "EUR", "date": "2026-01-01", "category_id": 42}, "NOT_FOUND")
	s.mustFail("entry_add", map[string]any{"type": "expense", "amount": "1.234", "currency": "EUR", "date": "2026-01-01"}, "INVALID_ARGUMENT")
	s.mustFail("entry_add", map[string]any{"type": "expense", "amount": "1", "currency": "EUR", "date": "not-a-date"}, "INVALID_ARGUMENT")
	s.mustFail("entry_update", map[string]any{"id": 1}, "INVALID_ARGUMENT")
	s.mustFail("entry_update", map[string]any{"id": 1, "amount": "2"}, "INVALID_ARGUMENT")
	s.mustFail("report_range", map[string]any{"from": "2026-02-01", "to": "2026-01-01"}, "INVALID_DATE_RANGE")

	s.mustCall("category_add", map[string]any{"name": "Rent"})
	s.mustFail("category_add", map[string]any{"name": "rent"}, "CONFLICT")
	s.mustCall("label_add", map[string]any{"name": "fixed"})
	s.mustFail("label_add", map[string]any{"name": "Fixed"}, "CONFLICT")
}

func TestDataBackupCreatesNewFileOnly(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	target := filepath.Join(t.TempDir(), "snapshots", "backup.db")
	data := s.mustCall("data_backup", map[string]any{"file": target})
	if data["backup_file"] != target {
		t.Fatalf("unexpected backup result: %v", data)
	}
	s.mustFail("data_backup", map[string]any{"file": target}, "CONFLICT")
	s.mustFail("data_backup", map[string]any{"file": "relative.db"}, "INVALID_ARGUMENT")
}

func TestProtocolErrors(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	unknownTool := s.request("tools/call", map[string]any{"name": "does_not_exist", "arguments": map[string]any{}})
	if code := mustObject(t, unknownTool["error"])["code"]; code != float64(rpcInvalidParams) {
		t.Fatalf("unknown tool code = %v", code)
	}
	unknownMethod := s.request("resources/list", map[string]any{})
	if code := mustObject(t, unknownMethod["error"])["code"]; code != float64(rpcMethodNotFound) {
		t.Fatalf("unknown method code = %v", code)
	}

	// Notifications get no response; the next response must belong to the
	// following request.
	s.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`)

	s.send(`not json`)
	if code := mustObject(t, s.readResponse()["error"])["code"]; code != float64(rpcParseError) {
		t.Fatalf("parse error code = %v", code)
	}
	s.send(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	if code := mustObject(t, s.readResponse()["error"])["code"]; code != float64(rpcInvalidRequest) {
		t.Fatalf("batch code = %v", code)
	}
	s.send(`{"jsonrpc":"1.0","id":"x","method":"ping"}`)
	if code := mustObject(t, s.readResponse()["error"])["code"]; code != float64(rpcInvalidRequest) {
		t.Fatalf("bad version code = %v", code)
	}
	if resp := s.request("ping", nil); resp["error"] != nil {
		t.Fatalf("ping after errors failed: %v", resp)
	}
}
