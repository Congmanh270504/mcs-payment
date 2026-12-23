package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/auth"
	"github.com/Congmanh270504/mcs-payment/internal/platform/authn"
	"github.com/Congmanh270504/mcs-payment/internal/platform/config"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	logging "github.com/Congmanh270504/mcs-payment/internal/platform/loggin"
	"github.com/Congmanh270504/mcs-payment/internal/platform/postgres"
	"github.com/gin-gonic/gin"
)

// version is stamped at build time: go build -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	cfg, err := loadConfig(config.New(os.LookupEnv))

	if err != nil {
		fmt.Fprintln(os.Stderr, "auth:", err)
		os.Exit(2)
	}

	logger := logging.New(os.Stdout, logging.Options{
		Service: "auth",
		Version: version,
		Level:   cfg.LogLevel,
		Format:  cfg.LogFormat,
	})

	slog.SetDefault(logger)
	logger.Info("starting", "env", cfg.Env, "log_level", cfg.LogLevel.String())

	pool, err := postgres.NewPool(context.Background(), cfg.DatabaseURL, int32(cfg.DBMaxConns))

	if err != nil {
		logger.Error("connect to postgres", "err", err)
		os.Exit(1)
	}
	logger.Info("connect to postgres", "max_conns", pool.Config().MaxConns)

	key, err := auth.ReadPrivateKey(cfg.PrivateKeyFile)
	if err != nil {
		logger.Error("read signing key", "err", err)
		os.Exit(1)
	}
	signer := auth.NewSigner(key, cfg.AccessTTL)
	logger.Info("signing key loaded", "kid", authn.KeyID(signer.PublicKey()))

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(
		httpx.RequestID(),
		httpx.AccessLog(logger),
		httpx.Recover(logger),
	)

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	})

	r.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			logger.WarnContext(ctx, "not ready: database unreachable", "err", err)
			c.JSON(http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		c.JSON(http.StatusOK, map[string]string{"status": "ready"})
	})

	// The auth API, and a JSON 404
	svc := auth.NewService(pool, signer, cfg.RefreshTTL)
	auth.NewHandler(svc, authn.NewVerifier(signer.PublicKey())).Register(r)

	r.HandleMethodNotAllowed = true
	r.NoMethod(httpx.WrongMethod)
	r.NoRoute(httpx.NotFound)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("auth service listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gracefully")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", "err", err)
	}
	
	logger.Info("server stopped")
	// close the pool connections last
	pool.Close()
	logger.Info("database pool closed")
}
