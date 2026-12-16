package httpx

import (
	"strconv"

	"github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/gin-gonic/gin"
)

// HandlerFunc is an HTTP handler that returns its error instead of writing it.
// The error goes to the client through Error, like every other error. Only
// return one before writing anything to the response.
type HandlerFunc func(c *gin.Context) error

// Handle adapts a HandlerFunc into a gin.HandlerFunc that routes any returned
// error through Error.
func Handle(f HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := f(c); err != nil {
			Error(c, err)
		}
	}
}

// QueryInt returns the query parameter key as an int, or def if it's absent.
// A value that isn't a whole number is a validation error on that parameter.
func QueryInt(c *gin.Context, key string, def int) (int, error) {
	s := c.Query(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		var v apperr.ValidationError
		v.Add(key, "must be a whole number")
		return 0, v.Err()
	}
	return n, nil
}
