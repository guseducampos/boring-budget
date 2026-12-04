---
summary: Canonical product and technical specification for boring-budget. This is the single source for behavior and engineering rules.
read_when:
  - Planning feature work or refactors.
  - Changing domain behavior, reporting logic, storage semantics, or CLI contracts.
---

# boring-budget Unified Specification (v2)

## 1) Goal

Build an agent-friendly Go CLI for personal budgeting with:
- SQLite local-first persistence
- deterministic JSON contracts
- multi-currency support
- strong auditability and non-destructive data behavior

## 2) Locked Decisions

- Stack: Go CLI + SQLite.
- Output modes: every command supports `human` and `json`.
- Transactions can be past, present, or future dated.
- Multi-currency is supported per transaction.
- Overspend behavior is allow + warn (never block by default).
- Caps apply to expenses only.
- Cap history appears in relevant reports.
- Bimonthly/quarterly are date-range presets (not separate storage models).
- Deletes are non-destructive for categories/labels/cards.
- Money is stored in minor units only (`amount_minor`) with `currency_code`.
- Reporting contracts expose monetary fields as major-unit strings (`*_major`), while storage remains minor-unit.
- Report command outputs and report export artifacts (JSON/CSV, including warning details) never expose `*_minor` fields; nullable amounts are emitted as `*_major: null`.
- Converted totals/net are optional and explicit.
- Future-dated expense entries are checked immediately for cap warnings.
- Time is stored in UTC; human rendering may use configured display timezone.
- Data lifecycle uses soft deletes + audit trail.
- SQLite WAL mode is enabled.
- Expense payment method tracking is required:
  - default to `cash` when not specified
  - optional card linkage for expense entries
- Credit card liability is tracked per card and currency.
- Credit card overpayment is allowed and tracked as balance in favor of user.
- Savings are tracked independently from general spending flow.
- Users can associate optional bank accounts to `general_balance` and `savings`.
- Scheduled monthly fixed expenses are first-class and executable deterministically.
- Savings are held in named savings accounts; balance = opening + deposits - withdrawals after the opening date; valuations are reported separately.
- A tax reserve (monthly set-aside, payments drawn, shortfall warning) and a monthly budget report (free money) are first-class.

## 3) Product Scope

### 3.1 Active scope

1. Transaction CRUD with type, amount, currency, and date.
2. Category CRUD.
3. Label CRUD and multi-label assignment.
4. Combined filters (labels + categories + dates).
5. Monthly expense caps with non-blocking overspend warnings.
6. Cap change history visible in reports.
7. Reports split into earnings and spending, with grouping.
8. Balance views for lifetime and date range.
9. Orphan support and orphan-overuse warnings.
10. Expense payment method tracking (`cash` or card).
11. Card registry and lifecycle management.
12. Credit liability tracking and payment events.
13. Card due-day storage and due-date queries.
14. Savings ledger (transfer-to-savings and independent savings adds).
15. Optional bank-account registry and balance linkage.
16. Scheduled monthly fixed-expense templates and cron-based scheduled execution.
17. Named savings accounts with deposit/withdrawal/valuation movements (section 4.11).
18. Expense entries funded (fully or partly) by a savings account (section 4.12).
19. Tax reserve with configurable set-aside, payments, refunds, due dates and shortfall warning (section 4.13).
20. Monthly budget report: income - expenses - tax set-aside - to savings = free (section 5.3).

### 3.2 Post-MVP candidates

- Payment due reminders/notifications.
- Converted multi-currency reporting enhancements for card liabilities.
- Forecasting and trend insights.
- Optional strict mode to reject over-cap entries.

## 4) Domain Rules and Invariants

### 4.1 Transactions

Required fields:
- `type` (`income` or `expense`)
- amount
- currency
- transaction date

Optional fields:
- category
- note
- labels (0..n)
- payment instrument details for expenses
- optional bank-account attribution (`bank_account_id`)

