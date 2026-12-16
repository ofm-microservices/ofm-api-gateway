package http

import (
	"net/http"
	"strings"
	"time"
)

// fallbackReplayRetryPolicy limits retries to responses that can be transient
// while the monolith catches up with a completed order projection.
type fallbackReplayRetryPolicy struct{}

func (fallbackReplayRetryPolicy) shouldRetry(method, route string, status int) bool {
	if method == http.MethodPost && strings.Contains(route, "/chat/attachments/complete") {
		switch status {
		case http.StatusNotFound, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			// Completion may race the chat-service CDC projection of the
			// attachment upload. Replaying the same command is idempotent.
			return true
		}
	}
	if (method == http.MethodPatch || method == http.MethodDelete) && strings.Contains(route, "/chat/messages/") {
		switch status {
		case http.StatusNotFound, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			// The monolith can temporarily lack the projected message or its
			// attachment mapping. These mutations are idempotent, so retrying
			// while CDC catches up is safe and avoids exposing projection lag.
			return true
		}
	}
	if status == http.StatusServiceUnavailable {
		return true
	}
	if method != http.MethodPost || status != http.StatusPreconditionFailed {
		return false
	}
	const prefix = "/api/v2/orders/"
	if !strings.HasPrefix(route, prefix) || !strings.HasSuffix(route, "/reviews") {
		return false
	}
	orderID := strings.TrimSuffix(strings.TrimPrefix(route, prefix), "/reviews")
	return orderID != "" && !strings.Contains(orderID, "/")
}

func (fallbackReplayRetryPolicy) maxAttempts(method, route string) int {
	if (method == http.MethodPatch || method == http.MethodDelete) && strings.Contains(route, "/chat/messages/") {
		// Chat message events can take several seconds to pass through CDC and
		// the migration bridge. Allow this idempotent mutation to wait within the
		// shared 15-second recovery deadline for the measured projection lag.
		return 40
	}
	if method == http.MethodPost && strings.Contains(route, "/chat/attachments/complete") {
		return 40
	}
	return 9
}

func (policy fallbackReplayRetryPolicy) recoveryTimeout(method, route string) time.Duration {
	// Helm configures the monolith HTTP client with a 15-second timeout. The
	// replay context must not expire earlier than that client timeout: under
	// mixed-fault load, valid monolith writes can take several seconds and still
	// complete successfully after the old two-second deadline.
	return 15 * time.Second
}

func (fallbackReplayRetryPolicy) backoff(attempt int) time.Duration {
	if attempt <= 1 {
		return 100 * time.Millisecond
	}
	return 250 * time.Millisecond
}

func (policy fallbackReplayRetryPolicy) shouldRetrySticky(method, route string, status int, err error) bool {
	if method == http.MethodGet {
		return false
	}
	if err != nil || status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout {
		return true
	}
	return policy.shouldRetry(method, route, status)
}

func (fallbackReplayRetryPolicy) shouldRetryRead(status int, err error) bool {
	return err != nil || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}
