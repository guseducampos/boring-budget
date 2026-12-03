package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeRejectsOversizedLine(t *testing.T) {
	t.Parallel()
	server, err := NewServer(&Env{DB: newTestDB(t), Timezone: "UTC"}, DefaultRegistry())
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	huge := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("a", MaxMessageBytes) + `"}}`
	input := huge + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"
	out := &bytes.Buffer{}
	if err := server.Serve(context.Background(), strings.NewReader(input), out); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(lines))
	}
	var first, second map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &first)
	_ = json.Unmarshal([]byte(lines[1]), &second)
	if code := mustObject(t, first["error"])["code"]; code != float64(rpcInvalidRequest) || first["id"] != nil {
		t.Fatalf("oversized line should get -32600 with null id: %v", first)
	}
	if second["id"] != float64(2) || second["error"] != nil {
		t.Fatalf("server should keep serving after an oversized line: %v", second)
	}
}

func TestDataBackupRefusesSymlinkAndRestrictsPermissions(t *testing.T) {
	t.Parallel()
	s := newTestSession(t)
	s.initialize(LatestProtocolVersion)

	dir := t.TempDir()
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(filepath.Join(dir, "missing-target.db"), link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	s.mustFail("data_backup", map[string]any{"file": link}, "INVALID_ARGUMENT")
	if _, err := os.Stat(filepath.Join(dir, "missing-target.db")); err == nil {
		t.Fatalf("backup must not write through a dangling symlink")
	}

	target := filepath.Join(dir, "nested", "backup.db")
	s.mustCall("data_backup", map[string]any{"file": target})
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("backup permissions = %o, want 600", perm)
	}
	if info.Size() == 0 {
		t.Fatalf("backup file is empty")
	}
	dirInfo, err := os.Stat(filepath.Dir(target))
	if err != nil {
		t.Fatalf("stat backup dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("created backup dir permissions = %o, want 700", perm)
	}
	s.mustFail("data_backup", map[string]any{"file": target}, "CONFLICT")

	// A pre-existing empty file is still a CONFLICT (never overwritten).
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	s.mustFail("data_backup", map[string]any{"file": empty}, "CONFLICT")
}
