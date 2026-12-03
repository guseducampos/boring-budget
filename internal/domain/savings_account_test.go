package domain

import (
	"errors"
	"testing"
	"time"
)

func strPtr(value string) *string { return &value }
func i64Ptr(value int64) *int64   { return &value }

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("parse time %q: %v", value, err)
	}
	return parsed
}

func movement(id, accountID int64, movementType string, amount int64, date string) SavingsMovement {
	m := SavingsMovement{ID: id, AccountID: accountID, MovementType: movementType, AmountMinor: amount, CurrencyCode: "EUR", MovementDateUTC: date}
	if movementType == SavingsMovementTypeDeposit {
		m.DepositOrigin = strPtr(SavingsDepositOriginTransfer)
	}
	return m
}

func TestComputeSavingsAccountBalanceOpeningCutOffAndValuation(t *testing.T) {
	t.Parallel()

	account := SavingsAccount{ID: 1, CurrencyCode: "EUR", OpeningBalanceMinor: i64Ptr(100000), OpeningDate: strPtr("2026-01-31")}
	deleted := movement(6, 1, SavingsMovementTypeDeposit, 99999, "2026-02-03T00:00:00Z")
	deleted.DeletedAtUTC = strPtr("2026-02-04T00:00:00Z")
	movements := []SavingsMovement{
		movement(1, 1, SavingsMovementTypeDeposit, 5000, "2026-01-31T18:00:00Z"),     // on opening date: inside opening
		movement(2, 1, SavingsMovementTypeDeposit, 20000, "2026-02-01T00:00:00Z"),    // counts
		movement(3, 1, SavingsMovementTypeWithdrawal, 30000, "2026-02-10T00:00:00Z"), // counts
		movement(4, 1, SavingsMovementTypeValuation, 95000, "2026-02-15T00:00:00Z"),
		movement(5, 1, SavingsMovementTypeValuation, 91000, "2026-02-20T00:00:00Z"),
		movement(7, 2, SavingsMovementTypeDeposit, 77700, "2026-02-05T00:00:00Z"), // other account
		movement(8, 1, SavingsMovementTypeDeposit, 1000, "2026-03-05T00:00:00Z"),  // after asOf
		deleted,
	}

	balance, err := ComputeSavingsAccountBalance(account, movements, mustTime(t, "2026-02-28T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute balance: %v", err)
	}
	if balance.BalanceMinor != 100000+20000-30000 {
		t.Fatalf("unexpected balance %d", balance.BalanceMinor)
	}
	if balance.MovementsBeforeOpening != 1 {
		t.Fatalf("expected 1 movement before opening, got %d", balance.MovementsBeforeOpening)
	}
	if balance.LastValuation == nil || balance.LastValuation.MovementID != 5 || balance.LastValuation.AmountMinor != 91000 {
		t.Fatalf("unexpected last valuation %+v", balance.LastValuation)
	}
}

func TestComputeSavingsAccountBalanceOpeningAfterAsOfIsIgnored(t *testing.T) {
	t.Parallel()

	account := SavingsAccount{ID: 1, CurrencyCode: "EUR", OpeningBalanceMinor: i64Ptr(50000), OpeningDate: strPtr("2026-06-30")}
	balance, err := ComputeSavingsAccountBalance(account, nil, mustTime(t, "2026-05-31T23:59:59Z"))
	if err != nil {
		t.Fatalf("compute balance: %v", err)
	}
	if balance.BalanceMinor != 0 || balance.OpeningBalanceMinor != 0 {
		t.Fatalf("expected zero balance before opening date, got %+v", balance)
	}
}

func TestEffectiveFundedAmount(t *testing.T) {
	t.Parallel()

	expense := Entry{ID: 1, Type: EntryTypeExpense, AmountMinor: 10000}
	if got := EffectiveFundedAmount(expense, EntrySavingsFunding{}); got != 10000 {
		t.Fatalf("default funding should be full amount, got %d", got)
	}
	if got := EffectiveFundedAmount(expense, EntrySavingsFunding{AmountMinor: i64Ptr(4000)}); got != 4000 {
		t.Fatalf("partial funding expected 4000, got %d", got)
	}
	if got := EffectiveFundedAmount(expense, EntrySavingsFunding{AmountMinor: i64Ptr(15000)}); got != 10000 {
		t.Fatalf("funding must be capped at entry amount, got %d", got)
	}
	income := Entry{ID: 2, Type: EntryTypeIncome, AmountMinor: 10000}
	if got := EffectiveFundedAmount(income, EntrySavingsFunding{}); got != 0 {
		t.Fatalf("income is never funded, got %d", got)
	}
}

func TestSavingsMovementNormalization(t *testing.T) {
	t.Parallel()

	if _, err := NormalizeSavingsMovementType("transfer"); !errors.Is(err, ErrInvalidSavingsMovementType) {
		t.Fatalf("expected invalid movement type, got %v", err)
	}
	if origin, err := NormalizeSavingsDepositOrigin(""); err != nil || origin != SavingsDepositOriginTransfer {
		t.Fatalf("default origin should be transfer, got %q %v", origin, err)
	}
	if err := ValidateSavingsMovementAmount(SavingsMovementTypeValuation, 0); err != nil {
		t.Fatalf("zero valuation should be valid: %v", err)
	}
	if err := ValidateSavingsMovementAmount(SavingsMovementTypeDeposit, 0); err == nil {
		t.Fatalf("zero deposit should be invalid")
	}
	if date, err := NormalizeOpeningDate("2026-03-01T23:30:00-03:00"); err != nil || date != "2026-03-02" {
		t.Fatalf("expected UTC date 2026-03-02, got %q %v", date, err)
	}
}

func TestTimestampInRangeComparesInstants(t *testing.T) {
	t.Parallel()

	// Lexically "...10:00:00.5Z" < "...10:00:00Z" ('.' < 'Z'), but it is later in time.
	in, err := TimestampInRange("2026-03-31T10:00:00.5Z", "2026-03-31T10:00:00Z", "")
	if err != nil || !in {
		t.Fatalf("fractional second after the bound should be in range: %v %v", in, err)
	}
	in, err = TimestampInRange("2026-04-01T00:00:00Z", "", "2026-03-31T23:59:59.999999999Z")
	if err != nil || in {
		t.Fatalf("next month should be out of range: %v %v", in, err)
	}
	in, err = TimestampInRange("2026-03-31T23:30:00-01:00", "", "2026-03-31T23:59:59.999999999Z")
	if err != nil || in {
		t.Fatalf("offset timestamps compare as instants: %v %v", in, err)
	}
}
