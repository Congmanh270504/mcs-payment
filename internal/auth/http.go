package auth

import (
	"net/http"
	"time"

	"github.com/Congmanh270504/mcs-payment/internal/platform/authn"
	"github.com/Congmanh270504/mcs-payment/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// The API's JSON shapes.
type (
	credentials struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	refreshRequest struct {
		RefreshToken string `json:"refresh_token"`
	}
	userResponse struct {
		ID        uuid.UUID `json:"id"`
		Email     string    `json:"email"`
		CreatedAt time.Time `json:"created_at"`
	}
	// tokenResponse has the shape of an OAuth 2.0 token response, which
	// client libraries already know how to read.
	tokenResponse struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"` // seconds
		RefreshToken string `json:"refresh_token"`
	}
)

func toUserResponse(u User) userResponse {
	return userResponse{
		ID:        u.ID,
		Email:     u.Email,
		CreatedAt: u.CreatedAt,
	}
}

type Handler struct {
	svc      *Service
	verifier *authn.Verifier
}

func NewHandler(svc *Service, verifier *authn.Verifier) *Handler {
	return &Handler{
		svc:      svc,
		verifier: verifier,
	}
}

func (h *Handler) Register(c gin.IRouter) {
	v1 := c.Group("/v1")
	v1.POST("/auth/register", h.registerUser)
	v1.POST("/auth/login", h.login)
	v1.POST("/auth/refresh", h.refresh)
	v1.POST("/auth/logout", h.logout)
	v1.GET("/auth/me", h.verifier.Require(), h.me)
}

// RegisterInternal adds the routes for our own services to r. The gateway
// never routes /internal/ to us.
func (h *Handler) RegisterInternal(r gin.IRouter) {
	r.GET("/internal/users/:id", h.user)
}

func (h *Handler) registerUser(c *gin.Context) {
	var req credentials
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}
	u, err := h.svc.Register(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.JSON(http.StatusCreated, toUserResponse(u))
}

func (h *Handler) login(c *gin.Context) {
	var req credentials
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}
	t, err := h.svc.Login(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	writeTokens(c, t)
}

func (h *Handler) refresh(c *gin.Context) {
	var req refreshRequest
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}
	t, err := h.svc.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	writeTokens(c, t)
}

func (h *Handler) logout(c *gin.Context) {
	var req refreshRequest
	if err := httpx.DecodeJSON(c, &req); err != nil {
		httpx.Error(c, err)
		return
	}
	if err := h.svc.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		httpx.Error(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// me returns the user the access token belongs to. Require guarantees there
// is one.
func (h *Handler) me(c *gin.Context) {
	id, _ := authn.UserID(c.Request.Context())
	u, err := h.svc.User(c.Request.Context(), id)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.JSON(http.StatusOK, toUserResponse(u))
}

// user returns any user, by ID, for services like notification that only
// know IDs.
func (h *Handler) user(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Error(c, ErrUserNotFound)
		return
	}
	u, err := h.svc.User(c.Request.Context(), id)
	if err != nil {
		httpx.Error(c, err)
		return
	}
	c.JSON(http.StatusOK, toUserResponse(u))
}

// writeTokens sends a pair of tokens. No browser or proxy may cache them.
func writeTokens(c *gin.Context, t Tokens) {
	c.Writer.Header().Set("Cache-Control", "no-store")
	c.JSON(http.StatusOK, tokenResponse{
		AccessToken:  t.Access,
		TokenType:    "Bearer",
		ExpiresIn:    int(t.ExpiresIn.Seconds()),
		RefreshToken: t.Refresh,
	})
}
