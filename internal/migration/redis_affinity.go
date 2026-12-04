package migration

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const legacySessionPrefix = "migration:registration:legacy:"
const legacyOrderPrefix = "migration:order:legacy:"

type redisSessionAffinity struct {
	client *redis.Client
	ttl    time.Duration
}

type redisOrderAffinity struct {
	client *redis.Client
	ttl    time.Duration
}

// NewRedisSessionAffinity constructs the Redis-backed registration ownership
// store used to keep multi-step legacy fallback sessions sticky.
func NewRedisSessionAffinity(client *redis.Client, ttl time.Duration) (SessionAffinity, error) {
	if client == nil {
		return nil, ErrNilRedis
	}
	if ttl <= 0 {
		ttl = 20 * time.Minute
	}
	return &redisSessionAffinity{client: client, ttl: ttl}, nil
}

func (s *redisSessionAffinity) SetLegacy(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return ErrEmptySessionID
	}
	return s.client.Set(ctx, legacySessionPrefix+sessionID, "legacy", s.ttl).Err()
}

func (s *redisSessionAffinity) IsLegacy(ctx context.Context, sessionID string) (bool, error) {
	if strings.TrimSpace(sessionID) == "" {
		return false, ErrEmptySessionID
	}
	value, err := s.client.Exists(ctx, legacySessionPrefix+sessionID).Result()
	return value == 1, err
}

// SetLegacy marks an order as owned by the monolith for the configured TTL.
func (s *redisOrderAffinity) SetLegacy(ctx context.Context, orderID string) error {
	if strings.TrimSpace(orderID) == "" {
		return ErrEmptyOrderID
	}
	return s.client.Set(ctx, legacyOrderPrefix+orderID, "legacy", s.ttl).Err()
}

// IsLegacy reports whether an order has been routed to the monolith.
func (s *redisOrderAffinity) IsLegacy(ctx context.Context, orderID string) (bool, error) {
	if strings.TrimSpace(orderID) == "" {
		return false, ErrEmptyOrderID
	}
	value, err := s.client.Exists(ctx, legacyOrderPrefix+orderID).Result()
	return value == 1, err
}

// NewRedisOrderAffinity constructs the Redis-backed order ownership store.
func NewRedisOrderAffinity(client *redis.Client, ttl time.Duration) (OrderAffinity, error) {
	if client == nil {
		return nil, ErrNilRedis
	}
	if ttl <= 0 {
		ttl = 20 * time.Minute
	}
	return &redisOrderAffinity{client: client, ttl: ttl}, nil
}

var _ OrderAffinity = (*redisOrderAffinity)(nil)
