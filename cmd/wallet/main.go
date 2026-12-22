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

	"github.com/Congmanh270504/mcs-payment/internal/platform/config"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/Congmanh270504/mcs-payment/internal/platform/idempotency"
	logging "github.com/Congmanh270504/mcs-payment/internal/platform/loggin"
	"github.com/Congmanh270504/mcs-payment/internal/platform/postgres"
	"github.com/Congmanh270504/mcs-payment/internal/platform/redis"
	"github.com/Congmanh270504/mcs-payment/internal/wallet"
	"github.com/gin-gonic/gin"
)

// version is stamped at build time: go build -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	cfg, err := loadConfig(config.New(os.LookupEnv))

	if err != nil {
		fmt.Fprintln(os.Stderr, "wallet:", err)
		os.Exit(2)
	}

	logger := logging.New(os.Stdout, logging.Options{
		Service: "wallet",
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
	rdb, err := redis.NewRedis(cfg.RedisUrl)
	if err != nil {
		logger.Error("connect to redis", "err", err)
		os.Exit(1)
	}

	if err := rdb.Ping(context.Background()).Err(); err != nil {
		logger.Warn("redis unreachable, idempotency keys use postgres only", "err", err)
	} else {
		logger.Info("connected to redis")
	}
	
	logger.Info("connect to postgres", "max_conns", pool.Config().MaxConns)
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

	// The wallet API, and a JSON 404
	svc := wallet.NewService(wallet.NewStore(pool))
	key := idempotency.NewStore(pool, rdb)
	wallet.NewHandler(svc, key).Register(r)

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

	// forget key after 1 hour
	go key.Cleanup(ctx, time.Hour)

	go func() {
		logger.Info("wallet service listening", "addr", srv.Addr)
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
	rdb.Close()
	logger.Info("database and redis client closed")
}
