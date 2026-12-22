package wallet

import (
	"net/http"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/Congmanh270504/mcs-payment/internal/platform/idempotency"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The API's JSON shapes. They're separate from the database models on
// purpose: those follow the schema, these are a contract with our clients.
type (
	walletResponse struct {
		ID        uuid.UUID  `json:"id"`
		OwnerID   *uuid.UUID `json:"owner_id"`
		Currency  string     `json:"currency"`
		CreatedAt time.Time  `json:"created_at"`
	}
	balanceResponse struct {
		WalletID uuid.UUID `json:"wallet_id"`
		Balance  Money     `json:"balance"`
	}
	depositResponse struct {
		TransactionID uuid.UUID `json:"transaction_id"`
		WalletID      uuid.UUID `json:"wallet_id"`
		Amount        Money     `json:"amount"`
		CreatedAt     time.Time `json:"created_at"`
	}
	transferResponse struct {
		TransactionID uuid.UUID `json:"transaction_id"`
		From          uuid.UUID `json:"from"`
		To            uuid.UUID `json:"to"`
		Amount        Money     `json:"amount"`
		CreatedAt     time.Time `json:"created_at"`
	}
	entryResponse struct {
		ID            int64     `json:"id"`
		TransactionID uuid.UUID `json:"transaction_id"`
		Direction     Direction `json:"direction"`
		Amount        Money     `json:"amount"`
		CreatedAt     time.Time `json:"created_at"`
	}
	entriesResponse struct {
		Entries    []entryResponse `json:"entries"`
		NextCursor string          `json:"next_cursor,omitempty"`
	}
)

func toWallet(a Account) walletResponse {
	return walletResponse{
		ID:        a.ID,
		OwnerID:   a.OwnerID,
		Currency:  a.Currency,
		CreatedAt: a.CreatedAt,
	}
}

type Handler struct {
	svc *Service
	key *idempotency.Store
}

// NewHandler returns a Handler that serves svc. Requests that move money run
// once per idempotency key, and keys keeps those.
func NewHandler(svc *Service, key *idempotency.Store) *Handler {
	return &Handler{svc: svc, key: key}
}

func caller(*http.Request) string {
	return "anonymous"
}

// idempotent runs a request that moves money once per idempotency key. req is
// the decoded request body, for the key's fingerprint. do runs inside the
// database transaction that completes the key, with a Service bound to it, so
// the money moves and the key completes together, or not at all.
func (h *Handler) idempotent(c *gin.Context, req any, do func(svc *Service) (idempotency.Response, error)) error {
	key, err := idempotency.NewKey(c, caller(c.Request), req)
	if err != nil {
		return err
	}
	resq, err := h.key.Run(c, key, func(tx pgx.Tx) (idempotency.Response, error) {
		return do(h.svc.WithTx(tx))
	})
	if err != nil {
		return err
	}
	resq.Write(c)
	return nil
}

func (h *Handler) Register(r gin.IRouter) {
	v1 := r.Group("/v1")
	v1.POST("/wallets", httpx.Handle(h.createWallet))
	v1.GET("/wallets/:id", httpx.Handle(h.getWallet))
	v1.GET("/wallets/:id/balance", httpx.Handle(h.getBalance))
	v1.POST("/wallets/:id/deposits", httpx.Handle(h.deposit))
	v1.GET("/wallets/:id/entries", httpx.Handle(h.listEntries))
	v1.POST("/transfers", httpx.Handle(h.transfer))
}

// walletID reads the wallet ID from the URL. An ID that isn't a UUID can't
// name a wallet, so it's a 404, just like an unknown one.
func walletID(c *gin.Context) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return uuid.Nil, ErrWalletNotFound
	}
	return id, nil
}

func (h *Handler) createWallet(c *gin.Context) error {
	var req struct {
		OwnerID  string `json:"owner_id"`
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(c, &req); err != nil {
		return err
	}
	acc, err := h.svc.CreateWallet(c.Request.Context(), req.OwnerID, req.Currency)
	if err != nil {
		return err
	}
	c.Header("location", "v1/wallets/"+acc.ID.String())
	c.JSON(http.StatusCreated, toWallet(acc))
	return nil
}

func (h *Handler) getWallet(c *gin.Context) error {
	id, err := walletID(c)
	if err != nil {
		return err
	}
	acc, err := h.svc.Wallet(c.Request.Context(), id)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, toWallet(acc))
	return nil
}

func (h *Handler) getBalance(c *gin.Context) error {
	id, err := walletID(c)
	if err != nil {
		return err
	}
	b, err := h.svc.Balance(c.Request.Context(), id)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, balanceResponse{
		WalletID: b.AccountID,
		Balance: Money{Amount: b.Balance,
			Currency: b.Currency,
		},
	})
	return nil
}

func (h *Handler) deposit(c *gin.Context) error {
	id, err := walletID(c)
	if err != nil {
		return err
	}

	var amount Money

	if err := httpx.DecodeJSON(c, &amount); err != nil {
		return err
	}

	return h.idempotent(c, amount, func(svc *Service) (idempotency.Response, error) {
		tx, err := svc.Deposit(c.Request.Context(), id, amount)
		if err != nil {
			return idempotency.Response{}, err
		}
		return idempotency.JSON(http.StatusCreated, depositResponse{
			TransactionID: tx.ID,
			WalletID:      id,
			Amount:        amount,
			CreatedAt:     tx.CreatedAt,
		})
	})
}

func (h *Handler) transfer(c *gin.Context) error {
	var req struct {
		From     string `json:"from"`
		To       string `json:"to"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(c, &req); err != nil {
		return err
	}

	return h.idempotent(c, req, func(svc *Service) (idempotency.Response, error) {
		amount := Money{Amount: req.Amount, Currency: req.Currency}
		tr, err := svc.Transfer(c.Request.Context(), req.From, req.To, amount)
		if err != nil {
			return idempotency.Response{}, err
		}
		return idempotency.JSON(http.StatusCreated, transferResponse{
			TransactionID: tr.TransactionID,
			From:          tr.From,
			To:            tr.To,
			Amount:        tr.Amount,
			CreatedAt:     tr.CreatedAt,
		})
	})
}

func (h *Handler) listEntries(c *gin.Context) error {
	id, err := walletID(c)
	if err != nil {
		return err
	}

	limit, err := httpx.QueryInt(c, "limit", DefaultPageSize)
	if err != nil {
		return err
	}
	page, err := h.svc.Entries(c.Request.Context(), id, c.Query("cursor"), limit)
	if err != nil {
		return err
	}
	resp := entriesResponse{
		Entries:    make([]entryResponse, len(page.Entries)),
		NextCursor: page.nextCursor,
	}
	for i, e := range page.Entries {
		resp.Entries[i] = entryResponse{
			ID:            e.ID,
			TransactionID: e.TransactionID,
			Direction:     e.Direction,
			Amount: Money{
				Amount:   e.Amount,
				Currency: e.Currency,
			},
			CreatedAt: e.CreatedAt,
		}
	}
	c.JSON(http.StatusOK, resp)
	return nil
}