Rules:
- Missing category is treated as `Orphan`.
- A transaction can have multiple labels.
- Transaction updates and deletes are supported.
- Transaction bank-account attribution:
  - `bank_account_id` is optional for both income and expense entries.
  - if omitted and `general_balance` is linked, the linked account is applied at write time.
- Payment method rules:
  - `income`: payment method is not required and does not affect card debt.
  - `expense`: payment method is required logically; default is `cash` if omitted.
  - `expense` + card: card must exist and be active.

### 4.2 Categories and labels

- Categories are dynamic and user-defined.
- Deleting a category does not delete transactions; affected entries become orphaned.
- Labels support create/list/rename/delete.
- Label names are unique case-insensitively.
- Deleting a label does not delete transactions; only links are removed.

### 4.3 Caps and overspend

- Monthly caps are expense-only.
- On add/update of an expense, evaluate that month cap immediately.
- If over cap:
  - write succeeds
  - warning is returned
- Cap updates are allowed anytime and are appended to cap history.

### 4.4 Orphan warning policy

Orphan entries are always allowed.

Emit warning when either threshold is exceeded:
- orphan count > 5 in the period
- orphan spending > 5% of monthly cap or 5% of month spending-so-far

### 4.5 Cards and payment instruments

Card attributes:
- `id` (internal primary key)
- `nickname` (required, unique, case-insensitive)
- `description` (optional, free text)
- `last4` (required, 4 digits)
- `brand` (required, normalized string such as `VISA`, `MASTERCARD`, `DINERS`, `AMEX`, `ELO`, `DISCOVER`, `OTHER`)
- `card_type` (required: `credit` or `debit`)
- `due_day` (required for `credit`, nullable for `debit`)

Rules:
- Cards are soft-deletable; deleting a card does not delete transactions.
- Card updates are allowed for nickname/description/brand/last4/type/due_day, respecting invariants.
- If card type changes, invariant checks apply (for example, `credit` requires `due_day`).

### 4.6 Credit liability and card payments

- Liability is tracked per `(card_id, currency_code)`.
- On expense with `card_type=credit`, create a liability `charge` event for the expense amount.
- On expense with `card_type=debit` or `cash`, no liability event is created.
- Card payment is a dedicated liability event (`payment`), not an income/expense entry.
- Card payment effects:
  - decreases outstanding debt for the specified card+currency bucket
  - if it exceeds debt, resulting bucket balance becomes in favor of user
- Liability balance states:
  - `owes`: balance > 0
  - `settled`: balance = 0
  - `in_favor`: balance < 0
- Payments do not affect income/spending totals and do not affect cap calculations.

### 4.7 Due date rules

- `due_day` is stored as day-of-month (`1..28`) to avoid invalid month-end edge cases.
- Due-date query returns computed next due date based on:
  - card `due_day`
  - current date in display timezone
- Reminders are out of current scope.

### 4.8 Savings rules (legacy event surface)

- Since migration `0007`, savings data lives in savings accounts and movements (section 4.11). The legacy commands
  (`savings transfer add`, `savings entry add`, `savings show`) remain and operate on that model:
  - `transfer add` records a `deposit` with origin `transfer`; `entry add` records a `deposit` with origin `external`.
  - the target account is `--savings-account` when given, else the active account linked to the destination bank
    account (same currency), else the per-currency `Unassigned savings <CUR>` account (created on demand).
  - the general/savings replay treats a withdrawal as savings -> general and an account opening balance as a savings
    add on the opening date. Deposits and withdrawals dated on or before an account's opening date are skipped (the
    opening balance already contains them), so the replay agrees with the account balance (section 4.11).
    Valuations are ignored. Date windows compare parsed instants, not strings.
  - the `savings_events` table is frozen (no longer written). Rolling back `0007` (Down) writes the current active
    deposits back into it: migrated rows take their current values (deleted or no-longer-deposit movements are
    removed), deposits recorded after the upgrade are inserted (origin `transfer` -> `transfer_to_savings`, `external`
    -> `independent_add`, account bank account -> destination). Withdrawals, valuations, account names and openings,
    savings funding, tax reserve and budget settings have no legacy equivalent and are lost on rollback. Movement
    `source_ref` values are lost too, so after a rollback and re-upgrade importers can no longer recognize movements
    they already imported (re-imports must be reconciled by hand).
  - legacy event IDs returned by `transfer add` / `entry add` are now movement IDs (equal to the old event IDs only
    for migrated rows without gaps; do not rely on it).
