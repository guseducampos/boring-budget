package cli

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/config"
	"boring-budget/internal/domain"
	sqlitestore "boring-budget/internal/store/sqlite"
	"github.com/spf13/cobra"
)

type RootOptions struct {
	Output        string
	Timezone      string
	DBPath        string
	MigrationsDir string

	db *sql.DB
}

func NewRootCmd() *cobra.Command {
	defaultDBPath, err := config.DefaultDBPath()
	if err != nil {
		defaultDBPath = config.DefaultDBFile
	}

	opts := &RootOptions{
		Output:        output.FormatHuman,
		Timezone:      "UTC",
		DBPath:        defaultDBPath,
		MigrationsDir: sqlitestore.DefaultMigrationsDir,
	}

	cmd := &cobra.Command{
		Use:           "boring-budget",
		Short:         "boring-budget is a local-first budgeting CLI",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if !output.IsValidFormat(opts.Output) {
				return fmt.Errorf("invalid --output value %q: supported values are %s|%s", opts.Output, output.FormatHuman, output.FormatJSON)
			}

			opts.Output = strings.ToLower(strings.TrimSpace(opts.Output))
			if dbPathFlag := cmd.Flags().Lookup("db-path"); dbPathFlag == nil || !dbPathFlag.Changed {
				if envPath := strings.TrimSpace(os.Getenv(config.EnvDBPath)); envPath != "" {
					opts.DBPath = envPath
				}
			}
			db, err := sqlitestore.OpenAndMigrate(cmd.Context(), opts.DBPath, opts.MigrationsDir)
			if err != nil {
				return fmt.Errorf("initialize sqlite: %w", err)
			}

			timezoneFlag := cmd.Flags().Lookup("timezone")
			timezoneProvided := timezoneFlag != nil && timezoneFlag.Changed
			if !timezoneProvided {
				settingsRepo := sqlitestore.NewSettingsRepo(db)
				settings, err := settingsRepo.Get(cmd.Context())
				if err == nil && strings.TrimSpace(settings.DisplayTimezone) != "" {
					opts.Timezone = settings.DisplayTimezone
				}
				if err != nil && !errors.Is(err, domain.ErrSettingsNotFound) {
					return fmt.Errorf("load settings timezone: %w", err)
				}
			}

			if _, err := time.LoadLocation(opts.Timezone); err != nil {
				return fmt.Errorf("invalid --timezone value %q: %w", opts.Timezone, err)
			}
			output.SetDisplayTimezone(opts.Timezone)

			opts.db = db
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			envelope := output.NewSuccessEnvelope(
				map[string]any{
					"command":        "root",
					"message":        "boring-budget CLI foundation ready",
					"timezone":       opts.Timezone,
					"db_path":        opts.DBPath,
					"migrations_dir": opts.MigrationsDir,
				},
				nil,
			)

			return output.Print(cmd.OutOrStdout(), opts.Output, envelope)
		},
		PersistentPostRunE: func(cmd *cobra.Command, args []string) error {
			if opts.db != nil {
				if err := opts.db.Close(); err != nil {
					return fmt.Errorf("close sqlite db: %w", err)
				}
			}
			return nil
		},
	}

	cmd.PersistentFlags().StringVar(&opts.Output, "output", output.FormatHuman, "Output format: human|json")
	cmd.PersistentFlags().StringVar(&opts.Timezone, "timezone", "UTC", "Display timezone (IANA, e.g. America/New_York)")
	cmd.PersistentFlags().StringVar(&opts.DBPath, "db-path", opts.DBPath, "SQLite database path (env "+config.EnvDBPath+" when unset)")
	cmd.PersistentFlags().StringVar(&opts.MigrationsDir, "migrations-dir", opts.MigrationsDir, "Migrations directory path")

	cmd.AddCommand(
		NewCategoryCmd(opts),
		NewLabelCmd(opts),
		NewCardCmd(opts),
		NewBankAccountCmd(opts),
		NewEntryCmd(opts),
		NewSavingsCmd(opts),
		NewScheduleCmd(opts),
		NewCapCmd(opts),
		NewReportCmd(opts),
		NewBalanceCmd(opts),
		NewSetupCmd(opts),
		NewDataCmd(opts),
		NewMCPCmd(opts),
		NewTaxReserveCmd(opts),
		NewBudgetCmd(opts),
	)

	return cmd
}
