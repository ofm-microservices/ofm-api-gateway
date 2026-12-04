package migration

import "context"

// SessionAffinity stores the upstream owner of a registration session.
type SessionAffinity interface {
	SetLegacy(ctx context.Context, sessionID string) error
	IsLegacy(ctx context.Context, sessionID string) (bool, error)
}

// OrderAffinity records which system owns an order after a successful fallback,
// so every later step in that order's workflow reaches the same state store.
type OrderAffinity interface {
	SetLegacy(ctx context.Context, orderID string) error
	IsLegacy(ctx context.Context, orderID string) (bool, error)
}
