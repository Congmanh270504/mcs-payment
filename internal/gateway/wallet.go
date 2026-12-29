package gateway

import (
	"context"
	"net/http"
	"time"

	walletv1 "github.com/Congmanh270504/mcs-payment/gen/wallet/v1"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/Congmanh270504/mcs-payment/internal/platform/idempotency"
	"github.com/Congmanh270504/mcs-payment/internal/wallet/walletclient"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// The public JSON, as the wallet's REST API has always sent it.
type (
	money struct {
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}
	walletJSON struct {
		ID        string    `json:"id"`
		OwnerID   string    `json:"owner_id"`
		Currency  string    `json:"currency"`
		CreatedAt time.Time `json:"created_at"`
	}
	balanceJSON struct {
		WalletID string `json:"wallet_id"`
		Balance  money  `json:"balance"`
	}
	depositJSON struct {
		TransactionID string    `json:"transaction_id"`
		WalletID      string    `json:"wallet_id"`
		Amount        money     `json:"amount"`
		CreatedAt     time.Time `json:"created_at"`
	}
	transferJSON struct {
		TransactionID string    `json:"transaction_id"`
		From          string    `json:"from"`
		To            string    `json:"to"`
		Amount        money     `json:"amount"`
		CreatedAt     time.Time `json:"created_at"`
	}
)

func (m money) pb() *walletv1.Money {
	return &walletv1.Money{AmountMinor: m.Amount, Currency: m.Currency}
}

func toMoney(m *walletv1.Money) money {
	return money{Amount: m.GetAmountMinor(), Currency: m.GetCurrency()}
}

func toWallet(w *walletv1.Wallet) walletJSON {
	return walletJSON{ID: w.GetId(), OwnerID: w.GetOwnerId(), Currency: w.GetCurrency(),
		CreatedAt: w.GetCreateTime().AsTime()}
}

// walletAPI serves the wallet's routes over gRPC. It only translates.
type walletAPI struct {
	client *walletclient.Client
}

// rpc sends a handler's errors through FromRPC.
func rpc(fn func(*gin.Context) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := fn(c); err != nil {
			httpx.Error(c, FromRPC(err))
		}
	}
}

// asCaller sends the user's own token along, for the service to check again.
func asCaller(c *gin.Context) context.Context {
	return metadata.AppendToOutgoingContext(c.Request.Context(), "authorization", c.GetHeader("Authorization"))
}

func (a *walletAPI) create(c *gin.Context) error {
	var req struct {
		Currency string `json:"currency"`
	}
	if err := httpx.DecodeJSON(c, &req); err != nil {
		return err
	}
	resp, err := a.client.CreateWallet(asCaller(c), &walletv1.CreateWalletRequest{Currency: req.Currency})
	if err != nil {
		return err
	}
	wallet := toWallet(resp.GetWallet())
	c.Header("Location", "/v1/wallets/"+wallet.ID)
	c.JSON(http.StatusCreated, wallet)
	return nil
}

func (a *walletAPI) get(c *gin.Context) error {
	resp, err := a.client.GetWallet(asCaller(c), &walletv1.GetWalletRequest{WalletId: c.Param("id")})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, toWallet(resp.GetWallet()))
	return nil
}

func (a *walletAPI) balance(c *gin.Context) error {
	resp, err := a.client.GetBalance(asCaller(c), &walletv1.GetBalanceRequest{WalletId: c.Param("id")})
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, balanceJSON{
		WalletID: resp.GetWalletId(),
		Balance:  toMoney(resp.GetBalance()),
	})
	return nil
}

func (a *walletAPI) deposit(c *gin.Context) error {
	var amount money
	if err := httpx.DecodeJSON(c, &amount); err != nil {
		return err
	}
	var header metadata.MD
	resp, err := a.client.Deposit(asCaller(c), &walletv1.DepositRequest{
		IdempotencyKey: c.GetHeader(idempotency.KeyHeader),
		WalletId:       c.Param("id"),
		Amount:         amount.pb(),
	}, grpc.Header(&header))
	if err != nil {
		return err
	}
	replayed(c, header)
	c.JSON(http.StatusCreated, depositJSON{
		TransactionID: resp.GetTransactionId(),
		WalletID:      resp.GetWalletId(),
		Amount:        toMoney(resp.GetAmount()),
		CreatedAt:     resp.GetCreateTime().AsTime(),
	})
	return nil
}

func (a *walletAPI) transfer(c *gin.Context) error {
	var req struct {
		From     string `json:"from"`
		To       string `json:"to"`
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}

	if err := httpx.DecodeJSON(c, &req); err != nil {
		return err
	}

	var header metadata.MD
	resp, err := a.client.Transfer(asCaller(c), &walletv1.TransferRequest{
		IdempotencyKey: c.GetHeader(idempotency.KeyHeader),
		FromWalletId:   req.From,
		ToWalletId:     req.To,
		Amount:         money{req.Amount, req.Currency}.pb(),
	}, grpc.Header(&header))

	if err != nil {
		return err
	}

	replayed(c, header)
	
	c.JSON(http.StatusCreated, transferJSON{
		TransactionID: resp.GetTransactionId(),
		From:          resp.GetFromWalletId(),
		To:            resp.GetToWalletId(),
		Amount:        toMoney(resp.GetAmount()),
		CreatedAt:     resp.GetCreateTime().AsTime(),
	})
	return nil
}

// replayed copies the wallet's replay flag into Idempotent-Replayed.
func replayed(c *gin.Context, header metadata.MD) {
	if v := header.Get("idempotent-replayed"); len(v) > 0 {
		c.Header(idempotency.ReplayedHeader, v[0])
	}
}
