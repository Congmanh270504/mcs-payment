package idempotency

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

// The time cache hold our completed responses - 1h
const cacheTTL = time.Hour

type cacheResponse struct {
	Fingerprint []byte `json:"fingerprint"`
	Status      int    `json:"status"`
	Body        []byte `json:"body"`
}

func cacheKey(key Key) string {
	return "idempotency:" + key.Scope + ":" + key.Value
}

func (s *Store) cached(ctx context.Context, key Key) (Response, error) {
	if s.cache == nil {
		return Response{}, nil
	}
	data, err := s.cache.Get(ctx, cacheKey(key)).Bytes()
	if err != nil {
		if !errors.Is(err, redis.Nil) {
			slog.WarnContext(ctx, "idempotency is unavailable, using postges", "err", err)
		}
		return Response{}, nil
	}
	var c cacheResponse
	if err := json.Unmarshal(data, &c); err != nil {
		slog.WarnContext(ctx, "idempotency cache: bad entry", "key", cacheKey(key), "err", err)
		return Response{}, nil
	}
	if !bytes.Equal(c.Fingerprint, key.Fingerprint) {
		return Response{}, nil
	}
	return Response{
		Status:   c.Status,
		Body:     c.Body,
		Replayed: true,
	}, nil
}

// remember stores a completed response in Redis. If that fails, we only lose
// the fast path, so the error is logged, never returned.
func (s *Store) remember(ctx context.Context, key Key, resp Response) {
	if s.cache == nil {
		return
	}
	data, err := json.Marshal(cacheResponse{
		Fingerprint: key.Fingerprint,
		Status:      resp.Status,
		Body:        resp.Body,
	})
	if err == nil {
		err = s.cache.Set(ctx, cacheKey(key), data, cacheTTL).Err()
	}
	if err != nil {
		slog.ErrorContext(ctx, "idempotency is unavailable, response cache", "err", err)
	}
}
