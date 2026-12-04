---
summary: Command catalog for boring-budget CLI (all top-level groups and key subcommands).
read_when:
  - Looking up exact command names/areas quickly.
  - Keeping README value-first while preserving a command map.
---

# Command Catalog

Use runtime help for exact flags:

```bash
boring-budget --help
boring-budget <command> --help
```

## Global flags

```bash
--output human|json
--timezone <IANA TZ>
--db-path <sqlite file>
--migrations-dir <path>
```

`--db-path` falls back to the `BORING_BUDGET_DB_PATH` environment variable, then to `$HOME/.boring-budget/boring-budget.db`.

## Command groups

```bash
boring-budget setup init|show
boring-budget category add|list|rename|delete
boring-budget label add|list|rename|delete
boring-budget bank-account add|list|update|delete
boring-budget bank-account link set|clear|list
boring-budget bank-account balance show
boring-budget card add|list|update|delete
boring-budget card due show|list
boring-budget card debt show
boring-budget card payment add
boring-budget entry add|update|list|delete
boring-budget entry savings-funding set|clear
boring-budget savings transfer add
boring-budget savings entry add
boring-budget savings show
boring-budget savings account add|list|rename|update|archive
boring-budget savings movement add|list|update|delete
boring-budget schedule add|list|run|delete
boring-budget cap set|show|history
boring-budget report range|monthly|bimonthly|quarterly
boring-budget balance show
boring-budget data export|import|backup|restore
boring-budget mcp
boring-budget tax-reserve config set|show
boring-budget tax-reserve payment add|list|delete
boring-budget tax-reserve show
boring-budget budget config set|show
boring-budget budget report
```

`boring-budget mcp` runs an MCP server over stdio. See `docs/MCP.md`.

## Budget model examples

Synthetic values; see `docs/SPEC.md` sections 4.11-4.13 and 5.3.

```bash
# savings accounts and movements
boring-budget savings account add --name "Savings A" --currency EUR --opening-balance 2500.00 --opening-date 2026-02-28
boring-budget savings movement add --account "Savings A" --type withdrawal --amount 800.00 --date 2026-03-04 --source-ref bank:w1
boring-budget savings movement add --account "Broker B" --type valuation --amount 360.00 --date 2026-03-31
boring-budget savings movement update --id 3 --account "Savings A"
boring-budget savings account list --as-of 2026-03-31

# expense paid from savings (does not change the account balance; the withdrawal does)
boring-budget entry savings-funding set --entry-id 12 --account "Savings A" --amount 800.00

# tax reserve
boring-budget tax-reserve config set --currency EUR --monthly-set-aside 500.00 --start-month 2026-01 \
  --opening-balance 900.00 --opening-date 2026-02-28 --category-id 4 --due-dates 01-20,04-20,07-20,10-20
# extra payment category 9: its entries count as reserve payments from 2026-04 on (repeatable; replaces the list)
boring-budget tax-reserve config set --extra-payment-category 9@2026-04
boring-budget tax-reserve config set --clear-extra-payment-categories
boring-budget tax-reserve payment add --amount 20.00 --refund --date 2026-03-28 --note "year-end correction"
boring-budget tax-reserve show --as-of 2026-03-31

# monthly budget
boring-budget budget config set --own-transfer-label-id 3
boring-budget budget report --month 2026-03 --output json
```

