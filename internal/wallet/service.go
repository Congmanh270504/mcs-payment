package wallet

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SettlementAccount names the system account that funds deposits: the money
// we hold at our bank, one account per currency.
const SettlementAccount = "settlement"

// MaxAmount caps a single deposit or Transfer, in minor units: a million dollars, or a
// million euros. It catches typos, and keeps sums far from overflowing.
const MaxAmount = 100_000_000

// ErrWalletNotFound is returned when there's no wallet with the given ID.
var ErrWalletNotFound = fmt.Errorf("wallet %w", apperr.ErrNotFound)

type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type Service struct {
	store *Store
	user  *uuid.UUID
}

func NewService(store *Store) *Service {
	return &Service{store: store}
}

// WithTx returns a Service that does all its work inside tx, the caller's
// database transaction. See Store.WithTx.
func (s *Service) WithTx(tx pgx.Tx) *Service {
	return &Service{store: s.store.WithTx(tx), user: s.user}
}

// As returns a Service that acts for a user: it only sees their wallets. The
// Service without a user sees everything, for our own code, like tests.
func (s *Service) As(user uuid.UUID) *Service {
	return &Service{store: s.store, user: &user}
}

// currencyCode matches the shape of an ISO 4217 code, like USD or EUR.
var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (s *Service) CreateWallet(ctx context.Context, ownerID string, currency string) (Account, error) {
	var v apperr.ValidationError
	owner, err := uuid.Parse(ownerID)
	if err != nil || owner == uuid.Nil {
		v.Add("owner_id", "must be a UUID")
	}
	if !currencyCode.MatchString(currency) {
		v.Add("currency", "must be a three-letter ISO 4217 code, like USD")
	}

	if err := v.Err(); err != nil {
		return Account{}, err
	}

	// only support a currency when we have a settlement account to fund it.
	_, err = s.store.SystemAccount(ctx, SettlementAccount, currency)
	if errors.Is(err, ErrAccountNotFound) {
		v.Add("currency", "unsupport currency")
		return Account{}, v.Err()
	}

	if err != nil {
		return Account{}, err
	}
	acc, err := s.store.CreateAccount(ctx, NewAccount{
		Kind:          KindWallet,
		OwnerID:       &owner,
		Name:          currency + "wallet",
		Currency:      currency,
		NormalBalance: Credit,
	})

	if errors.Is(err, ErrAccountExit) {
		return Account{}, fmt.Errorf("%w: owner already has a wallet in %s", apperr.ErrConflict, currency)
	}

	return acc, err

}

// return the wallet with the given id
func (s *Service) Wallet(ctx context.Context, id uuid.UUID) (Account, error) {
	acc, err := s.store.Account(ctx, id)
	if errors.Is(err, ErrAccountNotFound) || (err == nil && (!s.sees(acc))) {
		return Account{}, ErrWalletNotFound
	}
	return acc, err
}

func (s *Service) sees(acc Account) bool {
	// nil user sees everything
	if acc.Kind != KindWallet {
		return false
	}
	return s.user == nil || (acc.OwnerID != nil && *acc.OwnerID == *s.user)
}

func (s *Service) Balance(ctx context.Context, id uuid.UUID) (AccountBalance, error) {
	if _, err := s.Wallet(ctx, id); err != nil {
		return AccountBalance{}, err
	}
	return s.store.Balance(ctx, id)
}

func checkAmount(v *apperr.ValidationError, amount int64) {
	switch {
	case amount <= 0:
		v.Add("amount", "must be a positive number of minor units, like 1050 for 10.50")
	case amount > MaxAmount:
		v.Add("amount", fmt.Sprintf("must be at most %d", MaxAmount))
	}
}

