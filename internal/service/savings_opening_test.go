package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"boring-budget/internal/domain"
	sqlitestore "boring-budget/internal/store/sqlite"
)

// TestSavingsShowDoesNotDoubleCountMovementsBeforeOpening covers the common
// real-world sequence: a deposit is recorded, later the account gets an
// opening balance that already contains it. The legacy general/savings replay
// must agree with the savings-account balance.
func TestSavingsShowDoesNotDoubleCountMovementsBeforeOpening(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db, err := sqlitestore.OpenAndMigrate(ctx, filepath.Join(t.TempDir(), "opening.db"), portabilityMigrationsDirFromThisFile(t))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	repo := sqlitestore.NewSavingsRepo(db)
	accounts, err := NewSavingsAccountService(repo)
	if err != nil {
		t.Fatalf("account service: %v", err)
	}
	account, err := accounts.AddAccount(ctx, SavingsAccountAddRequest{Name: "Savings A", CurrencyCode: "EUR"})
	if err != nil {
		t.Fatalf("add account: %v", err)
	}
	if _, err := accounts.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID: account.ID, MovementType: domain.SavingsMovementTypeDeposit, AmountMinor: 10000, MovementDateUTC: "2026-01-10",
	}); err != nil {
		t.Fatalf("add deposit: %v", err)
	}
	opening := int64(10000)
	openingDate := "2026-01-31"
	if _, err := accounts.UpdateAccount(ctx, domain.SavingsAccountUpdateInput{
		ID: account.ID, SetOpening: true, OpeningBalanceMinor: &opening, OpeningDate: &openingDate,
	}); err != nil {
		t.Fatalf("set opening: %v", err)
	}
	if _, err := accounts.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID: account.ID, MovementType: domain.SavingsMovementTypeWithdrawal, AmountMinor: 2500, MovementDateUTC: "2026-02-05",
	}); err != nil {
		t.Fatalf("add withdrawal: %v", err)
	}

	svc, err := NewSavingsService(sqlitestore.NewEntryRepo(db), repo, WithSavingsAccountResolver(repo))
	if err != nil {
		t.Fatalf("savings service: %v", err)
	}
	views, err := svc.Show(ctx, SavingsShowRequest{IncludeLifetime: true})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	if len(views.Lifetime.ByCurrency) != 1 || views.Lifetime.ByCurrency[0].SavingsBalanceMinor != 7500 {
		t.Fatalf("legacy replay should equal opening - withdrawal (7500), got %+v", views.Lifetime.ByCurrency)
	}

	listed, err := accounts.ListAccounts(ctx, false, mustParseTime(t, "2026-12-31T00:00:00Z"))
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if listed[0].Balance.BalanceMinor != views.Lifetime.ByCurrency[0].SavingsBalanceMinor {
		t.Fatalf("account balance %d and legacy savings balance disagree", listed[0].Balance.BalanceMinor)
	}
}

func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}
	return parsed
}