- Original rules (still applied by the replay):
- Savings are tracked as explicit `savings_events`:
  - `transfer_to_savings` (move from general to savings)
  - `independent_add` (add directly to savings)
- Savings events support optional bank-account attribution:
  - `transfer_to_savings`: optional source and destination account IDs
  - `independent_add`: optional destination account ID
  - if omitted, account IDs default at write time from `general_balance`/`savings` links when available
- Expense consumption source is derived deterministically per currency:
  - use general balance first
  - then consume savings when general is insufficient
  - if both are insufficient, remaining deficit stays in general balance
- Savings reporting is provided via dedicated `savings` command surfaces.

### 4.9 Bank-account linkage rules

- Bank accounts are optional metadata entities with:
  - `alias` (required, unique case-insensitively among active records)
  - `last4` (required, exactly four digits)
- Two optional linkage targets exist:
  - `general_balance`
  - `savings`
- A single bank account may be linked to both targets.
- Linkage is mutable and non-destructive; clearing a link keeps the bank account record.

### 4.10 Scheduled payment rules

- Schedules represent monthly fixed expense templates (`day_of_month` in `1..28`).
- Schedule execution is deterministic and idempotent per `(schedule_id, month_key)`.
- Execution creates expense entries (cash default) and records generated occurrences.
- On Linux and macOS, creating a schedule must ensure a managed user-cron entry exists to run `schedule run` automatically.
- Schedule execution remains deterministic and idempotent, so repeated cron invocations are safe.

### 4.11 Savings accounts and movements

- A savings account has: `name` (required, unique case-insensitively among active accounts), `currency_code`
  (immutable), optional `bank_account_id`, optional opening `{opening_balance_minor >= 0, opening_date (YYYY-MM-DD)}`
  (both or neither), `kind` (`user` | `unassigned`), and soft archive (`archived_at_utc`).
- Account references accept a numeric ID (any account, archived included) or an active account name.
- Movements: `deposit` | `withdrawal` | `valuation`, with date, `amount_minor`, `currency_code` (must equal the account
  currency), optional note, optional `source_ref` (external id such as `bank:<id>`; unique among active movements, so
  importers can be idempotent; importers should look a reference up with `savings movement list --source-ref <ref>
  --include-deleted` so a movement the user deleted is not re-imported), optional `general_bank_account_id` (the non-savings bank account on the other side).
- Deposits carry `deposit_origin`: `transfer` (default; money moved from spending money, counts as "to savings") or
  `external` (did not come from tracked income, e.g. interest credited or legacy `independent_add`).
- Amounts: deposit/withdrawal > 0; valuation >= 0.
- Balance as of a date T (inclusive) = opening balance (when opening_date <= T) + deposits - withdrawals, counting only
  movements dated on a UTC day strictly after `opening_date` (movements on or before it are already contained in the
  opening balance and reported as `movements_before_opening`). Without an opening, all movements up to T count.
- Valuations never change the balance; the latest valuation up to T is reported as `last_valuation`.
- Movements are edited in place and soft-deleted. Every create/update/delete writes an `audit_events` row (update rows
  keep both `old` and `new` values). Moving a movement to another account requires the same currency; archived accounts
  accept no new movements and cannot be a move target, but movements already on an archived account can still be
  edited or deleted in place (corrections stay possible after archiving). Confirmation policies (e.g. "ask the user before editing") belong to the calling agent.
