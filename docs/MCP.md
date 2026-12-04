---
summary: MCP server guide - running `boring-budget mcp`, tool catalog, result/error contract, safety model, and how to add tools.
read_when:
  - Connecting boring-budget to an MCP host (agent runtime, IDE, desktop app).
  - Adding or changing MCP tools in internal/mcp.
---

# MCP server

`boring-budget mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server over
stdio. It exposes the same service layer as the CLI as typed MCP tools, so an MCP host can read and
write the ledger without shelling out to CLI commands.

Behavioral rules live in `docs/SPEC.md` (section 9.2). This page is the operating guide.

## Running it

```bash
boring-budget mcp                                # default DB path
boring-budget --db-path /path/to/budget.db mcp   # explicit DB
BORING_BUDGET_DB_PATH=/path/to/budget.db boring-budget mcp
```

- Transport: stdio, JSON-RPC 2.0, one JSON message per line. Stdout carries only protocol messages;
  diagnostics go to stderr.
- DB selection: `--db-path` flag, then `BORING_BUDGET_DB_PATH`, then the default
  `$HOME/.boring-budget/boring-budget.db`, same as every other command. Migrations run at startup.
- Lifetime: one session per process. The server exits when stdin closes. No daemon, no network
  listener.
- Methods: `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`.
  Other methods return JSON-RPC `-32601`. Batches are rejected (`-32600`).
- Message size: one line is capped at 8 MiB. Longer lines are discarded up to the next newline and
  answered with `-32600` (`id: null`); the session continues.
- Protocol version: the server speaks `2025-11-25` and also accepts `2025-06-18`, `2025-03-26`
  and `2024-11-05`. If the client requests one of these, the server answers with the same version;
  otherwise it answers with `2025-11-25` and the client decides whether to continue.

Example host config (generic `mcpServers` shape):

```json
{
  "mcpServers": {
    "boring-budget": {
      "command": "boring-budget",
      "args": ["mcp"],
      "env": { "BORING_BUDGET_DB_PATH": "/path/to/budget.db" }
    }
  }
}
```

## Safety model

- **No authentication.** Anyone who can start the process can read and write the configured
  database. That is by design for a local stdio tool. A host that exposes these tools to remote or
  multi-user agents must add its own authentication, authorization and guards (for example
  per-tool allowlists or a human approval step on writes).
- Writes are serialized: requests run one at a time.
- Every write returns the resulting record (`entry`, `event`, `category`, `label`, `deleted`,
  `account`, `movement`, `funding`, `payment`, `tax_reserve`, `budget_settings`, `backup_file`).
- Destructive tools (`destructiveHint: true`) require `"confirm": true`. This includes
  `savings_movement_update`: editing a recorded movement overwrites it (the audit trail keeps the
  old values). If it's missing or false,
  the call fails with `INVALID_ARGUMENT` (`details.field = "confirm"`) and nothing changes. Deletes
  stay soft deletes, as in the CLI.
- `data_backup` only creates new files (`CONFLICT` if the path exists), requires an absolute
  path, refuses symlinks (`INVALID_ARGUMENT`) and sets the backup file mode to `0600`.
- Free-text limits: notes (and `note_contains`) at most 4096 characters; names and card selectors
  at most 120 (the category name limit); `source_ref` at most 256. `data restore` and `data import` are intentionally **not** exposed; use the CLI.

## Tool catalog

The machine-readable contract is `docs/contracts/mcp-tools-list.json` (the exact `tools/list` result).

| tool | kind | mirrors |
| --- | --- | --- |
| `entry_list` | read | `entry list` |
| `entry_add` | write | `entry add` |
| `entry_update` | write | `entry update` |
| `entry_delete` | destructive, needs `confirm` | `entry delete` |
| `category_list` | read | `category list` |
| `category_add` | write | `category add` |
| `label_list` | read | `label list` |
| `label_add` | write | `label add` |
| `savings_transfer_add` | write | `savings transfer add` |
| `savings_entry_add` | write | `savings entry add` |
| `savings_show` | read | `savings show` |
| `report_range` | read, open world (FX) | `report range` |
| `report_monthly` | read, open world (FX) | `report monthly` |
| `report_bimonthly` | read, open world (FX) | `report bimonthly` |
| `report_quarterly` | read, open world (FX) | `report quarterly` |
| `balance_show` | read, open world (FX) | `balance show` |
| `data_backup` | write (new file only) | `data backup` |
| `savings_account_list` | read | `savings account list` |
| `savings_account_show` | read | account + balance + movements |
| `savings_account_add` | write | `savings account add` |
| `savings_account_update` | write | `savings account rename\|update` |
| `savings_account_archive` | destructive, needs `confirm` | `savings account archive` |
| `savings_movement_list` | read | `savings movement list` |
| `savings_movement_add` | write | `savings movement add` |
| `savings_movement_update` | destructive, needs `confirm` | `savings movement update` |
| `savings_movement_delete` | destructive, needs `confirm` | `savings movement delete` |
| `entry_savings_funding_set` | write | `entry savings-funding set` |
| `entry_savings_funding_clear` | destructive, needs `confirm` | `entry savings-funding clear` |
| `tax_reserve_show` | read | `tax-reserve show` |
| `tax_reserve_config_show` | read | `tax-reserve config show` |
| `tax_reserve_config_set` | write | `tax-reserve config set` |
| `tax_payment_add` | write | `tax-reserve payment add` |
| `tax_payment_list` | read | `tax-reserve payment list` |
| `tax_payment_delete` | destructive, needs `confirm` | `tax-reserve payment delete` |
| `budget_config_show` | read | `budget config show` |
| `budget_config_set` | write | `budget config set` |
| `report_budget` | read | `budget report` |

Input conventions:
- Argument names are the CLI flag names in snake_case (`category_id`, `label_ids`, `card_lookup`).
- Amounts are major-unit decimal strings (`"74.25"`) plus `currency`. Write tools require
  `currency`; unlike the CLI, there is no `USD` default.
- Dates are RFC3339 or `YYYY-MM-DD`; a bare `to` date covers the whole day.
- `entry_update`: an omitted field stays unchanged; `null` clears `category_id`, `bank_account_id`
  or `note`; `label_ids: []` clears labels.
- Savings `account` arguments take an account ID (digits) or an active account name, like the CLI
  `--account` flag. `savings_transfer_add` / `savings_entry_add` accept `savings_account` (CLI
  `--savings-account`) and otherwise pick the account exactly like the CLI.
- `entry_savings_funding_set` overwrites any existing funding on that entry (the previous one is
  soft-deleted and kept in the audit trail).
- `tax_reserve_config_set`: changing `currency` on an existing reserve requires restating
  `monthly_set_aside` and, when set, `opening_balance`/`opening_date` and `next_payment_estimate`
  (new values or `null`).
- Importers: look up `savings_movement_list` with `source_ref` and `include_deleted: true` before
  adding, so a movement the user deleted is not imported again.
- `tax_reserve_config_set`: `extra_payment_categories: [{category_id, from_month}]` replaces the extra
  payment categories (`from_month` YYYY-MM or null = every month; `[]` clears; omit to keep). Entries in an
  extra category count as reserve payments from `from_month` (UTC calendar month of the entry date), without the
  label filter. `tax_reserve_show` echoes the categories; `report_budget` does not.
- `savings_account_update`, `savings_movement_update` and `tax_reserve_config_set` follow the same
  omitted/`null` rule; `opening_balance` + `opening_date` both `null` clears an opening; `due_dates`
  is a list of `MM-DD` strings (`[]` clears).
- Results of the shared read tools (`report_monthly`, `balance_show`, `savings_show`, `entry_list`,
  `report_budget`, ...) are byte-for-byte the CLI `--output json` `data` and `warnings`; a parity
  test (`internal/cli/mcp_parity_test.go`) enforces it.
- Every schema is a closed object (`additionalProperties: false`), and unknown arguments are rejected.

## Results and errors

`tools/call` returns a `CallToolResult` whose `structuredContent` is the CLI JSON envelope
(`ok`, `data`, `warnings`, `error`, `meta`; see `docs/contracts/README.md`). `content[0].text`
holds the same envelope serialized as JSON. `data` has the same shape as the matching CLI command's
`--output json` data.

- Tool failures (bad arguments, domain errors, DB errors) come back as `isError: true` with
  `error.code` from `docs/contracts/errors.md` (`INVALID_ARGUMENT`, `NOT_FOUND`, `CONFLICT`,
  `INVALID_DATE_RANGE`, `FX_RATE_UNAVAILABLE`, `DB_ERROR`, ...), so the model can read and fix them.
- Schema violations use `INVALID_ARGUMENT` with `details.field` set to the offending argument path.
- Warnings (`CAP_EXCEEDED`, orphan thresholds, `FX_ESTIMATE_USED`) appear in `warnings[]` of a
  successful result.
- Protocol problems use JSON-RPC errors: unknown tool or malformed `tools/call` params `-32602`,
  unknown method `-32601`, invalid JSON `-32700`.

## Adding tools

Tools live in `internal/mcp`, one file per feature area (`tools_entry.go`, `tools_savings.go`, ...).
Handlers are thin: decode typed arguments, call `internal/service`, return the record. Business
rules stay in `internal/service` / `internal/domain`, never in the handler.

1. Create `internal/mcp/tools_<area>.go` with a `register<Area>Tools(r *Registry)` function that
   calls `r.MustRegister(Tool{...})` for each tool:
   - `Name`: snake_case `<noun>_<verb>`. Reads end in `_list`/`_show` or start with `report_`
     (the invariants test checks that names match `readOnlyHint`).
   - `InputSchema`: build it with the schema helpers (`objectSchema`, `idSchema`, `amountSchema`,
     `currencySchema`, `dateSchema`, `enumSchema`, ...). Use only validator-supported keywords.
   - `Annotations`: `readOnly(openWorld)`, `additiveWrite(idempotent)` or `destructiveWrite()`.
     Destructive tools must declare and require `confirm`, and the handler must refuse
     `confirm != true`.
   - `Handler`: `typed(func(ctx, env, args myArgs) (Result, error))`. Use `Optional[T]` for update
     fields that need "absent vs null".
2. Append `register<Area>Tools` to `builtinToolsets` in `internal/mcp/tools.go`. That is the
   only wiring point.
3. If the feature adds new domain errors, add them to `errorClasses` in `internal/mcp/errors.go`
   with the code from `docs/contracts/errors.md`.
4. Regenerate the contract: `go test ./internal/mcp -run TestToolsListContractGolden -update`, then
   review the diff of `internal/mcp/testdata/tools_list.golden.json` and
   `docs/contracts/mcp-tools-list.json`.
5. Add session tests in `internal/mcp` (happy path plus error codes), update the catalog table above,
   and add a `CHANGELOG.md` entry.
