package mcp

import (
	"errors"
	"fmt"
	"strings"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/service"
)

// ToolError is a handler failure with an explicit stable error code from
// docs/contracts/errors.md.
type ToolError struct {
	Code    string
	Message string
	Details any
}

func (e *ToolError) Error() string { return e.Message }

func invalidArgument(field, message string) *ToolError {
	return &ToolError{Code: "INVALID_ARGUMENT", Message: message, Details: map[string]any{"field": field}}
}

// errorEnvelope maps any handler or validation error to the CLI error
// envelope using the stable error code catalog.
func errorEnvelope(err error) output.Envelope {
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		details := toolErr.Details
		if details == nil {
			details = map[string]any{}
		}
		return output.NewErrorEnvelope(toolErr.Code, toolErr.Message, details, nil)
	}

	var schemaErr *SchemaError
	if errors.As(err, &schemaErr) {
		return output.NewErrorEnvelope("INVALID_ARGUMENT", "arguments do not match the tool input schema: "+schemaErr.Error(), map[string]any{
			"field":  schemaErr.Path,
			"reason": schemaErr.Message,
		}, nil)
	}

	code, message := classifyError(err)
	return output.NewErrorEnvelope(code, message, map[string]any{"reason": err.Error()}, nil)
}

type errorClass struct {
	err     error
	code    string
	message string
}

