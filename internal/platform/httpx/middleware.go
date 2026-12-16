// Package httpx is the HTTP plumbing every service shares: middleware, JSON
// helpers, and one consistent way to turn errors into responses.
package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessLog logs one line per request when it completes: the method, path,
// status, duration and response size. Server errors are logged as errors.
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		size := max(c.Writer.Size(), 0)
		level := slog.LevelInfo
		if status >= 500 {
			level = slog.LevelError
		}
		logger.LogAttrs(c.Request.Context(), level, "request",
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
			slog.Int("status", status),
			slog.Duration("duration", time.Since(start)),
			slog.Int("bytes", size),
		)
	}
}

// Recover turns a panic in a handler into a 500 JSON error, and logs it with
// its stack trace.
func Recover(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v) // a deliberate abort: let net/http handle it
			}
			logger.ErrorContext(c.Request.Context(), "panic recovered",
				"panic", v,
				"stack", string(debug.Stack()),
			)
			writeError(c, http.StatusInternalServerError, errorDetail{
				Code:    "internal",
				Message: "internal server error",
			})
			c.Abort()
		}()
		c.Next()
	}
}
