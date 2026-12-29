package gateway

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
)

// cors lets browser apps from origins call the API, and answers preflights.
func cors(origins []string) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Add("Vary", "Origin")
		origin := c.GetHeader("Origin")
		allowed := origin != "" && slices.Contains(origins, origin)
		if allowed {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After, "+
				"X-RateLimit-Limit, X-RateLimit-Remaining, Idempotent-Replayed")
		}
		if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
			if allowed {
				h.Set("Access-Control-Allow-Methods", "GET, POST")
				h.Set("Access-Control-Allow-Headers",
					"Authorization, Content-Type, Idempotency-Key, X-Request-ID")
				h.Set("Access-Control-Max-Age", "600") // the browser can skip preflights for ten minutes
			}
			// A preflight never reaches the routes, or Require.
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