- Legacy migration (`0007`): every `savings_events` row becomes a deposit movement (`transfer_to_savings` -> origin
  `transfer`, `independent_add` -> `external`; amount, currency, date, note, created_at preserved; source bank account
  -> `general_bank_account_id`; original id -> `legacy_savings_event_id`). Events with a destination bank account map to
  one account per (bank account, currency) named `<alias> savings <CUR> #<bank_account_id>` linked to that bank account;
  events without one map to `Unassigned savings <CUR>`. Operators then rename accounts (`savings account rename`) and
  reassign movements (`savings movement update --id <id> --account <account>`).

### 4.12 Savings-funded expenses

- An expense entry may carry `funded_by_savings {account_id, amount_minor|null, note}`; `amount_minor = null` means the
  full entry amount. Set requires: active expense entry, active account in the entry currency, amount <= entry amount.
- The funded portion still counts in total spend but is excluded from budget `expenses` (and therefore from free money).
- Funding never changes the account balance: the matching `withdrawal` movement does. Each amount is thus counted once.
- At report time the funded amount is capped at the current entry amount; funding on an entry that is no longer an
  expense is ignored with a `SAVINGS_FUNDING_IGNORED` warning.
- Set replaces the previous funding (soft delete + insert); clear soft-deletes it; both are audited.

### 4.13 Tax reserve

- Single configuration: `currency_code`, `monthly_set_aside_minor`, `start_month` (YYYY-MM), optional opening
  `{opening_date, opening_balance_minor}`, optional `payment_category_id`, optional `payment_label_id`, `due_dates`
  (list of `MM-DD`, configurable, may be empty), optional `next_payment_estimate_minor`, optional
  `extra_payment_categories` (list of `{category_id, from_month}`, `from_month` YYYY-MM or null).
- Payments drawn from the reserve:
  - entries in the payment category, in the reserve currency, carrying the payment label when one is configured;
    expense entries are payments, income entries are refunds/credits (negative payments);
  - entries in an extra payment category, in the reserve currency, dated (UTC) in its `from_month` or later
    (null: every month); the payment label does not apply to them; expenses are payments, income are refunds. An
    extra category must differ from the payment category and from the other extra categories. Before `from_month`
    its entries are ordinary income/expenses. Use it when the reserve starts paying a second charge from a given
    month (e.g. a monthly contribution);
  - manual payment records (`tax-reserve payment add`, `--refund` stores a negative amount) for corrections/year-end.
- Balance as of T = opening + set_aside x months_accrued - payments, where
  - with an opening: months accrue from max(start_month, month after the opening month) through T's month (inclusive),
    and only payments dated on a UTC day after `opening_date` count (the opening replaces earlier set-asides/payments);
  - without an opening: months accrue from start_month through T's month, and payments from the first day of
    start_month count.
- Tracking: the reserve is tracked from `tracked_from` = `opening_date` (from the first instant of that UTC day) or,
  without an opening, the first day of `start_month`. Every status carries `tracked` (bool), `status`
  (`tracked` | `not_tracked`) and `tracked_from`. When T is before `tracked_from` the reserve did not exist yet:
  `status` is `not_tracked`, `balance_minor` is `null`, nothing is counted, `shortfall` is false and no
  `TAX_RESERVE_SHORTFALL` warning is emitted (projection and next due date are still reported).
- Projection: `next_payment_estimate_minor` when configured, else the most recent positive payment up to T in the
  payment category or a manual record (extra-category payments reduce the balance but never become the projection).
- With no extra payment categories, every output is unchanged (the settings, the status and the report omit the new
  keys). With extra categories, the settings and the status carry `extra_payment_categories`, the status echoes
  `payment_category_id`, and entry payments carry `category_id`; the monthly report never echoes them (a month before
  every `from_month` reports byte for byte as without extra categories).
- Months are UTC calendar months: an entry dated 2026-12-31T23:30:00Z is in December even where local time is
  already January.
  `next_due_date` = first configured due date on or after T. When the projection exceeds the balance a
  `TAX_RESERVE_SHORTFALL` warning is emitted (details in `*_major`).
