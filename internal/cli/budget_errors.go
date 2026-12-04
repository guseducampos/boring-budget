package cli

import (
	"errors"
	"fmt"

	"boring-budget/internal/cli/output"
	"boring-budget/internal/domain"
	"boring-budget/internal/service"
	"github.com/spf13/cobra"
)

// budgetCLIError is used by the savings-account, tax-reserve and budget
// command surfaces for argument errors detected in the CLI layer.
type budgetCLIError struct {
	Code    string
	Message string
	Details any
}

func (e *budgetCLIError) Error() string {
	if e == nil {
		return "budget command error"
	}
	return e.Message
}

func budgetInvalidArgument(message string, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	return &budgetCLIError{Code: "INVALID_ARGUMENT", Message: message, Details: details}
}

func printBudgetError(cmd *cobra.Command, format string, err error) error {
	if cmd == nil {
		return fmt.Errorf("nil command")
	}
	if err == nil {
		return output.Print(cmd.OutOrStdout(), format, output.NewErrorEnvelope("INTERNAL_ERROR", "unexpected internal failure", map[string]any{}, nil))
	}
	var cliErr *budgetCLIError
	if errors.As(err, &cliErr) {
		return output.Print(cmd.OutOrStdout(), format, output.NewErrorEnvelope(cliErr.Code, cliErr.Message, cliErr.Details, nil))
	}
	var entryErr *entryCLIError
	if errors.As(err, &entryErr) {
		return output.Print(cmd.OutOrStdout(), format, output.NewErrorEnvelope(entryErr.Code, entryErr.Message, entryErr.Details, nil))
	}
	code, message := classifyBudgetError(err)
	return output.Print(cmd.OutOrStdout(), format, output.NewErrorEnvelope(code, message, map[string]any{"reason": err.Error()}, nil))
}

func classifyBudgetError(err error) (string, string) {
	switch {
	case errors.Is(err, domain.ErrInvalidCurrencyCode):
		return "INVALID_CURRENCY_CODE", "currency must be a 3-letter ISO code"
	case errors.Is(err, domain.ErrInvalidDateRange):
		return "INVALID_DATE_RANGE", "from must be less than or equal to to"
	case errors.Is(err, domain.ErrSavingsAccountNotFound),
		errors.Is(err, domain.ErrSavingsMovementNotFound),
		errors.Is(err, domain.ErrSavingsFundingNotFound),
		errors.Is(err, domain.ErrTaxPaymentNotFound),
		errors.Is(err, domain.ErrEntryNotFound),
		errors.Is(err, domain.ErrBankAccountNotFound),
		errors.Is(err, domain.ErrCategoryNotFound),
		errors.Is(err, domain.ErrLabelNotFound):
		return "NOT_FOUND", err.Error()
	case errors.Is(err, domain.ErrTaxReserveNotConfigured):
		return "TAX_RESERVE_NOT_CONFIGURED", "tax reserve is not configured (run tax-reserve config set)"
	case errors.Is(err, domain.ErrSavingsAccountNameConflict),
		errors.Is(err, domain.ErrSavingsSourceRefConflict),
		errors.Is(err, domain.ErrTaxPaymentSourceRefExists):
		return "CONFLICT", err.Error()
	case errors.Is(err, domain.ErrSavingsAccountArchived):
		return "SAVINGS_ACCOUNT_ARCHIVED", "savings account is archived"
	case errors.Is(err, domain.ErrInvalidAmount):
		return "INVALID_ARGUMENT", "amount must be a valid decimal number"
	case errors.Is(err, domain.ErrInvalidAmountPrecision):
		return "INVALID_ARGUMENT", "amount has too many decimal places for currency"
	case errors.Is(err, domain.ErrAmountOverflow):
		return "INVALID_ARGUMENT", "amount is too large"
	case errors.Is(err, domain.ErrInvalidAmountMinor):
		return "INVALID_ARGUMENT", "amount must be greater than zero"
	case errors.Is(err, domain.ErrInvalidTransactionDate):
		return "INVALID_ARGUMENT", "date/from/to must be RFC3339 or YYYY-MM-DD"
	case errors.Is(err, domain.ErrInvalidMonthKey):
		return "INVALID_ARGUMENT", "month must use YYYY-MM format"
	case errors.Is(err, service.ErrBudgetCurrencyRequired),
		errors.Is(err, domain.ErrInvalidSavingsAccountID),
		errors.Is(err, domain.ErrInvalidSavingsAccountName),
		errors.Is(err, domain.ErrInvalidOpeningBalance),
		errors.Is(err, domain.ErrInvalidOpeningDate),
		errors.Is(err, domain.ErrOpeningBalanceIncomplete),
		errors.Is(err, domain.ErrInvalidSavingsMovementID),
		errors.Is(err, domain.ErrInvalidSavingsMovementType),
		errors.Is(err, domain.ErrInvalidSavingsDepositOrigin),
		errors.Is(err, domain.ErrSavingsMovementCurrency),
		errors.Is(err, domain.ErrNoSavingsMovementUpdateFields),
		errors.Is(err, domain.ErrNoSavingsAccountUpdateFields),
		errors.Is(err, domain.ErrSavingsFundingRequiresExpense),
		errors.Is(err, domain.ErrSavingsFundingExceedsEntry),
		errors.Is(err, domain.ErrSavingsFundingCurrencyMismatch),
		errors.Is(err, domain.ErrInvalidTaxSetAside),
		errors.Is(err, domain.ErrInvalidDueDates),
		errors.Is(err, domain.ErrInvalidExtraPaymentCategories),
		errors.Is(err, domain.ErrInvalidTaxPaymentID),
		errors.Is(err, domain.ErrTaxPaymentCurrency),
		errors.Is(err, domain.ErrInvalidTaxPaymentEstimate),
		errors.Is(err, domain.ErrTaxReserveRequiresSetAside),
		errors.Is(err, domain.ErrTaxReserveCurrencyAmounts),
		errors.Is(err, domain.ErrInvalidEntryID),
		errors.Is(err, domain.ErrInvalidBankAccountID),
		errors.Is(err, domain.ErrInvalidCategoryID),
		errors.Is(err, domain.ErrInvalidLabelID):
		return "INVALID_ARGUMENT", err.Error()
	default:
		return "DB_ERROR", "database operation failed"
	}
}

func requireDB(opts *RootOptions) error {
	if opts == nil || opts.db == nil {
		return &budgetCLIError{
			Code:    "DB_ERROR",
			Message: "database operation failed",
			Details: map[string]any{"reason": "database connection unavailable"},
		}
	}
	return nil
}

func cmdOutputFormat(opts *RootOptions) string {
	if opts == nil {
		return output.FormatHuman
	}
	return opts.Output
}

func toWarningPayloads(warnings []domain.Warning) []output.WarningPayload {
	out := make([]output.WarningPayload, 0, len(warnings))
	for _, warning := range warnings {
		out = append(out, output.WarningPayload{Code: warning.Code, Message: warning.Message, Details: warning.Details})
	}
	return out
}
