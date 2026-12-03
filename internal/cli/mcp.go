package cli

import (
	"boring-budget/internal/mcp"
	"github.com/spf13/cobra"
)

// NewMCPCmd runs the MCP stdio server. It only wires dependencies; protocol
// handling and tool behavior live in internal/mcp and internal/service.
func NewMCPCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Run a Model Context Protocol server over stdio",
		Long: "Run a Model Context Protocol (MCP) server over stdin/stdout (JSON-RPC 2.0, newline-delimited).\n" +
			"The server has no authentication: it is meant to be launched by a local MCP host, which must add\n" +
			"its own auth and guards before exposing it further. The database comes from --db-path,\n" +
			"BORING_BUDGET_DB_PATH, or the default path, like every other command.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := mcp.NewServer(&mcp.Env{DB: opts.db, Timezone: opts.Timezone}, mcp.DefaultRegistry())
			if err != nil {
				return err
			}
			return server.Serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}