- Changing the currency of an existing reserve requires restating its amounts in the same call: the monthly set-aside,
  and the opening and next-payment estimate when they are set (new values or explicit clear); otherwise
  `INVALID_ARGUMENT`. Stored amounts are never reinterpreted in another currency.
- A currency change while payments exist in the previous currency succeeds with a `TAX_RESERVE_CURRENCY_CHANGED`
  warning: those payments no longer count toward the reserve.
- Date windows (report month, payment lists) compare parsed instants, not timestamp strings.

## 5) Reporting, Balance, and Queries

Reports must always separate:
- earnings
- spending

Supported report scopes:
- custom range
- monthly
- bimonthly preset
- quarterly preset

Grouping options:
- day
- week
- month

Filters are combinable:
- dates
- categories
- labels
- payment method/card selectors

Label filter modes:
- `ANY`
- `ALL`
- `NONE`

Balance views:
- lifetime
- date range
- both

Report balance fields:
- `period_balance`: net balance for the selected report period.
- `general_balance`: lifetime general balance context.
- `monthly_balance`: emitted on monthly scope reports.

If currencies are mixed and no conversion is requested, return per-currency values.

### 5.1 Payment-method reporting requirements

Provide card/cash spending reports that include:
- spending grouped by payment instrument (`cash` and each card)
- total spending across all payment instruments
- subtotal by `credit`, `debit`, and `cash`
- outstanding credit liability per card per currency
- in-favor balances when overpayment occurred

Card/payment-method reporting must support time-scoped queries:
- custom range (`--from`, `--to`)
- monthly preset
- bimonthly preset
- quarterly preset

### 5.2 Payment-method querying requirements

Users can query spending by:
- `cash`
- `card_id`
- `card_nickname` (exact match)
- `card_lookup` text (case-insensitive match over nickname, description, and last4)

If lookup is ambiguous, return deterministic conflict/error with candidate cards.

### 5.3 Monthly budget report (`budget report --month YYYY-MM`)

One calendar month (UTC boundaries), one currency (`--currency`, default: tax reserve currency, else settings default).

- Tax-reserve payments/refunds are exactly the entries the reserve counts (section 4.13): in the payment category,
  in the reserve currency, and carrying the payment label when one is configured, or in an extra payment category
  from its `from_month`. Other entries in those categories (wrong currency, missing label, before `from_month`) stay
  normal income/expenses.
- `income` = income entries, excluding own transfers and tax-reserve refunds.
- `expenses` = expense entries, excluding own transfers, tax-reserve payments and the savings-funded portion.
- Precedence: an entry that is both a tax-reserve payment and labeled own transfer counts as a tax-reserve payment
  (on the `tax_payments` line and in the reserve balance), never as an own transfer.
- `tax_set_aside` = `monthly_set_aside` for months >= `start_month` (the opening cut-off only re-bases the reserve
  balance, it does not change the monthly budget line).
- `to_savings` = `deposit` movements with origin `transfer` (all accounts in the currency).
- `free` = income - expenses - tax_set_aside - to_savings.
- Detail lines: `total_spend` (expenses incl. the savings-funded portion), `savings_funded_expenses`,
  `savings_withdrawals`, `savings_external_deposits`, `tax_payments` (net, entries + manual records in the month),
  own-transfer totals, counts of entries/movements in other currencies (warning `OTHER_CURRENCY_IGNORED`).
- Tax reserve block (as of the last instant of the month) with balance, projection, next due date and shortfall
  (+ `TAX_RESERVE_SHORTFALL` warning), when the reserve is configured in the report currency. A month that ends
  before `tracked_from` reports `status: "not_tracked"` with `balance_major: null` and no shortfall/warning (text
  output: `not tracked (reserve opens <date>)`); the month containing the opening date is tracked from the opening
  balance. The month's tax payments still appear on the `tax_payments` line.
- Per active savings account in the currency: opening, deposits, withdrawals, balance (as of month end) and last
  valuation.
- Own transfers: entries carrying the configured `own_transfer_label_id` (`budget config set`) are neither income nor
  expense. Savings deposits/withdrawals and card payments are not entries, so they never count as income or expense.
