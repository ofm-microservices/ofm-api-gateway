package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"api-gateway/internal/migration"
	"github.com/gofiber/fiber/v2"
	commonjwt "github.com/ofm-microservices/ofm-common/pkg/jwt"
)

type readFallbackStub struct {
	calls    int
	path     string
	headers  http.Header
	statuses []int
}

func TestReadDependencyFailureDoesNotFallbackClientErrors(t *testing.T) {
	if readDependencyFailure(http.StatusUnauthorized, fiber.NewError(http.StatusUnauthorized, "unauthorized")) {
		t.Fatal("401 must not be treated as a dependency failure")
	}
	if readDependencyFailure(http.StatusPreconditionFailed, errors.New("business precondition failed")) {
		t.Fatal("a client response must not trigger the monolith fallback")
	}
	if !readDependencyFailure(http.StatusServiceUnavailable, fiber.NewError(http.StatusServiceUnavailable, "dependency unavailable")) {
		t.Fatal("503 must trigger the monolith fallback")
	}
	if !readDependencyFailure(http.StatusOK, errors.New("unmapped handler error")) {
		t.Fatal("an unmapped handler error must trigger fallback")
	}
}

func (s *readFallbackStub) Read(_ context.Context, path string, headers http.Header) (int, []byte, http.Header, error) {
	s.calls++
	s.path = path
	s.headers = headers.Clone()
	status := http.StatusOK
	if len(s.statuses) >= s.calls {
		status = s.statuses[s.calls-1]
	}
	return status, []byte(`{"source":"monolith"}`), make(http.Header), nil
}

var _ migration.FallbackReadClient = (*readFallbackStub)(nil)

func TestFallbackReadMiddlewareUsesMonolithAfterOnePrimaryAttempt(t *testing.T) {
	stub := &readFallbackStub{}
	primaryCalls := 0
	app := fiber.New()
	app.Use(fallbackReadMiddleware(stub))
	app.Get("/api/v2/search", func(c *fiber.Ctx) error {
		primaryCalls++
		return fiber.NewError(http.StatusServiceUnavailable, "search unavailable")
	})
	req, err := http.NewRequest(http.MethodGet, "/api/v2/search?query=test", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if stub.calls != 1 {
		t.Fatalf("expected one monolith call, got %d", stub.calls)
	}
	if primaryCalls != 1 {
		t.Fatalf("primary handler executed %d times, want one", primaryCalls)
	}
	if stub.path != "/api/v2/search?query=test" {
		t.Fatalf("unexpected fallback path %q", stub.path)
	}
}

func TestFallbackReadRetriesWhileMonolithProjectionCatchesUp(t *testing.T) {
	stub := &readFallbackStub{statuses: []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK}}
	app := fiber.New()
	app.Use(fallbackReadMiddleware(stub))
	app.Get("/api/v2/gigs/:gig_id/draft", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v2/gigs/gig-123/draft", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback read status = %d, want 200 after projection catch-up", resp.StatusCode)
	}
	if stub.calls != 3 {
		t.Fatalf("fallback reads = %d, want 3", stub.calls)
	}
}

func TestFallbackReadUsesValidatedRecoveryPrincipalWithoutForwardingBearer(t *testing.T) {
	stub := &readFallbackStub{}
	app := fiber.New()
	app.Use(fallbackReadMiddleware(stub))
	app.Get("/api/v2/auth/me", func(c *fiber.Ctx) error {
		c.Locals(jwtClaimsLocalKey, &commonjwt.Claims{Subject: "user-123", Username: "seller", Email: "seller@example.test"})
		c.Locals(jwtPrincipalLocalKey, "user-123")
		return fiber.NewError(http.StatusServiceUnavailable, "auth profile dependency unavailable")
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v2/auth/me", nil)
	req.Header.Set("Authorization", "Bearer original-access-token")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected fallback success, got %d", resp.StatusCode)
	}
	if got := stub.headers.Get("X-Recovery-Replay"); got != "true" {
		t.Errorf("recovery replay header = %q, want true", got)
	}
	if got := stub.headers.Get("X-Recovery-Principal-ID"); got != "user-123" {
		t.Errorf("recovery principal = %q, want user-123", got)
	}
	if got := stub.headers.Get("Authorization"); got != "" {
		t.Errorf("fallback must not forward the public bearer token; got %q", got)
	}
}
