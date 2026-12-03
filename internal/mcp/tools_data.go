package mcp

import (
	"context"
	"errors"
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
	if _, err := os.Stat(file); err == nil {
		return Result{}, &ToolError{
			Code:    "CONFLICT",
			Message: "backup file already exists",
			Details: map[string]any{"field": "file", "value": file},
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, &ToolError{Code: "INVALID_ARGUMENT", Message: "backup file path is not accessible", Details: map[string]any{"field": "file", "reason": err.Error()}}
	}

	entrySvc, err := newEntryService(env)
	if err != nil {
		return Result{}, err
	}
	svc, err := service.NewPortabilityService(entrySvc, env.DB)
	if err != nil {
		return Result{}, err
	}
	if err := svc.Backup(ctx, file); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"backup_file": file}}, nil
}
