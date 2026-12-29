package wallet

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/Congmanh270504/mcs-payment/internal/platform/authn"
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

// caller returns the user who sent a request, as authn.Require stored it. If a
// route ever misses Require, it's uuid.Nil, who owns nothing: it fails closed.
func caller(ctx context.Context) uuid.UUID {
	user, _ := authn.UserID(ctx)
	return user
}

// as returns the Service acting for the user who sent r.
func (h *Handler) as(c *gin.Context) *Service {
	return h.svc.As(caller(c.Request.Context()))
}

// idempotent runs a request that moves money once per idempotency key. req is
// the decoded request body, for the key's fingerprint. do runs inside the
// database transaction that completes the key, with a Service bound to it, so
// the money moves and the key completes together, or not at all.
func (h *Handler) idempotent(c *gin.Context, req any, do func(svc *Service) (idempotency.Response, error)) {
	key, err := idempotency.NewKey(c, caller(c.Request.Context()).String(), req)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	resq, err := h.key.Run(c, key, func(tx pgx.Tx) (idempotency.Response, error) {
		return do(h.as(c).WithTx(tx))
	})
	if err != nil {
		httpx.Error(c, err)
		return
	}
	resq.Write(c)
}

func (h *Handler) Register(r gin.IRouter) {
	// v1 := r.Group("/v1")
	r.POST("/wallets", h.createWallet)
	r.GET("/wallets/:id", h.getWallet)
	r.GET("/wallets/:id/balance", h.getBalance)
	r.POST("/wallets/:id/deposits", h.deposit)
	r.GET("/wallets/:id/entries", h.listEntries)
	r.POST("/transfers", h.transfer)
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

func (h *Handler) createWallet(c *gin.Context) {
	var req struct {
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}
	acc, err := h.svc.CreateWallet(c.Request.Context(), caller(c.Request.Context()).String(), req.Currency)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.Header("location", "v1/wallets/"+acc.ID.String())
	c.JSON(http.StatusCreated, toWallet(acc))
}

func (h *Handler) getWallet(c *gin.Context) {
	id, err := walletID(c)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	acc, err := h.as(c).Wallet(c.Request.Context(), id)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.JSON(http.StatusOK, toWallet(acc))
}

func (h *Handler) getBalance(c *gin.Context) {
	id, err := walletID(c)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	b, err := h.as(c).Balance(c.Request.Context(), id)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.JSON(http.StatusOK, balanceResponse{
		WalletID: b.AccountID,
		Balance: Money{Amount: b.Balance,
			Currency: b.Currency,
		},
	})
}

func (h *Handler) deposit(c *gin.Context) {
	id, err := walletID(c)
	if err != nil {
		httpx.Error(c, err)
		return
	}

	var amount Money

	if err := httpx.DecodeJSON(c, &amount); err != nil {
		httpx.Error(c, err)
		return
	}

	h.idempotent(c, amount, func(svc *Service) (idempotency.Response, error) {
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

func (h *Handler) transfer(c *gin.Context) {
	var req struct {
		From     string `json:"from"`
		To       string `json:"to"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}

	h.idempotent(c, req, func(svc *Service) (idempotency.Response, error) {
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

func (h *Handler) listEntries(c *gin.Context) {
	id, err := walletID(c)
	if err != nil {
		httpx.Error(c, err)
		return
	}

	limitStr := c.DefaultQuery("limit", strconv.Itoa(DefaultPageSize))
	limit, err := strconv.Atoi(limitStr)
	if err != nil {
		var v apperr.ValidationError
		v.Add("limit", "must be a number")
		httpx.Error(c, v.Err())
		return
	}
	page, err := h.as(c).Entries(c.Request.Context(), id, c.Query("cursor"), limit)
	if err != nil {
		httpx.Error(c, err)
		return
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
}
