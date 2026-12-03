package sqlite

import (
	"context"
	"errors"
	"testing"

	"boring-budget/internal/domain"
)

func TestSavingsRepoMovementAuditTrailAndSourceRefConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openAuditTriggerTestDB(t)
	defer db.Close()
	repo := NewSavingsRepo(db)

	account, err := repo.AddAccount(ctx, domain.SavingsAccountAddInput{Name: "Savings A", CurrencyCode: "EUR"})
	if err != nil {
		t.Fatalf("add account: %v", err)
	}
	if _, err := repo.AddAccount(ctx, domain.SavingsAccountAddInput{Name: "savings a", CurrencyCode: "EUR"}); !errors.Is(err, domain.ErrSavingsAccountNameConflict) {
		t.Fatalf("expected case-insensitive name conflict, got %v", err)
	}

	movement, err := repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:       account.ID,
		MovementType:    domain.SavingsMovementTypeDeposit,
		DepositOrigin:   domain.SavingsDepositOriginTransfer,
		AmountMinor:     10000,
		CurrencyCode:    "EUR",
		MovementDateUTC: "2026-02-01T00:00:00Z",
		SourceRef:       "bank:abc",
	})
	if err != nil {
		t.Fatalf("add movement: %v", err)
	}
	if _, err := repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:       account.ID,
		MovementType:    domain.SavingsMovementTypeWithdrawal,
		AmountMinor:     500,
		CurrencyCode:    "EUR",
		MovementDateUTC: "2026-02-02T00:00:00Z",
		SourceRef:       "bank:abc",
	}); !errors.Is(err, domain.ErrSavingsSourceRefConflict) {
		t.Fatalf("expected source_ref conflict, got %v", err)
	}

	movement.AmountMinor = 15000
	if _, err := repo.SaveMovement(ctx, movement); err != nil {
		t.Fatalf("save movement: %v", err)
	}
	deleted, err := repo.DeleteMovement(ctx, movement.ID)
	if err != nil {
		t.Fatalf("delete movement: %v", err)
	}
	if deleted.DeletedAtUTC == nil {
		t.Fatalf("expected soft-delete timestamp")
	}
	if _, err := repo.DeleteMovement(ctx, movement.ID); !errors.Is(err, domain.ErrSavingsMovementNotFound) {
		t.Fatalf("second delete should be not found, got %v", err)
	}

	// After soft delete the source_ref can be reused.
	if _, err := repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID:       account.ID,
		MovementType:    domain.SavingsMovementTypeDeposit,
		DepositOrigin:   domain.SavingsDepositOriginTransfer,
		AmountMinor:     10000,
		CurrencyCode:    "EUR",
		MovementDateUTC: "2026-02-01T00:00:00Z",
		SourceRef:       "bank:abc",
	}); err != nil {
		t.Fatalf("source_ref should be reusable after delete: %v", err)
	}

	rows, err := db.QueryContext(ctx, `SELECT action, payload_json FROM audit_events WHERE entity_type = 'savings_movement' AND entity_id = ? ORDER BY id`, movement.ID)
	if err != nil {
		t.Fatalf("query audit: %v", err)
	}
	defer rows.Close()
	actions := []string{}
	var updatePayload string
	for rows.Next() {
		var action, payload string
		if err := rows.Scan(&action, &payload); err != nil {
			t.Fatalf("scan audit: %v", err)
		}
		actions = append(actions, action)
		if action == "update" {
			updatePayload = payload
		}
	}
	if len(actions) != 3 || actions[0] != "create" || actions[1] != "update" || actions[2] != "delete" {
		t.Fatalf("unexpected audit actions %v", actions)
	}
	var oldAmount, newAmount int64
	if err := db.QueryRowContext(ctx, `SELECT json_extract(?, '$.old.amount_minor'), json_extract(?, '$.new.amount_minor')`, updatePayload, updatePayload).Scan(&oldAmount, &newAmount); err != nil {
		t.Fatalf("extract audit payload: %v", err)
	}
	if oldAmount != 10000 || newAmount != 15000 {
		t.Fatalf("audit should keep old and new values, got old=%d new=%d", oldAmount, newAmount)
	}
}

