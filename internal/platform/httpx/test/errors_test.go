package httpx_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/gin-gonic/gin"
)

// errorResponse mirrors the JSON error body, the way a client would see it.
type errorResponse struct {
	Error struct {
		Code      string            `json:"code"`
		Message   string            `json:"message"`
		RequestID string            `json:"request_id"`
		Fields    map[string]string `json:"fields"`
	} `json:"error"`
}

func decodeError(t *testing.T, rr *httptest.ResponseRecorder) errorResponse {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body errorResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rr.Body, err)
	}
	return body
}

func TestError(t *testing.T) {
	invalid := &apperr.ValidationError{}
	invalid.Add("amount", "must be positive")
	broke := apperr.NewRule("insufficient_funds", "insufficient funds")

	tests := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
	}{
		{"not found", fmt.Errorf("account 42: %w", apperr.ErrNotFound), 404, "not_found", "account 42: not found"},
		{"wrong method", fmt.Errorf("%w || /v1/wallets", apperr.ErrWrongMethod), 405, "method_not_allowed", "wrong method || /v1/wallets"},
		{"unauthenticated", fmt.Errorf("%w: bad token", apperr.ErrUnauthenticated), 401, "unauthenticated", "unauthenticated: bad token"},
		{"conflict", fmt.Errorf("wallet exists: %w", apperr.ErrConflict), 409, "conflict", "wallet exists: conflict"},
		{"validation", invalid.Err(), 422, "invalid_input", "invalid input: amount"},
		{"rule", fmt.Errorf("wallet 42: %w", broke), 422, "insufficient_funds", "wallet 42: insufficient funds"},
		{"internal", errors.New("dial tcp 10.0.0.7:5432: refused"), 500, "internal", "internal server error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := gin.New()
			r.GET("/", func(c *gin.Context) {
				httpx.Error(c, tt.err)
			})
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))

			if rr.Code != tt.status {
				t.Errorf("status = %d, want %d", rr.Code, tt.status)
			}
			body := decodeError(t, rr)
			if body.Error.Code != tt.code || body.Error.Message != tt.message {
				t.Errorf("got %q %q, want %q %q", body.Error.Code, body.Error.Message, tt.code, tt.message)
			}
		})
	}
}

func TestWrongMethod(t *testing.T) {
	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.NoMethod(httpx.WrongMethod)
	r.GET("/v1/wallets", func(c *gin.Context) {})

	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, httptest.NewRequest("POST", "/v1/wallets", nil))

	if rr.Code != 405 {
		t.Errorf("status = %d, want 405", rr.Code)
	}
	body := decodeError(t, rr)
	if body.Error.Code != "method_not_allowed" || body.Error.Message != "wrong method || /v1/wallets" {
		t.Errorf("got %q %q, want %q %q", body.Error.Code, body.Error.Message, "method_not_allowed", "wrong method || /v1/wallets")
	}
}
