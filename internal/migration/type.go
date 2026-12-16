package migration

import "context"

// SessionAffinity stores the upstream owner of a registration session.
type SessionAffinity interface {
	SetLegacySession(ctx context.Context, sessionID string) error
	IsLegacySession(ctx context.Context, sessionID string) (bool, error)
}

// OrderAffinity records which system owns an order after a successful fallback,
// so every later step in that order's workflow reaches the same state store.
type OrderAffinity interface {
	SetLegacyOrder(ctx context.Context, orderID string) error
	IsLegacyOrder(ctx context.Context, orderID string) (bool, error)
}

// GigAffinity records which system owns a gig after fallback so subsequent
// draft commands continue against the same write model.
type GigAffinity interface {
	SetLegacyGig(ctx context.Context, gigID string) error
	IsLegacyGig(ctx context.Context, gigID string) (bool, error)
}

// PrincipalAffinity stores the system that owns an authenticated user's data.
// It keeps users created by the monolith on the same migration path for later
// requests instead of sending their legacy identity to microservices.
type PrincipalAffinity interface {
	SetLegacyPrincipal(ctx context.Context, principalID string) error
	IsLegacyPrincipal(ctx context.Context, principalID string) (bool, error)
}