func TestSavingsRepoEntryFundingReplaceAndListEventsAdapter(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openAuditTriggerTestDB(t)
	defer db.Close()
	repo := NewSavingsRepo(db)
	entryRepo := NewEntryRepo(db)

	account, err := repo.AddAccount(ctx, domain.SavingsAccountAddInput{
		Name:                "Broker B",
		CurrencyCode:        "EUR",
		OpeningBalanceMinor: int64Ptr(50000),
		OpeningDate:         strPtrTest("2026-01-31"),
	})
	if err != nil {
		t.Fatalf("add account: %v", err)
	}
	entry, err := entryRepo.Add(ctx, domain.EntryAddInput{Type: domain.EntryTypeExpense, AmountMinor: 9000, CurrencyCode: "EUR", TransactionDateUTC: "2026-02-03T00:00:00Z"})
	if err != nil {
		t.Fatalf("add entry: %v", err)
	}
	if _, err := repo.SetEntryFunding(ctx, domain.EntrySavingsFundingSetInput{EntryID: entry.ID, AccountID: account.ID}); err != nil {
		t.Fatalf("set funding: %v", err)
	}
	if _, err := repo.SetEntryFunding(ctx, domain.EntrySavingsFundingSetInput{EntryID: entry.ID, AccountID: account.ID, AmountMinor: int64Ptr(4000)}); err != nil {
		t.Fatalf("replace funding: %v", err)
	}
	fundings, err := repo.ListEntryFundings(ctx)
	if err != nil {
		t.Fatalf("list fundings: %v", err)
	}
	if len(fundings) != 1 || fundings[entry.ID].AmountMinor == nil || *fundings[entry.ID].AmountMinor != 4000 {
		t.Fatalf("expected replaced funding of 4000, got %+v", fundings)
	}
	listed, err := entryRepo.List(ctx, domain.EntryListFilter{})
	if err != nil {
		t.Fatalf("list entries: %v", err)
	}
	if len(listed) != 1 || listed[0].FundedBySavings == nil || listed[0].FundedBySavings.AccountID != account.ID {
		t.Fatalf("entry list should carry funded_by_savings, got %+v", listed)
	}

	if _, err := repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID: account.ID, MovementType: domain.SavingsMovementTypeWithdrawal, AmountMinor: 4000, CurrencyCode: "EUR", MovementDateUTC: "2026-02-02T00:00:00Z",
	}); err != nil {
		t.Fatalf("add withdrawal: %v", err)
	}
	if _, err := repo.AddMovement(ctx, domain.SavingsMovementAddInput{
		AccountID: account.ID, MovementType: domain.SavingsMovementTypeValuation, AmountMinor: 47000, CurrencyCode: "EUR", MovementDateUTC: "2026-02-28T00:00:00Z",
	}); err != nil {
		t.Fatalf("add valuation: %v", err)
	}

	events, err := repo.ListEvents(ctx, domain.SavingsEventListFilter{})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected opening + withdrawal events (valuation excluded), got %+v", events)
	}
	if events[0].EventType != domain.SavingsEventTypeOpeningBalance || events[0].AmountMinor != 50000 {
		t.Fatalf("expected opening balance event first, got %+v", events[0])
	}
	if events[1].EventType != domain.SavingsEventTypeWithdrawal || events[1].AmountMinor != 4000 {
		t.Fatalf("expected withdrawal event, got %+v", events[1])
	}
}

func int64Ptr(value int64) *int64     { return &value }
func strPtrTest(value string) *string { return &value }

func TestSavingsRepoListEventsSkipsMovementsInsideOpening(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := openAuditTriggerTestDB(t)
	defer db.Close()
	repo := NewSavingsRepo(db)

	account, err := repo.AddAccount(ctx, domain.SavingsAccountAddInput{Name: "Savings A", CurrencyCode: "EUR"})
	if err != nil {
		t.Fatalf("add account: %v", err)
	}
	for _, m := range []domain.SavingsMovementAddInput{
		{AccountID: account.ID, MovementType: domain.SavingsMovementTypeDeposit, DepositOrigin: domain.SavingsDepositOriginTransfer, AmountMinor: 10000, CurrencyCode: "EUR", MovementDateUTC: "2026-01-10T00:00:00Z"},
		{AccountID: account.ID, MovementType: domain.SavingsMovementTypeDeposit, DepositOrigin: domain.SavingsDepositOriginTransfer, AmountMinor: 500, CurrencyCode: "EUR", MovementDateUTC: "2026-01-31T22:00:00Z"},
		{AccountID: account.ID, MovementType: domain.SavingsMovementTypeDeposit, DepositOrigin: domain.SavingsDepositOriginTransfer, AmountMinor: 700, CurrencyCode: "EUR", MovementDateUTC: "2026-02-01T00:00:00Z"},
	} {
		if _, err := repo.AddMovement(ctx, m); err != nil {
			t.Fatalf("add movement: %v", err)
		}
	}
	account.OpeningBalanceMinor = int64Ptr(10500)
	account.OpeningDate = strPtrTest("2026-01-31")
	if _, err := repo.SaveAccount(ctx, account); err != nil {
		t.Fatalf("save opening: %v", err)
	}

	events, err := repo.ListEvents(ctx, domain.SavingsEventListFilter{})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var total int64
	for _, event := range events {
		total += event.AmountMinor
	}
	if len(events) != 2 || total != 11200 {
		t.Fatalf("expected opening (10500) + Feb deposit (700) only, got %+v", events)
	}

	ranged, err := repo.ListEvents(ctx, domain.SavingsEventListFilter{DateFromUTC: "2026-02-01T00:00:00Z", DateToUTC: "2026-02-01T23:59:59.999999999Z"})
	if err != nil {
		t.Fatalf("list ranged events: %v", err)
	}
	if len(ranged) != 1 || ranged[0].AmountMinor != 700 {
		t.Fatalf("range filter should keep only the Feb deposit, got %+v", ranged)
	}
}
