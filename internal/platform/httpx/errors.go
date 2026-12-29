package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	apperr "github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/gin-gonic/gin"
)

// errorBody is the shape of every error response, from every service.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	RequestID string            `json:"request_id,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
}

// classify maps an error to an HTTP status and a stable error code. It's the
// only place that knows how our errors become HTTP. Clients should branch on
// the code, never on the message.
func classify(err error) (int, string) {
	var reqErr *requestError
	var valErr *apperr.ValidationError
	var ruleErr *apperr.RuleError
	switch {
	case errors.As(err, &reqErr):
		return reqErr.status, reqErr.code
	case errors.As(err, &valErr):
		return http.StatusUnprocessableEntity, "invalid_input"
	case errors.As(err, &ruleErr):
		return http.StatusUnprocessableEntity, ruleErr.Code
	case errors.Is(err, apperr.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, apperr.ErrWrongMethod):
		return http.StatusMethodNotAllowed, "method_not_allowed"
	case errors.Is(err, apperr.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, apperr.ErrUnauthenticated):
		return http.StatusUnauthorized, "unauthenticated"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

// Error sends err to the client as a JSON error response. Client errors show
// the error's message, so wrap them with words a client can read. Anything
// else is our fault: it gets logged, and the client sees a generic message.
func Error(c *gin.Context, err error) {
	ErrorWriter(c.Writer, c.Request, err)
	c.Abort()
}

// ErrorWriter writes err as a JSON error response to an http.ResponseWriter,
// for standard-library callbacks such as httputil.ReverseProxy.ErrorHandler.
func ErrorWriter(w http.ResponseWriter, r *http.Request, err error) {
	status, code := classify(err)
	d := errorDetail{Code: code, Message: err.Error()}
	if valErr, ok := errors.AsType[*apperr.ValidationError](err); ok {
		d.Fields = valErr.Fields
	}
	if status >= 500 {
		slog.ErrorContext(r.Context(), "request failed", "err", err)
		d.Message = "internal server error"
	}
	d.RequestID = RequestIDFrom(r.Context())
	body, _ := json.Marshal(errorBody{Error: d})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

func writeError(c *gin.Context, status int, d errorDetail) {
	d.RequestID = RequestIDFrom(c.Request.Context())
	// A struct of strings always encodes, so there's no error to handle.
	body, _ := json.Marshal(errorBody{Error: d})
	writeBody(c, status, body)
}

// NotFound answers requests that match no route with a JSON 404, instead of
// Gin's plain-text one.
func NotFound(c *gin.Context) {
	Error(c, fmt.Errorf("route %w", apperr.ErrNotFound))
}

// WrongMethod answers requests with an unsupported HTTP method on a matched
// route with a JSON 405, instead of Gin's plain-text one.
func WrongMethod(c *gin.Context) {
	Error(c, fmt.Errorf("%w || %s", apperr.ErrWrongMethod, c.Request.URL.Path))
}
