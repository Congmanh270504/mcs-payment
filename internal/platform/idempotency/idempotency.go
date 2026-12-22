// Package idempotency makes requests that move money safe to retry. Clients
// send a unique Idempotency-Key with each request. The first request with a
// key runs. A retry with the same key gets the first response back, byte for
// byte, instead of running again.
package idempotency

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/gin-gonic/gin"
)

const (
	KeyHeader      = "Idempotency-Key"
	ReplayedHeader = "Idempotent-Replayed"
)

// Errors for requests that can't run with the key they sent.
var (
	ErrKeyRequired = httpx.NewError(http.StatusBadRequest, "idempotency_key_required",
		"requests that move money need an Idempotency-Key header, of 1 to 255 characters")
	ErrKeyReused = httpx.NewError(http.StatusUnprocessableEntity, "idempotency_key_reused",
		"this Idempotency-Key was already used for a different request")
	ErrInProgress = httpx.NewError(http.StatusConflict, "request_in_progress",
		"a request with this Idempotency-Key is still in progress, retry later")
)

type Key struct {
	Scope       string
	Value       string
	Fingerprint []byte
}

func NewKey(c *gin.Context, scope string, req any) (Key, error) {
	val := c.GetHeader(KeyHeader)
	if val == "" {
		return Key{}, ErrKeyRequired
	}
	fp, err := Fingerprint(c.Request.Method, c.Request.URL.Path, req)
	if err != nil {
		return Key{}, err
	}
	return Key{
		Scope:       scope,
		Value:       val,
		Fingerprint: fp,
	}, nil
}

// Fingerprint hashes a request's method, path and canonical body with SHA-256.
// The canonical body is req, the decoded body, encoded again: spaces and the
// order of fields don't change it, but any value does.
func Fingerprint(method, path string, req any) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("fingerprint: %w", err)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s %s\n", method, path)
	h.Write(body)
	return h.Sum(nil), nil
}

type Response struct {
	Status   int
	Body     []byte
	Replayed bool
}

// JSON returns a response with v as its body, encoded as gin.JSON would
func JSON(status int, v any) (Response, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return Response{}, fmt.Errorf("encode response: %w", err)
	}
	return Response{ 
		Status:   status,
		Body:     append(body, '\n'),
		Replayed: false,
	}, nil
}

func (res Response) Write(c *gin.Context) {
	if res.Replayed {
		c.Header(ReplayedHeader, "true")
	}
	// Clear the Content-Type header since we are not using gin.JSON().
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Status(res.Status)
	c.Writer.Write(res.Body)
}
