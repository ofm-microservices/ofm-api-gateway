package migration

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const legacySessionPrefix = "migration:registration:legacy:"
const legacyOrderPrefix = "migration:order:legacy:"
const legacyGigPrefix = "migration:gig:legacy:"
const legacyPrincipalPrefix = "migration:principal:legacy:"

type redisSessionAffinity struct {
	client *redis.Client
	ttl    time.Duration
}

type redisOrderAffinity struct {
	client *redis.Client
	ttl    time.Duration
}

type redisGigAffinity struct {
	client *redis.Client
	ttl    time.Duration
}

type redisPrincipalAffinity struct {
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

func (s *redisSessionAffinity) SetLegacySession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return ErrEmptySessionID
	}
	return s.client.Set(ctx, legacySessionPrefix+sessionID, "legacy", s.ttl).Err()
}

func (s *redisSessionAffinity) IsLegacySession(ctx context.Context, sessionID string) (bool, error) {
	if strings.TrimSpace(sessionID) == "" {
		return false, ErrEmptySessionID
	}
	value, err := s.client.Exists(ctx, legacySessionPrefix+sessionID).Result()
	return value == 1, err
}

// SetLegacy marks an order as owned by the monolith for the configured TTL.
func (s *redisOrderAffinity) SetLegacyOrder(ctx context.Context, orderID string) error {
	if strings.TrimSpace(orderID) == "" {
		return ErrEmptyOrderID
	}
	return s.client.Set(ctx, legacyOrderPrefix+orderID, "legacy", s.ttl).Err()
}

// IsLegacy reports whether an order has been routed to the monolith.
func (s *redisOrderAffinity) IsLegacyOrder(ctx context.Context, orderID string) (bool, error) {
	if strings.TrimSpace(orderID) == "" {
		return false, ErrEmptyOrderID
	}
	value, err := s.client.Exists(ctx, legacyOrderPrefix+orderID).Result()
	return value == 1, err
}

// SetLegacyGig marks a gig as monolith-owned for the configured affinity TTL.
func (s *redisGigAffinity) SetLegacyGig(ctx context.Context, gigID string) error {
	if strings.TrimSpace(gigID) == "" {
		return ErrEmptyGigID
	}
	return s.client.Set(ctx, legacyGigPrefix+gigID, "legacy", s.ttl).Err()
}

// IsLegacyGig reports whether a gig has been pinned to the monolith.
func (s *redisGigAffinity) IsLegacyGig(ctx context.Context, gigID string) (bool, error) {
	if strings.TrimSpace(gigID) == "" {
		return false, ErrEmptyGigID
	}
	value, err := s.client.Exists(ctx, legacyGigPrefix+gigID).Result()
	return value == 1, err
}

func (s *redisPrincipalAffinity) SetLegacyPrincipal(ctx context.Context, principalID string) error {
	if strings.TrimSpace(principalID) == "" {
		return ErrEmptyPrincipalID
	}
	return s.client.Set(ctx, legacyPrincipalPrefix+principalID, "legacy", s.ttl).Err()
}

func (s *redisPrincipalAffinity) IsLegacyPrincipal(ctx context.Context, principalID string) (bool, error) {
	if strings.TrimSpace(principalID) == "" {
		return false, ErrEmptyPrincipalID
	}
	value, err := s.client.Exists(ctx, legacyPrincipalPrefix+principalID).Result()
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

// NewRedisGigAffinity constructs the Redis-backed gig owner store.
func NewRedisGigAffinity(client *redis.Client, ttl time.Duration) (GigAffinity, error) {
	if client == nil {
		return nil, ErrNilRedis
	}
	if ttl <= 0 {
		ttl = 20 * time.Minute
	}
	return &redisGigAffinity{client: client, ttl: ttl}, nil
}

// NewRedisPrincipalAffinity constructs the legacy ownership store used by
// authenticated requests after registration was completed by the monolith.
func NewRedisPrincipalAffinity(client *redis.Client, ttl time.Duration) (PrincipalAffinity, error) {
	if client == nil {
		return nil, ErrNilRedis
	}
	if ttl <= 0 {
		ttl = 20 * time.Minute
	}
	return &redisPrincipalAffinity{client: client, ttl: ttl}, nil
}

var _ OrderAffinity = (*redisOrderAffinity)(nil)
var _ SessionAffinity = (*redisSessionAffinity)(nil)
var _ GigAffinity = (*redisGigAffinity)(nil)
var _ PrincipalAffinity = (*redisPrincipalAffinity)(nil)
