package http

import (
	"context"
	"encoding/json"
	"strings"

	"api-gateway/internal/migration"
)

func registrationFallbackAllowed(path string, body []byte, affinity migration.SessionAffinity, ctx context.Context) bool {
	if path == "/api/v2/auth/sign-up" {
		return true
	}
	if path != "/api/v2/auth/sign-up/verify-email" && path != "/api/v2/auth/sign-up/complete" {
		return true
	}
	if affinity == nil {
		return false
	}
	var request struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(body, &request); err != nil || strings.TrimSpace(request.SessionID) == "" {
		return false
	}
	legacy, err := affinity.IsLegacySession(ctx, request.SessionID)
	return err == nil && legacy
}

func registrationSessionID(body []byte) string {
	var response struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return ""
	}
	return strings.TrimSpace(response.SessionID)
}

func fallbackOrderID(body []byte) string {
	var response struct {
		OrderID string `json:"order_id"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return ""
	}
	return strings.TrimSpace(response.OrderID)
}
