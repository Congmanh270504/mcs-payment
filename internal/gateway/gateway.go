// Package gateway is the payments API's front door. It routes requests to
// our services, and holds no business rules: the services decide everything.
package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/authn"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/Congmanh270504/mcs-payment/internal/wallet/walletclient"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	// "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type Config struct {
	AuthURL   *url.URL
	Wallet    *walletclient.Client
	Verifier  *authn.Verifier
	Redis     *redis.Client // the rate limit bucket
	IPLimit   int           // request/minute from 1 address
	UserLimit int           // request/minute per user
	Origins   []string      // brower app allows to call us
	Logger    *slog.Logger
}

const (
	authTimeout   = 5 * time.Second
	walletTimeout = 3 * time.Second
)

// New returns the gateway's handler.
func New(cfg Config) http.Handler {
	byIP := NewLimiter(cfg.Redis, cfg.IPLimit, time.Minute).Middleware(clientIP)
	byUser := NewLimiter(cfg.Redis, cfg.UserLimit, time.Minute).Middleware(userID)
	// Public routes are limited per IP. Private ones need a token first.
	public := func(d time.Duration, h gin.HandlerFunc) []gin.HandlerFunc {
		return []gin.HandlerFunc{byIP, timeout(d), h}
	}
	private := func(d time.Duration, h gin.HandlerFunc) []gin.HandlerFunc {
		return []gin.HandlerFunc{cfg.Verifier.Require(), byUser, timeout(d), h}
	}

	// Observe goes first. We face the internet, so a client's trace context
	// is only linked, never continued: nobody outside decides what we sample.
	// edge := otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true })

	r := gin.New()
	r.Use(
		// httpx.Observe(edge),
		httpx.RequestID(),
		httpx.AccessLog(cfg.Logger),
		httpx.Recover(cfg.Logger),
		// secureHeaders,
		cors(cfg.Origins),
		limitBody(64<<10),
	)

	auth := newProxy(cfg.AuthURL)
	r.POST("/v1/auth/register", public(authTimeout, auth)...)
	r.POST("/v1/auth/login", public(authTimeout, auth)...)
	r.POST("/v1/auth/refresh", public(authTimeout, auth)...)
	// Gin không cho phép vừa đăng ký route tĩnh (/v1/auth/register) vừa đăng ký
	// wildcard (*path) trên cùng prefix và method, nên các route auth private
	// còn lại (vd: logout, me) cần đăng ký cụ thể hoặc tách middleware theo path.
	r.POST("/v1/auth/logout", private(authTimeout, auth)...)

	wallet := &walletAPI{client: cfg.Wallet}
	r.POST("/v1/wallets", private(walletTimeout, rpc(wallet.create))...)
	r.GET("/v1/wallets/:id", private(walletTimeout, rpc(wallet.get))...)
	r.GET("/v1/wallets/:id/balance", private(walletTimeout, rpc(wallet.balance))...)
	r.POST("/v1/wallets/:id/deposits", private(walletTimeout, rpc(wallet.deposit))...)
	r.POST("/v1/transfers", private(walletTimeout, rpc(wallet.transfer))...)
	// Statements are files, not messages: the wallet's REST API streams them.
	// r.GET("/v1/wallets/:id/statement.csv", private(reportTimeout, newProxy(cfg.WalletAPI))...)
	// // Quotes and conversions: only our users call them, so they stay REST.
	// r.Any("/v1/fx/*path", private(walletTimeout, newProxy(cfg.WalletAPI))...)

	// // Transfers are sagas now: the transfer service runs them.
	// transfers := newProxy(cfg.Transfers)
	// r.POST("/v1/transfers", private(transferTimeout, transfers)...)
	// r.GET("/v1/transfers/:id", private(transferTimeout, transfers)...)

	// // Webhook endpoints and their deliveries: the webhook service checks the rest.
	// r.Any("/v1/webhooks/*path", private(webhookTimeout, newProxy(cfg.Webhooks))...)

	r.HandleMethodNotAllowed = true
	r.NoMethod(httpx.WrongMethod)
	r.NoRoute(httpx.NotFound)

	return r
}

// timeout gives each request a deadline, which its context carries upstream.
func timeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// limitBody caps request bodies at n bytes, the proxied ones too.
func limitBody(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		c.Next()
	}
}
