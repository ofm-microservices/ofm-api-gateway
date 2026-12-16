package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"api-gateway/internal/migration"
	"github.com/gofiber/fiber/v2"
)

type principalAffinityStub struct{ owners map[string]bool }

func (s *principalAffinityStub) SetLegacyPrincipal(_ context.Context, principalID string) error {
	if s.owners == nil {
		s.owners = make(map[string]bool)
	}
	s.owners[principalID] = true
	return nil
}

func (s *principalAffinityStub) IsLegacyPrincipal(_ context.Context, principalID string) (bool, error) {
	return s.owners[principalID], nil
}

var _ migration.PrincipalAffinity = (*principalAffinityStub)(nil)

func TestLegacyRegistrationCompletionPinsSubsequentAuthenticatedRequests(t *testing.T) {
	sessions := &isolatedSessionAffinityStub{owners: map[string]bool{"legacy-session": true}}
	principals := &principalAffinityStub{}
	replay := &orderReplayStub{}
	primaryCalls := 0
	app := fiber.New()
	app.Use(principalFallbackAffinityMiddleware(replay, nil, principals, sessions, "secret", nil))
	app.Post("/api/v2/auth/sign-up/complete", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"user_id":      "91384672",
			"access_token": signedJWT("legacy-user", "secret"),
		})
	})
	app.Post("/api/v2/orders/start", func(*fiber.Ctx) error {
		primaryCalls++
		return fiber.ErrServiceUnavailable
	})

	complete, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/auth/sign-up/complete", strings.NewReader(`{"session_id":"legacy-session"}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	complete.Body.Close()
	if complete.StatusCode != fiber.StatusOK {
		t.Fatalf("completion status = %d, want 200", complete.StatusCode)
	}
	if !principals.owners["legacy-user"] {
		t.Fatal("legacy registration completion did not pin the access-token subject to monolith")
	}

	start := httptest.NewRequest(http.MethodPost, "/api/v2/orders/start", strings.NewReader(`{}`))
	start.Header.Set("Authorization", "Bearer "+signedJWT("legacy-user", "secret"))
	resp, err := app.Test(start, -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("sticky order start status = %d, want 200", resp.StatusCode)
	}
	if primaryCalls != 0 {
		t.Fatalf("legacy principal reached microservice handler %d times, want 0", primaryCalls)
	}
	if len(replay.paths) != 1 || replay.paths[0] != "POST /api/v2/orders/start" {
		t.Fatalf("monolith replay requests = %v, want order start", replay.paths)
	}
}

func TestMicroserviceRegistrationKeepsSubsequentRequestsOnPrimary(t *testing.T) {
	sessions := &isolatedSessionAffinityStub{owners: make(map[string]bool)}
	principals := &principalAffinityStub{}
	replay := &orderReplayStub{}
	primaryCalls := 0
	app := fiber.New()
	app.Use(principalFallbackAffinityMiddleware(replay, nil, principals, sessions, "secret", nil))
	app.Post("/api/v2/auth/sign-up/complete", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{"user_id": "microservice-user"})
	})
	app.Post("/api/v2/orders/start", func(c *fiber.Ctx) error {
		primaryCalls++
		return c.SendStatus(fiber.StatusCreated)
	})

	complete, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/auth/sign-up/complete", strings.NewReader(`{"session_id":"microservice-session"}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	complete.Body.Close()
	start := httptest.NewRequest(http.MethodPost, "/api/v2/orders/start", strings.NewReader(`{}`))
	start.Header.Set("Authorization", "Bearer "+signedJWT("microservice-user", "secret"))
	resp, err := app.Test(start, -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != fiber.StatusCreated {
		t.Fatalf("primary order start status = %d, want 201", resp.StatusCode)
	}
	if primaryCalls != 1 || len(replay.paths) != 0 {
		t.Fatalf("primary calls/replays = %d/%v, want 1/none", primaryCalls, replay.paths)
	}
	if principals.owners["microservice-user"] {
		t.Fatal("microservice-owned user was incorrectly pinned to monolith")
	}
}
