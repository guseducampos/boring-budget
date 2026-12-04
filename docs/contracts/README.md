---
summary: Deterministic JSON contract guide and example index for agent integrations.
read_when:
  - Changing JSON output structure, warnings, or envelope fields.
  - Building or fixing agent flows that parse boring-budget responses.
---

# boring-budget Agent Contracts

This folder defines deterministic JSON contract examples for agent integrations.

## Envelope (all JSON responses)

```json
{
  "ok": true,
  "data": {},
  "warnings": [],
  "error": null,
  "meta": {
    "api_version": "v1",
    "timestamp_utc": "2026-02-10T00:00:00Z"
  }
}
```

Rules:
- Fixtures are canonicalized in tests before comparison; JSON object key order is not semantically relevant.
- Persistence and core transaction entities remain minor-unit based (`amount_minor`) plus `currency_code`.
- Entry contracts may include optional bank-account attribution fields (`bank_account_id`) and an optional `funded_by_savings` object (`entry_id`, `account_id`, `amount_minor|null`, `note`, `created_at_utc`).
- Savings-account, movement, funding and tax-reserve contracts are entity contracts (`*_minor`); `budget report` is a report contract (`*_major` only, including warning details).
- Report contracts (`report *` and report export) expose amount fields in major-unit string form (`*_major`) and must not include `*_minor` keys.
- Human-facing commands may accept major-unit input flags (for example, `--amount`) with deterministic conversion.
- Use ISO-8601 UTC timestamps (`...Z`).
- Replace volatile timestamps in examples with `<timestamp_utc>`.
- Keep arrays deterministically ordered (typically by date, then ID).
- `error` is `null` on success, object on failure: `{ "code", "message", "details" }`.

## Files

- `entry-add.json`: `entry add --output json` success contract.
- `entry-update.json`: `entry update --output json` success contract.
- `card-add.json`: `card add --output json` success contract.
- `card-due-show.json`: `card due show --output json` success contract.
- `card-debt-show.json`: `card debt show --output json` success contract.
- `card-payment-add.json`: `card payment add --output json` success contract.
- `cap-set.json`: `cap set --output json` success contract with cap history change.
- `cap-show.json`: `cap show --output json` success contract.
- `cap-history.json`: `cap history --output json` success contract.
- `report-monthly.json`: `report monthly --output json` success contract.
- `report-range.json`: `report range --output json` success contract.
- `report-bimonthly.json`: `report bimonthly --output json` success contract.
- `report-quarterly.json`: `report quarterly --output json` success contract.
- `bank-account-add.json`: `bank-account add --output json` success contract.
- `savings-show.json`: `savings show --output json` success contract.
- `schedule-add.json`: `schedule add --output json` success contract.
- `balance-show.json`: `balance show --output json` success contract.
- `setup-init.json`: `setup init --output json` onboarding success contract.
- `data-export.json`: `data export --resource entries --output json` success contract.
- `data-export-report.json`: `data export --resource report --output json` success contract.
- `mcp-tools-list.json`: `boring-budget mcp` `tools/list` result (tool names, input schemas, annotations). See `docs/MCP.md`.
- `savings-account-list.json`: `savings account list --as-of ... --output json` (accounts with derived balance and last valuation).
- `savings-movement-add.json`: `savings movement add --output json` (also the shape of `movement` in update/delete/list).
- `entry-savings-funding-set.json`: `entry savings-funding set --output json`.
- `tax-reserve-show.json`: `tax-reserve show --as-of ... --output json` with `TAX_RESERVE_SHORTFALL` warning.
- `tax-reserve-show-extra-categories.json`: the same reserve with an extra payment category counted from a later month (`extra_payment_categories`, `payment_category_id`, and `category_id` on entry payments; these keys are absent without extra categories).
- `budget-report.json`: `budget report --month ... --output json` (report contract: `*_major` only).
- `budget-report-pre-opening.json`: `budget report` for a month that ends before the tax reserve opening date (`tax_reserve.status: "not_tracked"`, `balance_major: null`, no warning).
- `errors.md`: stable error and warning code catalog.
- `exit-codes.md`: stable CLI exit-code table.