- Monetary fields are `*_major` strings only (report contract rule). Human output renders a text table.

## 6) FX Conversion Rules

- Provider: Frankfurter API (`api.frankfurter.app`) backed by ECB reference data.
- Conversion is optional (`--convert-to <CURRENCY>`).
- Default reporting remains grouped by currency.
- Past/current transactions use historical rate at transaction date.
- Future-dated transactions use latest available rate and must be marked as estimate.
- Persist FX rate snapshots used in conversion for reproducibility.

## 7) Technical Architecture

Package layout:
- `cmd/boring-budget` (entrypoint)
- `internal/cli` (commands/flags/rendering)
- `internal/mcp` (MCP stdio server: protocol, tool registry, thin tool handlers)
- `internal/service` (use cases)
- `internal/domain` (business rules)
- `internal/store/sqlite` (repos + SQL integration)
- `internal/store/sqlite/queries` (SQLC query definitions)
- `internal/store/sqlite/sqlc` (generated SQLC code)
- `internal/reporting` (aggregation/grouping)
- `internal/fx` (provider + conversion)
- `internal/config` (settings/onboarding)
- `migrations` (Goose migrations)
- `docs/contracts` (agent-facing contract examples)

Rules:
- Keep business logic out of CLI handlers.
- Use Goose for migrations.
- Use SQLC for query execution (no hand-written repository CRUD SQL strings).
- Use transactions for multi-step writes.
- Add/maintain indexes for reporting/filter hot paths.
- Serialize writes when needed for concurrent agent operations.

## 8) Data Model (High Level)

Core entities:
- `transactions`
- `transactions.bank_account_id` (nullable attribution to `bank_accounts`)
- `categories`
- `labels`
- `transaction_labels`
- `monthly_caps`
- `monthly_cap_changes`
- `settings`
- `fx_rate_snapshots`
- `savings_events` (legacy, frozen since `0007`)
- `savings_events.source_bank_account_id` (nullable)
- `savings_events.destination_bank_account_id` (nullable)
- `bank_accounts`
- `balance_account_links`
- `scheduled_payments`
- `scheduled_payment_executions`
- `savings_accounts`
- `savings_movements`
- `entry_savings_funding`
- `tax_reserve_settings` (single row; `extra_payment_categories` is a JSON array, migration 0008)
- `tax_reserve_payments`
- `budget_settings` (single row, `own_transfer_label_id`)
- `audit_events`
- `schema_migrations`

Payment-instrument entities:
- `cards`
  - `id`, `nickname` (unique, ci), `description`, `last4`, `brand`, `card_type`, `due_day`, timestamps, `deleted_at_utc`
- `transaction_payment_methods`
  - `transaction_id`, `method_type` (`cash|card`), `card_id` nullable
- `credit_liability_events`
  - `id`, `card_id`, `currency_code`, `event_type` (`charge|payment|adjustment`), `amount_minor_signed`, `reference_transaction_id` nullable, `note` nullable, timestamps

Migration requirement:
- Existing expense records must default to `cash` when migrating to payment-method-aware schema.

## 9) CLI and Agent Contracts

Every command supports:
- `--output human`
- `--output json`

JSON envelope:
- `ok`
- `data`
- `warnings[]`
- `error { code, message, details }`
- `meta { api_version, timestamp_utc }`

Maintain:
- stable exit-code table
- error-code catalog
- contract examples for key commands and new payment-card surfaces

No interactive prompts in core commands by default.

### 9.1 New command surfaces (required)

Savings accounts, tax reserve and budget (see `docs/COMMANDS.md`):
- `savings account add|list|rename|update|archive`
- `savings movement add|list|update|delete`
- `entry savings-funding set|clear`
- `tax-reserve config set|show`, `tax-reserve payment add|list|delete`, `tax-reserve show`
- `budget config set|show`, `budget report`

Card management:
- `card add`
- `card list`
- `card update`
- `card delete`
- `card due show`

Credit liability management:
- `card debt show`
- `card payment add`

