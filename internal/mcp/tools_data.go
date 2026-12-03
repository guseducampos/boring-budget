package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"boring-budget/internal/service"
)

func registerDataTools(r *Registry) {
	r.MustRegister(
		Tool{
			Name:        "data_backup",
			Title:       "Back up database",
			Description: "Write a consistent SQLite snapshot of the database to a new file and return its path. Refuses to overwrite an existing file (CONFLICT). Mirrors `data backup`. Restore is intentionally not exposed over MCP; use the CLI.",
			InputSchema: objectSchema(map[string]Schema{
				"file": nonEmptyStringSchema("Absolute path of the backup file to create."),
			}, "file"),
			Annotations: additiveWrite(false),
			Handler:     typed(dataBackup),
		},
	)
}

type dataBackupArgs struct {
	File string `json:"file"`
}

func dataBackup(ctx context.Context, env *Env, args dataBackupArgs) (Result, error) {
	if !filepath.IsAbs(args.File) {
		return Result{}, invalidArgument("file", "file must be an absolute path")
	}
	file := filepath.Clean(args.File)
	if info, err := os.Lstat(file); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return Result{}, &ToolError{
				Code:    "INVALID_ARGUMENT",
				Message: "backup file must not be a symlink",
				Details: map[string]any{"field": "file", "value": file},
			}
		}
		return Result{}, &ToolError{
			Code:    "CONFLICT",
			Message: "backup file already exists",
			Details: map[string]any{"field": "file", "value": file},
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, &ToolError{Code: "INVALID_ARGUMENT", Message: "backup file path is not accessible", Details: map[string]any{"field": "file", "reason": err.Error()}}
	}

	// Reserve the path atomically: O_EXCL makes a concurrent create a CONFLICT
	// and O_NOFOLLOW refuses a symlink planted after the Lstat check. VACUUM
	// INTO accepts the existing empty file.
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return Result{}, &ToolError{Code: "INVALID_ARGUMENT", Message: "backup directory cannot be created", Details: map[string]any{"field": "file", "reason": err.Error()}}
	}
	reserved, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY|openNoFollow, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return Result{}, &ToolError{Code: "CONFLICT", Message: "backup file already exists", Details: map[string]any{"field": "file", "value": file}}
		}
		return Result{}, &ToolError{Code: "INVALID_ARGUMENT", Message: "backup file cannot be created", Details: map[string]any{"field": "file", "reason": err.Error()}}
	}
	if err := reserved.Close(); err != nil {
		_ = os.Remove(file)
		return Result{}, fmt.Errorf("reserve backup file: %w", err)
	}

	entrySvc, err := newEntryService(env)
	if err != nil {
		_ = os.Remove(file)
		return Result{}, err
	}
	svc, err := service.NewPortabilityService(entrySvc, env.DB)
	if err != nil {
		_ = os.Remove(file)
		return Result{}, err
	}
	if err := svc.Backup(ctx, file); err != nil {
		_ = os.Remove(file)
		return Result{}, err
	}
	// The snapshot holds the whole budget: keep it private to the owner.
	if err := os.Chmod(file, 0o600); err != nil {
		return Result{}, fmt.Errorf("restrict backup file permissions: %w", err)
	}
	return Result{Data: map[string]any{"backup_file": file}}, nil
}