// errorClasses mirrors the per-command mappings used by internal/cli so MCP
// callers see the same codes and messages as CLI JSON callers.
var errorClasses = []errorClass{
	{domain.ErrInvalidCurrencyCode, "INVALID_CURRENCY_CODE", "currency must be a 3-letter ISO code"},
	{domain.ErrInvalidDateRange, "INVALID_DATE_RANGE", "from must be less than or equal to to"},
	{domain.ErrFXRateUnavailable, "FX_RATE_UNAVAILABLE", "required FX rate could not be resolved"},

	{domain.ErrInvalidEntryType, "INVALID_ARGUMENT", "type must be one of: income|expense"},
	{domain.ErrInvalidAmount, "INVALID_ARGUMENT", "amount must be a valid decimal number"},
	{domain.ErrInvalidAmountPrecision, "INVALID_ARGUMENT", "amount has too many decimal places for currency"},
	{domain.ErrAmountOverflow, "INVALID_ARGUMENT", "amount is too large"},
	{domain.ErrInvalidAmountMinor, "INVALID_ARGUMENT", "amount must be greater than zero"},
	{domain.ErrInvalidTransactionDate, "INVALID_ARGUMENT", "date/from/to must be RFC3339 or YYYY-MM-DD"},
	{domain.ErrInvalidEntryID, "INVALID_ARGUMENT", "id must be a positive integer"},
	{domain.ErrNoEntryUpdateFields, "INVALID_ARGUMENT", "at least one update field is required"},
	{domain.ErrInvalidCategoryID, "INVALID_ARGUMENT", "category_id must be a positive integer"},
	{domain.ErrCategoryNameRequired, "INVALID_ARGUMENT", "category name is required"},
	{domain.ErrCategoryNameTooLong, "INVALID_ARGUMENT", fmt.Sprintf("category name must be at most %d characters", domain.CategoryNameMaxLength)},
	{domain.ErrInvalidLabelName, "INVALID_ARGUMENT", "label name is required"},
	{domain.ErrInvalidLabelID, "INVALID_ARGUMENT", "label_id must be a positive integer"},
	{domain.ErrInvalidLabelMode, "INVALID_ARGUMENT", "label_mode must be one of: any|all|none"},
	{domain.ErrInvalidBankAccountID, "INVALID_ARGUMENT", "bank account id must be a positive integer"},
	{domain.ErrInvalidCardID, "INVALID_ARGUMENT", "card_id must be a positive integer"},
	{domain.ErrInvalidPaymentMethod, "INVALID_ARGUMENT", "payment_method must be one of: cash|card"},
	{domain.ErrInvalidPaymentFilter, "INVALID_ARGUMENT", "payment_method filter must be one of: cash|card|credit|debit"},
	{domain.ErrCardSelectorConflict, "INVALID_ARGUMENT", "card_id, card_nickname and card_lookup are mutually exclusive"},
	{domain.ErrCardRequired, "INVALID_ARGUMENT", "card selector is required when payment_method is card"},
	{domain.ErrCardNotAllowed, "INVALID_ARGUMENT", "card selector cannot be used when payment_method is cash"},
	{domain.ErrPaymentNotAllowed, "INVALID_ARGUMENT", "payment method options are only valid for expense entries"},
	{domain.ErrInvalidSavingsEventType, "INVALID_ARGUMENT", "event_type is invalid"},
	{domain.ErrInvalidMonthKey, "INVALID_ARGUMENT", "month must use YYYY-MM"},
	{domain.ErrInvalidCapAmount, "INVALID_ARGUMENT", "amount must be greater than zero"},
	{domain.ErrInvalidReportScope, "INVALID_ARGUMENT", "report scope is invalid"},
	{domain.ErrInvalidReportGrouping, "INVALID_ARGUMENT", "group_by must be one of: day|week|month"},
	{domain.ErrInvalidReportPeriod, "INVALID_ARGUMENT", "report period is invalid"},
	{domain.ErrInvalidSavingsAccountID, "INVALID_ARGUMENT", "savings account id must be a positive integer"},
	{domain.ErrInvalidSavingsAccountName, "INVALID_ARGUMENT", fmt.Sprintf("savings account name is required (at most %d characters)", domain.SavingsAccountNameMaxLength)},
	{domain.ErrInvalidOpeningBalance, "INVALID_ARGUMENT", "opening balance must be zero or positive"},
	{domain.ErrInvalidOpeningDate, "INVALID_ARGUMENT", "opening date must be YYYY-MM-DD"},
	{domain.ErrOpeningBalanceIncomplete, "INVALID_ARGUMENT", "opening balance and opening date must be set together"},
	{domain.ErrInvalidSavingsMovementID, "INVALID_ARGUMENT", "movement id must be a positive integer"},
	{domain.ErrInvalidSavingsMovementType, "INVALID_ARGUMENT", "type must be one of: deposit|withdrawal|valuation"},
	{domain.ErrInvalidSavingsDepositOrigin, "INVALID_ARGUMENT", "origin must be one of: transfer|external (deposits only)"},
	{domain.ErrSavingsMovementCurrency, "INVALID_ARGUMENT", "movement currency must match the savings account currency"},
	{domain.ErrNoSavingsMovementUpdateFields, "INVALID_ARGUMENT", "at least one update field is required"},
	{domain.ErrNoSavingsAccountUpdateFields, "INVALID_ARGUMENT", "at least one update field is required"},
	{domain.ErrSavingsFundingRequiresExpense, "INVALID_ARGUMENT", "savings funding requires an expense entry"},
	{domain.ErrSavingsFundingExceedsEntry, "INVALID_ARGUMENT", "savings funding amount exceeds entry amount"},
	{domain.ErrSavingsFundingCurrencyMismatch, "INVALID_ARGUMENT", "savings funding account currency must match entry currency"},
	{domain.ErrInvalidTaxSetAside, "INVALID_ARGUMENT", "monthly set-aside must be zero or positive"},
	{domain.ErrInvalidDueDates, "INVALID_ARGUMENT", "due dates must be MM-DD values"},
	{domain.ErrInvalidExtraPaymentCategories, "INVALID_ARGUMENT", "extra payment categories need a positive category_id, an optional from_month YYYY-MM, no repeats and not the main payment category"},
	{domain.ErrInvalidTaxPaymentID, "INVALID_ARGUMENT", "payment id must be a positive integer"},
	{domain.ErrTaxPaymentCurrency, "INVALID_ARGUMENT", "tax payment currency must match the tax reserve currency"},
	{domain.ErrInvalidTaxPaymentEstimate, "INVALID_ARGUMENT", "next payment estimate must be greater than zero"},
	{domain.ErrTaxReserveCurrencyAmounts, "INVALID_ARGUMENT", "changing the reserve currency requires restating monthly_set_aside, opening_balance/opening_date (or null) and next_payment_estimate (or null)"},
	{domain.ErrTaxReserveRequiresSetAside, "INVALID_ARGUMENT", "monthly set-aside and start month are required on first configuration"},
	{service.ErrBudgetCurrencyRequired, "INVALID_ARGUMENT", "currency is required (no tax reserve or default currency configured)"},

	{domain.ErrCategoryNotFound, "NOT_FOUND", "category not found"},
	{domain.ErrLabelNotFound, "NOT_FOUND", "label not found"},
	{domain.ErrEntryNotFound, "NOT_FOUND", "entry not found"},
	{domain.ErrBankAccountNotFound, "NOT_FOUND", "bank account not found"},
	{domain.ErrCardNotFound, "NOT_FOUND", "card not found"},
	{domain.ErrCapNotFound, "NOT_FOUND", "cap not found"},
	{domain.ErrSettingsNotFound, "NOT_FOUND", "settings not found"},
	{domain.ErrSavingsAccountNotFound, "NOT_FOUND", "savings account not found"},
	{domain.ErrSavingsMovementNotFound, "NOT_FOUND", "savings movement not found"},
	{domain.ErrSavingsFundingNotFound, "NOT_FOUND", "entry savings funding not found"},
	{domain.ErrTaxPaymentNotFound, "NOT_FOUND", "tax payment not found"},

	{domain.ErrSavingsAccountArchived, "SAVINGS_ACCOUNT_ARCHIVED", "savings account is archived"},
	{domain.ErrTaxReserveNotConfigured, "TAX_RESERVE_NOT_CONFIGURED", "tax reserve is not configured (run tax_reserve_config_set)"},

	{domain.ErrCategoryNameConflict, "CONFLICT", "category name already exists"},
	{domain.ErrLabelNameConflict, "CONFLICT", "label name already exists"},
	{domain.ErrCardLookupAmbiguous, "CONFLICT", "card lookup matches multiple cards"},
	{domain.ErrSavingsAccountNameConflict, "CONFLICT", "savings account name already exists"},
	{domain.ErrSavingsSourceRefConflict, "CONFLICT", "savings movement source_ref already exists"},
	{domain.ErrTaxPaymentSourceRefExists, "CONFLICT", "tax payment source_ref already exists"},

	{domain.ErrStorage, "DB_ERROR", "database operation failed"},
}

func classifyError(err error) (string, string) {
	for _, class := range errorClasses {
		if errors.Is(err, class.err) {
			return class.code, class.message
		}
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unique constraint") || strings.Contains(message, "constraint failed") {
		return "CONFLICT", "conflict while processing request"
	}
	return "DB_ERROR", "database operation failed"
}
