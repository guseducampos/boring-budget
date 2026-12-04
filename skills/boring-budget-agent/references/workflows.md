# Workflow Playbook

Use this reference when executing common `boring-budget` tasks repeatedly.

## 0) Preflight for binary-only agents

1. Check command availability:
   - `command -v boring-budget`
2. If missing, install:
   - `brew install guseducampos/tap/boring-budget`
3. Verify command surface:
   - `boring-budget --help`
4. Assume repo docs may be unavailable; rely on runtime JSON envelopes.

## 1) First-run bootstrap

1. Check setup:
   - `boring-budget setup show --output json`
2. If setup is missing, initialize:
   - `boring-budget setup init --default-currency USD --timezone America/New_York --output json`
3. Verify envelope:
   - `ok=true`
   - `error=null`

## 2) Add and review entries

1. Add supporting taxonomy:
   - `category add`, `label add`
2. Add entries with explicit required fields:
   - `--type`, `--currency`, `--date`
   - amount input: use `--amount`; CLI conversion/validation is deterministic
   - legacy minor-unit input flags are removed (`--amount-minor`, `--opening-balance-minor`, `--month-cap-minor`)
   - optional account attribution:
     - `entry add --bank-account-id <id>`
     - `entry update --bank-account-id <id>` or `--clear-bank-account`
     - if omitted and `general_balance` is linked, new entries default to that account
3. Query back with filters:
   - `entry list --from ... --to ... --label-mode any|all|none [--bank-account-id <id>] --output json`
4. Validate:
   - ledger entities keep amounts in minor units
   - report contracts expose monetary fields as `*_major` strings
   - timestamps are UTC values

## 3) Cap-safe expense writes

1. Set or update cap:
   - `cap set --month YYYY-MM --amount ... --currency ... --output json`
2. Add/update expense entry.
   - for `entry update --amount`, include `--currency` in the same command
3. If `warnings[]` contains `CAP_EXCEEDED`, treat as successful write plus warning.
4. Confirm cap history:
   - `cap history --month YYYY-MM --output json`

## 4) Reporting and balance flows

1. Report by period:
   - `report range|monthly|bimonthly|quarterly ... --output json`
   - balances in payload:
     - `period_balance` always
     - `general_balance` lifetime context
     - `monthly_balance` on monthly scope
2. Keep grouping explicit:
   - `--group-by day|week|month`
3. Keep filter semantics explicit:
   - dates, category, labels, `--label-mode`
4. Balance:
   - `balance show --scope lifetime|range|both ... --output json`

## 4.1) Card, payment-method, and debt flows

1. Card lifecycle:
   - `card add --nickname ... --last4 .... --brand ... --card-type credit|debit [--due-day N] --output json`
   - `card list --output json`
   - `card update <id> ... --output json`
   - `card delete <id> --output json`
2. Payment capture on expenses:
   - default is `cash` when `--payment-method` is omitted
   - for card expenses: `entry add ... --payment-method card --card-id <id> --output json`
3. Due-date queries:
   - `card due show --card-id <id> [--as-of YYYY-MM-DD] --output json`
   - `card due list [--as-of YYYY-MM-DD] --output json`
4. Debt and payments:
   - `card debt show --card-id <id> --output json`
   - `card payment add --card-id <id> --amount ... --currency ... [--note ...] --output json`
5. Payment-focused reports:
   - `report range --from ... --to ... --payment-method cash|card|credit|debit --output json`
   - optional selectors: `--card-id`, `--card-nickname`, `--card-lookup`

## 5) Data portability and recovery

1. Export:
   - `data export --resource entries|report --format json|csv --file ... --output json`
2. Import:
   - `data import --format json|csv --file ... [--idempotent] --output json`
3. Backup/restore:
   - `data backup --file ... --output json`
   - `data restore --file ... --output json`
4. After restore, verify with:
   - `report monthly --month YYYY-MM --output json`

## 5.1) Savings, bank-account links, and schedules

1. Savings ledger operations:
   - `savings transfer add --amount ... --currency ... --date ... [--source-account-id ...] [--destination-account-id ...] --output json`
   - `savings entry add --amount ... --currency ... --date ... [--account-id ...] --output json`
   - `savings show --scope lifetime|range|both ... --output json`
   - if account ids are omitted, transfer/entry defaults are derived from linked `general_balance` and `savings` targets when present
   - legacy transfer/entry adds become deposit movements on `--savings-account`, else the account linked to the destination bank account, else `Unassigned savings <CUR>`
2. Savings accounts and movements:
   - `savings account add --name ... --currency ... [--opening-balance ... --opening-date YYYY-MM-DD] [--bank-account-id ...] --output json`
   - `savings account list|rename|update|archive ... --output json` (`--account` takes an ID or an active name)
   - `savings movement add --account ... --type deposit|withdrawal|valuation --amount ... --date ... [--origin transfer|external] [--source-ref ...] --output json`
   - `savings movement list|update|delete ... --output json` (edits are audited; ask the user before editing or deleting when policy requires it)
   - `source_ref` is unique among active movements: reuse it to make imports idempotent (`CONFLICT` on duplicates); before importing, check `savings movement list --source-ref <ref> --include-deleted` so user-deleted movements are not re-imported
   - `entry savings-funding set --entry-id ... --account ... [--amount ...]` marks an expense as paid from savings; also record the matching withdrawal movement
3. Tax reserve and monthly budget:
   - `tax-reserve config set ...` (partial updates; first call needs `--monthly-set-aside` and `--start-month`;
     `--extra-payment-category ID[@YYYY-MM]` (repeatable, replaces the list) adds categories whose entries the reserve pays from that month)
   - `tax-reserve payment add --amount ... [--refund] --date ...`, `tax-reserve payment list|delete`
   - `tax-reserve show [--as-of ...]` -> `TAX_RESERVE_SHORTFALL` warning when the projected payment exceeds the balance
   - `budget config set --own-transfer-label-id ...`, `budget report --month YYYY-MM [--currency ...]`
4. Bank-account metadata and links:
   - `bank-account add --alias ... --last4 .... --output json`
   - `bank-account list --output json`
   - `bank-account link set --target general_balance|savings --account-id <id> --output json`
   - `bank-account link clear --target general_balance|savings --output json`
   - `bank-account balance show --scope lifetime|range|both ... --output json`
   - same bank account can be linked to both `general_balance` and `savings`
5. Scheduled fixed expenses:
   - `schedule add --name ... --amount ... --currency ... --day 1..28 --start-month YYYY-MM --output json`
   - `schedule add` auto-registers a managed user crontab entry on Linux/macOS
   - if cron registration fails, `schedule add` fails and no schedule row is created
   - schedules recur monthly; use matching `--start-month` and `--end-month` for a single-month schedule
   - `schedule list --output json`
   - `schedule run --through-date YYYY-MM-DD [--dry-run] --output json`
   - `schedule delete <id> --output json`

## 6) Error and exit handling

- Repository mode source of truth:
  - `docs/contracts/errors.md`
  - `docs/contracts/exit-codes.md`
- Binary-only fallback:
  - parse `error.code` from JSON envelope
  - use exit mapping `0..7` from skill summary
- Routing rules:
  - `INVALID_ARGUMENT`, `INVALID_DATE_RANGE`, `INVALID_CURRENCY_CODE` -> correct request payload
  - `NOT_FOUND` -> verify IDs/month keys and retry
  - `CONFLICT` -> refresh state then retry write
  - `DB_ERROR`, `INTERNAL_ERROR` -> stop and surface failure context
