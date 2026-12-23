// Package authn checks who sent a request. The auth service issues access
// tokens: JWTs signed with its Ed25519 private key. Any service can verify
// them with the public key alone, without calling the auth service.
package authn

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/apperr"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	logging "github.com/Congmanh270504/mcs-payment/internal/platform/loggin"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	Issuer   = "payment-auth"
	Audience = "payment-api"
)

// Errors that a client sees, both 401
var (
	ErrMissingToken = fmt.Errorf("%w missing bearer token", apperr.ErrUnauthenticated)
	ErrInvalidToken = fmt.Errorf("%w invalid or expired access token", apperr.ErrUnauthenticated)
)

// KeyID names a public key: the start of its SHA-256. Tokens carry it in their
// header, so after a key rotation, a verifier knows which key signed them.
func KeyID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return base64.RawStdEncoding.EncodeToString(sum[:8])
}

// Verifier checks access tokens.
type Verifier struct {
	key    ed25519.PublicKey
	keyID  string
	parser *jwt.Parser
}

// NewVerifier returns a Verifier for tokens signed with key's private half.
func NewVerifier(key ed25519.PublicKey) *Verifier {
	return &Verifier{
		key:   key,
		keyID: KeyID(key),
		parser: jwt.NewParser(
			// Only EdDSA. The token's header names its algorithm, and a
			// verifier that believes it can be tricked into accepting none.
			jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
			jwt.WithIssuer(Issuer),
			jwt.WithAudience(Audience),
			jwt.WithExpirationRequired(),
			jwt.WithIssuedAt(),
			jwt.WithLeeway(30*time.Second), // clocks on different servers drift
		),
	}
}

// Verify checks token's signature and claims, and returns the ID of the user
// it was issued to. Any problem is an ErrInvalidToken, with the details.
func (v *Verifier) Verify(token string) (uuid.UUID, error) {
	var claims jwt.RegisteredClaims
	_, err := v.parser.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		if kid, _ := t.Header["kid"].(string); kid != v.keyID {
			return nil, fmt.Errorf("unknown key ID %q", kid)
		}
		return v.key, nil
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: subject %q is not a user ID", ErrInvalidToken, claims.Subject)
	}
	return id, nil
}

type userIDKey struct{}

// Require is middleware that only lets requests with a valid access token
// through, sent as Authorization: Bearer <token>. Handlers behind it get the
// caller's ID from UserID.
func (v *Verifier) Require() gin.HandlerFunc {
	return func(c *gin.Context) {
		scheme, token, _ := strings.Cut(c.GetHeader("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			c.Header("WWW-Authenticate", "Bearer")
			httpx.Error(c, ErrMissingToken)
			return
		}
		id, err := v.Verify(token)
		if err != nil {
			// The client only learns that the token is no good. The log says why.
			slog.InfoContext(c.Request.Context(), "access token refused", "err", err)
			c.Header("WWW-Authenticate", `Bearer error="invalid_token"`)
			httpx.Error(c, ErrInvalidToken)
			return
		}
		ctx := context.WithValue(c.Request.Context(), userIDKey{}, id)
		ctx = logging.With(ctx, slog.String("user_id", id.String()))
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// UserID returns the ID of the user who sent the request, as Require stored
// it in ctx.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDKey{}).(uuid.UUID)
	return id, ok
}
