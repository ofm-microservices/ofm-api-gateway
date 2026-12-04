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
	if method == http.MethodPost && route == "/api/v2/orders/start" {
		// Starting an order during fallback depends on the monolith's CDC
		// projection of the selected gig's packages. Allow that projection to
		// catch up before returning an unavailable response to the client.
		return 18
	}
	if method != http.MethodGet && (strings.Contains(route, "/chat/") || strings.HasSuffix(route, "/attachments/complete")) {
		return 45
	}
	return 7
}

func (policy fallbackReplayRetryPolicy) recoveryTimeout(method, route string) time.Duration {
	if method == http.MethodPost && route == "/api/v2/orders/start" {
		return 45 * time.Second
	}
	if policy.maxAttempts(method, route) > 7 {
		return 90 * time.Second
	}
	return 20 * time.Second
}

func (fallbackReplayRetryPolicy) shouldRetrySticky(method string, status int, err error) bool {
	return method != http.MethodGet && (err != nil || status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout)
}
