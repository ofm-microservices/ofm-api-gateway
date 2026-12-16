package migration

import "errors"

var (
	ErrEmptySessionID   = errors.New("registration session id is empty")
	ErrEmptyOrderID     = errors.New("order id is empty")
	ErrEmptyGigID       = errors.New("gig id is empty")
	ErrEmptyPrincipalID = errors.New("principal id is empty")
	ErrNilRedis         = errors.New("redis client is nil")
)