func (s *Service) Deposit(ctx context.Context, walletID uuid.UUID, amount Money) (Transaction, error) {
	var v apperr.ValidationError

	checkAmount(&v, amount.Amount)
	// get the wallet
	w, err := s.Wallet(ctx, walletID)
	if err != nil {
		return Transaction{}, err
	}

	// The client must say which currency it means, so 500 can never quietly
	// become 500 yen in a dollar wallet.
	if amount.Currency != w.Currency {
		v.Add("currency", "must match the wallet's currency, "+w.Currency)
	}
	if err := v.Err(); err != nil {
		return Transaction{}, err
	}

	settlement, err := s.store.SystemAccount(ctx, SettlementAccount, w.Currency)
	if err != nil {
		return Transaction{}, fmt.Errorf("settlement account for %s: %v", w.Currency, err)
	}

	return s.store.PostTransaction(ctx, NewTransaction{
		Description: "deposit",
		Postings: []Posting{
			{AccountID: settlement.ID, Direction: Debit, Amount: amount.Amount, Currency: w.Currency},
			{
				AccountID: w.ID, Direction: Credit, Amount: amount.Amount, Currency: w.Currency,
			},
		},
	})
}

// A Transfer is the money move from user A to user B
type Transfer struct {
	TransactionID uuid.UUID
	From, To      uuid.UUID
	Amount        Money
	CreatedAt     time.Time
}

func (s *Service) Transfer(ctx context.Context, fromID, toID string, amount Money) (Transfer, error) {

	var v apperr.ValidationError
	checkAmount(&v, amount.Amount)
	fromWallet, err := s.walletField(ctx, &v, "from", fromID)
	if err != nil {
		return Transfer{}, err
	}
	// Money can go to anyone's wallet: look the receiver up without a user.
	toWallet, err := (&Service{store: s.store}).walletField(ctx, &v, "to", toID)
	if err != nil {
		return Transfer{}, err
	}

	if fromWallet.ID != uuid.Nil && toWallet.ID != uuid.Nil {
		switch {
		case fromWallet.ID == toWallet.ID:
			v.Add("to", "must be different wallet")
		case fromWallet.Currency != toWallet.Currency:
			v.Add("to", "must have the same currency as from wallet: "+fromWallet.Currency)
		case fromWallet.Currency != amount.Currency:
			v.Add("currency", "must match the wallet's currency, "+fromWallet.Currency)
		}

	}
	if err := v.Err(); err != nil {
		return Transfer{}, err
	}
	tx, err := s.store.Transfer(ctx, fromWallet.ID, toWallet.ID, amount.Amount, amount.Currency)
	if err != nil {
		return Transfer{}, err
	}
	return Transfer{
		TransactionID: tx.ID,
		From:          fromWallet.ID,
		To:            toWallet.ID,
		Amount:        amount,
		CreatedAt:     tx.CreatedAt,
	}, nil
}

// walletField loads the wallet that a request field names. A malformed or
// unknown ID is a problem with that field, recorded in v: only unexpected
// errors are returned.
func (s *Service) walletField(ctx context.Context, v *apperr.ValidationError, field, id string) (Account, error) {
	wid, err := uuid.Parse(id)
	if err != nil {
		v.Add(field, "must be a wallet ID")
		return Account{}, nil
	}
	w, err := s.Wallet(ctx, wid)
	if errors.Is(err, ErrWalletNotFound) {
		v.Add(field, "no such wallet")
		return Account{}, nil
	}
	return w, err
}

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

type EntryPage struct {
	Entries    []Entry
	nextCursor string
}

func (s *Service) Entries(ctx context.Context, walletID uuid.UUID, cursor string, limit int) (EntryPage, error) {
	var v apperr.ValidationError
	if limit < 1 || limit > MaxPageSize {
		v.Add("limit", fmt.Sprintf("must be between 1 and %d", MaxPageSize))
	}
	before, err := decodeCursor(cursor)
	if err != nil {
		v.Add("cursor", "invalid cursor")
	}

	if err := v.Err(); err != nil {
		return EntryPage{}, err
	}
	if _, err := s.Wallet(ctx, walletID); err != nil {
		return EntryPage{}, err
	}
	entries, err := s.store.Entries(ctx, walletID, before, int32(limit+1))
	if err != nil {
		return EntryPage{}, err
	}
	page := EntryPage{Entries: entries}

	if len(entries) > limit {
		page.Entries = entries[:limit] // remove the item at limit + 1 , return to client exactly limit item.
		page.nextCursor = encodeCursor(entries[limit-1].ID)
	}
	return page, nil
}

// A cursor is the ID of the last entry on the previous page, encoded so it's
// opaque: clients pass it back but never build one, so we can change what's
// inside without breaking them.
func encodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeCursor(cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil // the first page
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(string(b), 10, 64)
}