Reporting/querying:
- payment-method report variant (or equivalent flags on existing report commands) with time scope support:
  - custom range (`--from`, `--to`)
  - monthly preset
  - bimonthly preset
  - quarterly preset
- entry/report filters for:
  - `cash`
  - `card_id`
  - `card_nickname`
  - `card_lookup` text

### 9.2 MCP server

`boring-budget mcp` exposes the service layer to MCP hosts over stdio (operating guide: `docs/MCP.md`).

- Transport: stdio, JSON-RPC 2.0, newline-delimited messages; stdout carries protocol messages only.
- Protocol: latest supported revision is `2025-11-25`; `2025-06-18`, `2025-03-26` and `2024-11-05` are accepted.
  A supported requested version is echoed, otherwise the latest is returned.
- Methods: `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`.
- DB selection follows the global rule: `--db-path`, then `BORING_BUDGET_DB_PATH`, then the default path.
- Tools are thin typed wrappers over `internal/service` (no shelling out to CLI commands, no business logic in `internal/mcp`).
- Every tool input schema is a closed object (`additionalProperties: false`), and arguments are validated before execution.
- Annotations: read tools set `readOnlyHint: true`; writes set `destructiveHint` explicitly; tools that may call the FX provider set `openWorldHint: true`.
- Write tools return the resulting record. Destructive tools require `confirm: true` and refuse otherwise with `INVALID_ARGUMENT`.
- `data restore` and `data import` are not exposed over MCP. `data_backup` only creates new files, refuses symlinks and writes the file with mode `0600`.
- Budget-model tools (savings accounts/movements, savings funding, tax reserve, `report_budget`) mirror the CLI surfaces in section 9.1; `savings_movement_update` is treated as destructive (requires `confirm: true`).
- Input limits: a message line is capped at 8 MiB (`-32600`); notes at most 4096 characters; names at most the category name limit.
- Shared read tools return the same `data`/`warnings` as the matching CLI `--output json` command (parity-tested).
- Tool results carry the CLI JSON envelope in `structuredContent` (and serialized in a text content block). Failures set `isError: true` and use the stable error codes in `docs/contracts/errors.md`.
- The `tools/list` result is a contract: `docs/contracts/mcp-tools-list.json`.
- No authentication: the server is local-only. Hosts that expose it further must add their own auth and guards.
- Requests are processed sequentially (writes serialized), one session per process, no daemon.
- `--output` does not apply to `mcp`: the wire format is always MCP JSON-RPC.

## 10) Onboarding and Portability

First-run setup supports:
- default currency
- display timezone
- optional opening balance
- optional current month cap

Data portability supports:
- import: CSV and JSON (including payment method/card metadata)
- export: CSV and JSON (including payment method/card metadata)
- full backup/restore

## 11) Quality and Reliability

- Unit tests for domain rules.
- Integration tests against temporary SQLite DB.
- Golden tests for JSON contracts.
- Deterministic ordering/schema for agent workflows.
- Additional required coverage for this feature:
  - card CRUD + uniqueness invariants
  - expense default-to-cash behavior
  - credit/debit/cash report aggregation
  - credit liability charge/payment/overpayment semantics
  - due-date calculations from `due_day`
  - card lookup ambiguity handling

## 12) Delivery Phases

1. Foundation: schema + migrations for cards/payment methods/liability events.
2. Core flows: card CRUD, expense payment-method capture, default-to-cash migration behavior.
3. Liability flows: credit charge events, payment events, debt/in-favor balances.
4. Reporting/query: payment-method reports, filters, due-date queries.
5. Contracts and hardening: docs/contracts updates, error/exit alignment, tests.
6. Future enhancements: reminder workflows and advanced debt tooling.

## 13) References

- Frankfurter docs: https://frankfurter.dev/docs/
- Frankfurter source: https://github.com/hakanensari/frankfurter
- ECB rates context: https://www.ecb.europa.eu/stats/policy_and_exchange_rates/euro_reference_exchange_rates/html/index.en.html
