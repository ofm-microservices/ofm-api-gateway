package http

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"api-gateway/internal/migration"
	"github.com/gofiber/fiber/v2"
	commonjwt "github.com/ofm-microservices/ofm-common/pkg/jwt"
)

type fallbackReplayStub struct {
	called   bool
	calls    int
	statuses []int
}

type registrationReplayStub struct {
	status int
	body   []byte
	calls  int
}

type recoveryHeaderReplayStub struct{ headers http.Header }

type reviewProjectionReplayStub struct{ calls int }

type delayedChatContextReplayStub struct {
	calls         int
	failBefore    int
	failureStatus int
}

func (s *delayedChatContextReplayStub) Replay(context.Context, string, string, []byte, http.Header) (int, []byte, http.Header, error) {
	s.calls++
	if s.calls <= s.failBefore {
		status := s.failureStatus
		if status == 0 {
			status = http.StatusServiceUnavailable
		}
		return status, []byte(`chat message not found`), make(http.Header), nil
	}
	return http.StatusCreated, []byte(`{"message_id":"message-1"}`), make(http.Header), nil
}

func (s *reviewProjectionReplayStub) Replay(context.Context, string, string, []byte, http.Header) (int, []byte, http.Header, error) {
	s.calls++
	if s.calls == 1 {
		return http.StatusPreconditionFailed, []byte(`{"error":"order is not completed"}`), make(http.Header), nil
	}
	return http.StatusCreated, []byte(`{"review_id":"review-1"}`), make(http.Header), nil
}

func (s *recoveryHeaderReplayStub) Replay(_ context.Context, _, _ string, _ []byte, headers http.Header) (int, []byte, http.Header, error) {
	s.headers = headers.Clone()
	return http.StatusOK, []byte(`{"recovered":true}`), make(http.Header), nil
}

func (s *registrationReplayStub) Replay(_ context.Context, _, _ string, _ []byte, _ http.Header) (int, []byte, http.Header, error) {
	s.calls++
	return s.status, s.body, make(http.Header), nil
}

func (s *fallbackReplayStub) Replay(_ context.Context, method, path string, body []byte, headers http.Header) (int, []byte, http.Header, error) {
	s.called = true
	s.calls++
	if method != http.MethodPost || path != "/api/v2/test" || len(body) != 2 || headers.Get("X-Command-ID") == "" {
		return http.StatusInternalServerError, nil, nil, fiber.ErrInternalServerError
	}
	if len(s.statuses) >= s.calls {
		status := s.statuses[s.calls-1]
		return status, []byte(`{"retry":true}`), make(http.Header), nil
	}
	return http.StatusAccepted, []byte(`{"recovered":true}`), make(http.Header), nil
}

func TestFallbackWriteMiddlewareFallsBackOnReturnedFiveHundredError(t *testing.T) {
	stub := &fallbackReplayStub{}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Post("/api/v2/test", func(*fiber.Ctx) error {
		return fiber.NewError(http.StatusServiceUnavailable, "owner unavailable")
	})

	req, err := http.NewRequest(http.MethodPost, "/api/v2/test", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected fallback status %d, got %d", http.StatusAccepted, resp.StatusCode)
	}
	if !stub.called {
		t.Fatal("expected fallback replay to be called")
	}
}

func TestFallbackWriteMiddlewareRetriesTransientChatContextFailure(t *testing.T) {
	stub := &fallbackReplayStub{statuses: []int{http.StatusServiceUnavailable, http.StatusAccepted}}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Post("/api/v2/test", func(*fiber.Ctx) error {
		return fiber.NewError(http.StatusServiceUnavailable, "owner unavailable")
	})
	req, err := http.NewRequest(http.MethodPost, "/api/v2/test", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("fallback status = %d, want %d", resp.StatusCode, http.StatusAccepted)
	}
	if stub.calls != 2 {
		t.Fatalf("fallback replay calls = %d, want 2", stub.calls)
	}
}

func TestFallbackWriteMiddlewareRetriesReviewWhenMonolithProjectionIsBehind(t *testing.T) {
	stub := &reviewProjectionReplayStub{}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Post("/api/v2/orders/:order_id/reviews", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/reviews", strings.NewReader(`{"rating":5}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fallback status = %d, want %d after projection retry", resp.StatusCode, http.StatusCreated)
	}
	if stub.calls != 2 {
		t.Fatalf("fallback replay calls = %d, want 2", stub.calls)
	}
}

func TestFallbackWriteMiddlewareWaitsForDelayedChatProjection(t *testing.T) {
	stub := &delayedChatContextReplayStub{failBefore: 8}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Post("/api/v2/users/:username/orders/:order_id/chat/messages", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/users/buyer/orders/order-123/chat/messages", strings.NewReader(`{"text":"hello"}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fallback status = %d, want %d after chat projection retry", resp.StatusCode, http.StatusCreated)
	}
	if stub.calls != 9 {
		t.Fatalf("fallback replay calls = %d, want 9", stub.calls)
	}
}

func TestFallbackWriteMiddlewareRetriesChatMutationUntilMessageProjectionExists(t *testing.T) {
	stub := &delayedChatContextReplayStub{failBefore: 8, failureStatus: http.StatusNotFound}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Delete("/api/v2/users/:username/orders/:order_id/chat/messages/:message_id", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	path := "/api/v2/users/buyer/orders/order-123/chat/messages/message-123"
	resp, err := app.Test(httptest.NewRequest(http.MethodDelete, path, nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fallback status = %d, want %d after the message projection arrives", resp.StatusCode, http.StatusCreated)
	}
	if stub.calls != 9 {
		t.Fatalf("fallback replay calls = %d, want 9", stub.calls)
	}
}

func TestFallbackWriteMiddlewareRetriesChatMutationAfterTransientMonolithError(t *testing.T) {
	stub := &delayedChatContextReplayStub{failBefore: 2, failureStatus: http.StatusInternalServerError}
	app := fiber.New()
	app.Use(fallbackWriteMiddleware(stub))
	app.Patch("/api/v2/users/:username/orders/:order_id/chat/messages/:message_id", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	path := "/api/v2/users/buyer/orders/order-123/chat/messages/message-123"
	resp, err := app.Test(httptest.NewRequest(http.MethodPatch, path, strings.NewReader(`{"text":"edited"}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fallback status = %d, want success after transient monolith errors", resp.StatusCode)
	}
	if stub.calls != 3 {
		t.Fatalf("fallback replay calls = %d, want 3", stub.calls)
	}
}

func TestFallbackReplayRetryPolicyScopesPreconditionRetryToReviewCreation(t *testing.T) {
	policy := fallbackReplayRetryPolicy{}
	if !policy.shouldRetry(http.MethodPost, "/api/v2/orders/order-123/reviews", http.StatusPreconditionFailed) {
		t.Fatal("expected review precondition to be retried while the monolith projection catches up")
	}
	if policy.shouldRetry(http.MethodPost, "/api/v2/orders/order-123/accept", http.StatusPreconditionFailed) {
		t.Fatal("must not retry unrelated order preconditions")
	}
	if !policy.shouldRetry(http.MethodPost, "/api/v2/orders/order-123/reviews", http.StatusServiceUnavailable) {
		t.Fatal("expected the existing transient 503 retry behavior")
	}
}

func TestFallbackReplayRetryPolicyWaitsForGigPackageProjection(t *testing.T) {
	policy := fallbackReplayRetryPolicy{}
	route := "/api/v2/orders/start"
	if !policy.shouldRetrySticky(http.MethodPost, http.StatusServiceUnavailable, nil) {
		t.Fatal("expected order start to retry while the gig package projection catches up")
	}
	if got, want := policy.maxAttempts(http.MethodPost, route), 18; got != want {
		t.Fatalf("order start replay attempts = %d, want %d", got, want)
	}
	if got, want := policy.recoveryTimeout(http.MethodPost, route), 45*time.Second; got != want {
		t.Fatalf("order start recovery timeout = %s, want %s", got, want)
	}
	if policy.shouldRetrySticky(http.MethodPost, http.StatusBadRequest, nil) {
		t.Fatal("must not retry permanent order validation errors")
	}
}

func TestFallbackReplayRetryPolicyWaitsForChatMessageProjection(t *testing.T) {
	policy := fallbackReplayRetryPolicy{}
	path := "/api/v2/users/buyer/orders/order-123/chat/messages/message-123"
	if !policy.shouldRetry(http.MethodDelete, path, http.StatusNotFound) {
		t.Fatal("expected missing chat message projection to be retried")
	}
	if !policy.shouldRetry(http.MethodPatch, path, http.StatusNotFound) {
		t.Fatal("expected chat message edit to wait for its projection")
	}
	if policy.shouldRetry(http.MethodDelete, "/api/v2/orders/order-123", http.StatusNotFound) {
		t.Fatal("must not retry unrelated DELETE 404 responses")
	}
}

func TestFallbackReplayRetryPolicyRetriesTransientChatMutationErrors(t *testing.T) {
	policy := fallbackReplayRetryPolicy{}
	path := "/api/v2/users/buyer/orders/order-123/chat/messages/message-123"
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
			if !policy.shouldRetry(method, path, status) {
				t.Errorf("shouldRetry(%s, chat message, %d) = false; expected transient projection error retry", method, status)
			}
		}
	}
	if policy.shouldRetry(http.MethodPost, path, http.StatusInternalServerError) {
		t.Fatal("must not replay non-idempotent chat message creation after an ambiguous 500")
	}
	if policy.shouldRetry(http.MethodPatch, "/api/v2/orders/order-123/status", http.StatusInternalServerError) {
		t.Fatal("must not retry unrelated PATCH 500 responses")
	}
}

func TestFallbackReplayRetryPolicyWaitsForObservedChatProjectionDelay(t *testing.T) {
	policy := fallbackReplayRetryPolicy{}
	route := "/api/v2/users/buyer/orders/order-123/chat/messages/message-123"
	if got, want := policy.maxAttempts(http.MethodPatch, route), 45; got != want {
		t.Fatalf("chat mutation attempts = %d, want %d to cover observed CDC delay", got, want)
	}
	if got, want := policy.recoveryTimeout(http.MethodPatch, route), 90*time.Second; got != want {
		t.Fatalf("chat mutation recovery timeout = %s, want %s", got, want)
	}
}

func TestFallbackWriteMiddlewareLeavesRegistrationOwnerRoutingToItsHandler(t *testing.T) {
	for _, path := range []string{
		"/api/v2/auth/sign-up/verify-email",
		"/api/v2/auth/sign-up/complete",
	} {
		t.Run(path, func(t *testing.T) {
			stub := &fallbackReplayStub{}
			app := fiber.New()
			app.Use(fallbackWriteMiddleware(stub))
			app.Post(path, func(*fiber.Ctx) error {
				return fiber.ErrServiceUnavailable
			})

			resp, err := app.Test(httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"session_id":"session-1"}`)), -1)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if stub.called {
				t.Fatal("generic fallback replayed a registration command outside its session-owner decision")
			}
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
			}
		})
	}
}

func TestFallbackSignupRecordsLegacySessionOwner(t *testing.T) {
	affinity := &orderAffinityStub{owners: make(map[string]bool)}
	replay := &registrationReplayStub{status: http.StatusAccepted, body: []byte(`{"session_id":"legacy-session"}`)}
	app := fiber.New()
	app.Use(fallbackWriteMiddlewareWithAffinity(replay, nil, affinity))
	app.Post("/api/v2/auth/sign-up", func(*fiber.Ctx) error { return fiber.ErrServiceUnavailable })

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/auth/sign-up", strings.NewReader(`{}`)), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || replay.calls != 1 {
		t.Fatalf("fallback status/calls = %d/%d, want 202/1", resp.StatusCode, replay.calls)
	}
	if !affinity.owners["legacy-session"] {
		t.Fatal("accepted fallback signup session was not pinned to the monolith")
	}
}

func TestFallbackWriteMiddlewareReplaysRegistrationOnlyForLegacySession(t *testing.T) {
	affinity := &orderAffinityStub{owners: map[string]bool{"legacy-session": true}}
	replay := &registrationReplayStub{status: http.StatusAccepted, body: []byte(`{"verified":true}`)}
	app := fiber.New()
	app.Use(fallbackWriteMiddlewareWithAffinity(replay, nil, affinity))
	app.Post("/api/v2/auth/sign-up/verify-email", func(*fiber.Ctx) error { return fiber.ErrServiceUnavailable })
	body := `{"session_id":"legacy-session","client_id":"client-1","code":"123456"}`
	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/auth/sign-up/verify-email", strings.NewReader(body)), -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || replay.calls != 1 {
		t.Fatalf("legacy session fallback status/calls = %d/%d, want 202/1", resp.StatusCode, replay.calls)
	}
}

type orderAffinityStub struct{ owners map[string]bool }

func (s *orderAffinityStub) SetLegacy(_ context.Context, orderID string) error {
	if s.owners == nil {
		s.owners = make(map[string]bool)
	}
	s.owners[orderID] = true
	return nil
}

func (s *orderAffinityStub) IsLegacy(_ context.Context, orderID string) (bool, error) {
	return s.owners[orderID], nil
}

type orderReplayStub struct {
	paths    []string
	headers  []http.Header
	statuses []int
	body     []byte
}

func (s *orderReplayStub) Replay(_ context.Context, method, path string, _ []byte, headers http.Header) (int, []byte, http.Header, error) {
	s.paths = append(s.paths, method+" "+path)
	s.headers = append(s.headers, headers.Clone())
	status := http.StatusOK
	if len(s.statuses) > 0 {
		idx := len(s.paths) - 1
		if idx < len(s.statuses) {
			status = s.statuses[idx]
		} else {
			status = s.statuses[len(s.statuses)-1]
		}
	}
	body := s.body
	if body == nil {
		body = []byte(`{"owner":"monolith"}`)
	}
	return status, body, make(http.Header), nil
}

func TestFallbackOrderStartPinsReturnedOrderToMonolith(t *testing.T) {
	affinity := &orderAffinityStub{owners: make(map[string]bool)}
	replay := &orderReplayStub{body: []byte(`{"order_id":"legacy-order-1","status":"draft"}`)}
	read := &readFallbackStub{}
	primaryChatCalls := 0
	app := fiber.New()
	app.Use(orderFallbackAffinityMiddleware(replay, read, affinity, "", nil))
	app.Use(fallbackWriteMiddleware(replay))
	app.Post("/api/v2/orders/start", func(*fiber.Ctx) error { return fiber.ErrServiceUnavailable })
	app.Get("/api/v2/users/:username/orders/:order_id/chat", func(*fiber.Ctx) error {
		primaryChatCalls++
		return fiber.ErrNotFound
	})

	startResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/start", strings.NewReader(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	startResp.Body.Close()
	if startResp.StatusCode != http.StatusOK {
		t.Fatalf("order start fallback status = %d, want 200", startResp.StatusCode)
	}
	if !affinity.owners["legacy-order-1"] {
		t.Fatal("fallback-created order ID was not pinned to monolith ownership")
	}

	chatResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v2/users/buyer/orders/legacy-order-1/chat", nil))
	if err != nil {
		t.Fatal(err)
	}
	chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK || read.calls != 1 {
		t.Fatalf("sticky chat GET status/calls = %d/%d, want 200/1", chatResp.StatusCode, read.calls)
	}
	if primaryChatCalls != 0 {
		t.Fatalf("chat GET reached primary handler %d times, want 0", primaryChatCalls)
	}
}

func TestStickyOrderFallbackRetriesTransientAttachmentProjectionFailure(t *testing.T) {
	affinity := &orderAffinityStub{owners: map[string]bool{"order-123": true}}
	replay := &orderReplayStub{statuses: []int{http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusOK}}
	app := fiber.New()
	app.Use(orderFallbackAffinityMiddleware(replay, nil, affinity, "", nil))
	app.Post("/api/v2/orders/:order_id/attachments/complete", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/attachments/complete", strings.NewReader(`{"attachment_id":"file-1","file_key":"file-1"}`))
	req.Header.Set("X-Command-ID", "stable-command")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sticky fallback status = %d, want 200 after projection retry", resp.StatusCode)
	}
	if len(replay.paths) != 3 {
		t.Fatalf("sticky fallback attempts = %d, want 3", len(replay.paths))
	}
	for i, headers := range replay.headers {
		if got := headers.Get("X-Command-ID"); got != "stable-command" {
			t.Errorf("attempt %d command ID = %q, want stable-command", i+1, got)
		}
	}
}

func TestStickyOrderFallbackForwardsOnlyVerifiedAdminRole(t *testing.T) {
	for _, test := range []struct {
		name  string
		roles []string
		want  string
	}{
		{name: "admin", roles: []string{"buyer", "admin"}, want: "admin"},
		{name: "regular user", roles: []string{"buyer"}, want: "user"},
	} {
		t.Run(test.name, func(t *testing.T) {
			affinity := &orderAffinityStub{owners: map[string]bool{"order-123": true}}
			replay := &orderReplayStub{}
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error {
				c.Locals(jwtClaimsLocalKey, &commonjwt.Claims{Subject: "actor-1", Roles: test.roles})
				return c.Next()
			})
			app.Use(orderFallbackAffinityMiddleware(replay, nil, affinity, "", nil))
			app.Post("/api/v2/orders/:order_id/dispute/resolve", func(*fiber.Ctx) error {
				return fiber.ErrServiceUnavailable
			})

			resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/dispute/resolve", strings.NewReader(`{}`)))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("fallback status = %d, want 200", resp.StatusCode)
			}
			if len(replay.headers) != 1 || replay.headers[0].Get("X-Recovery-Role") != test.want {
				t.Fatalf("recovery role = %q, want %q", replay.headers[0].Get("X-Recovery-Role"), test.want)
			}
		})
	}
}

func TestStickyOrderReadMarksTrustedRecoveryIdentityAsReplay(t *testing.T) {
	affinity := &orderAffinityStub{owners: map[string]bool{"order-123": true}}
	read := &readFallbackStub{}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals(jwtClaimsLocalKey, &commonjwt.Claims{Subject: "buyer-1", Username: "buyer"})
		return c.Next()
	})
	app.Use(orderFallbackAffinityMiddleware(nil, read, affinity, "", nil))
	app.Get("/api/v2/orders/:order_id", func(*fiber.Ctx) error {
		return fiber.ErrNotFound
	})

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v2/orders/order-123", nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || read.calls != 1 {
		t.Fatalf("sticky read status/calls = %d/%d, want 200/1", resp.StatusCode, read.calls)
	}
	if got := read.headers.Get("X-Recovery-Replay"); got != "true" {
		t.Fatalf("X-Recovery-Replay = %q, want true for trusted recovery principal", got)
	}
	if got := read.headers.Get("Authorization"); got != "" {
		t.Fatalf("Authorization = %q, want omitted when forwarding trusted recovery identity", got)
	}
}

func TestGenericWriteFallbackForwardsVerifiedAdminRole(t *testing.T) {
	replay := &recoveryHeaderReplayStub{}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals(jwtClaimsLocalKey, &commonjwt.Claims{Subject: "admin-1", Roles: []string{"admin"}})
		return c.Next()
	})
	app.Use(fallbackWriteMiddleware(replay))
	app.Post("/api/v2/orders/:order_id/dispute/resolve", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/dispute/resolve", strings.NewReader(`{"decision":"release"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback status = %d, want 200", resp.StatusCode)
	}
	if got := replay.headers.Get("X-Recovery-Role"); got != "admin" {
		t.Fatalf("recovery role = %q, want admin", got)
	}
}

func TestStickyOrderFallbackDerivesAdminRoleFromVerifiedBearerClaims(t *testing.T) {
	signer, err := commonjwt.NewSigner(commonjwt.Config{Secret: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(commonjwt.Claims{Subject: "admin-1", Roles: []string{"admin"}})
	if err != nil {
		t.Fatal(err)
	}
	replay := &orderReplayStub{}
	app := fiber.New()
	app.Use(orderFallbackAffinityMiddleware(replay, nil, &orderAffinityStub{owners: map[string]bool{"order-123": true}}, "test-secret", nil))
	app.Post("/api/v2/orders/:order_id/dispute/resolve", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/dispute/resolve", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sticky fallback status = %d, want 200", resp.StatusCode)
	}
	if len(replay.headers) != 1 || replay.headers[0].Get("X-Recovery-Role") != "admin" {
		t.Fatalf("recovery role = %q, want admin", replay.headers[0].Get("X-Recovery-Role"))
	}
}

func TestOrderFallbackKeepsLaterOrderStepsOnMonolith(t *testing.T) {
	affinity := &orderAffinityStub{owners: make(map[string]bool)}
	replay := &orderReplayStub{}
	read := &readFallbackStub{}
	primaryCalls := 0
	app := fiber.New()
	app.Use(orderFallbackAffinityMiddleware(replay, read, affinity, "", nil))
	app.Use(fallbackWriteMiddleware(replay))
	app.Post("/api/v2/orders/:order_id/requirements", func(c *fiber.Ctx) error {
		primaryCalls++
		return fiber.NewError(http.StatusServiceUnavailable, "injected dependency failure")
	})
	app.Post("/api/v2/orders/:order_id/confirm", func(c *fiber.Ctx) error {
		primaryCalls++
		return fiber.NewError(http.StatusPreconditionFailed, "microservice lacks recovered requirements")
	})
	app.Get("/api/v2/orders/:order_id", func(c *fiber.Ctx) error {
		primaryCalls++
		return fiber.NewError(http.StatusServiceUnavailable, "order unavailable")
	})

	for _, path := range []string{
		"/api/v2/orders/order-123/requirements",
		"/api/v2/orders/order-123/confirm",
	} {
		resp, err := app.Test(httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s status = %d, want 200", path, resp.StatusCode)
		}
	}
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v2/orders/order-123", nil))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || read.calls != 1 {
		t.Fatalf("sticky GET status/calls = %d/%d, want 200/1", resp.StatusCode, read.calls)
	}
	if primaryCalls != 1 {
		t.Fatalf("primary handler calls = %d, want only first failed attempt", primaryCalls)
	}
	if len(replay.paths) != 2 {
		t.Fatalf("monolith calls = %d, want initial recovery and sticky confirm", len(replay.paths))
	}
	if got := fmt.Sprint(replay.paths); !strings.Contains(got, "/requirements") || !strings.Contains(got, "/confirm") {
		t.Fatalf("monolith did not receive both dependent steps: %s", got)
	}
}

func TestAcceptedOrderFallbackKeepsReviewOnMonolith(t *testing.T) {
	affinity := &orderAffinityStub{owners: make(map[string]bool)}
	replay := &orderReplayStub{}
	primaryReviewCalls := 0
	app := fiber.New()
	app.Use(orderFallbackAffinityMiddleware(replay, nil, affinity, "", nil))
	app.Use(fallbackWriteMiddleware(replay))
	app.Post("/api/v2/orders/:order_id/accept", func(*fiber.Ctx) error {
		return fiber.ErrServiceUnavailable
	})
	app.Post("/api/v2/orders/:order_id/reviews", func(*fiber.Ctx) error {
		primaryReviewCalls++
		return fiber.ErrPreconditionFailed
	})

	acceptResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/accept", strings.NewReader(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	acceptResp.Body.Close()
	if acceptResp.StatusCode != http.StatusOK {
		t.Fatalf("accept fallback status = %d, want 200", acceptResp.StatusCode)
	}

	reviewResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/orders/order-123/reviews", strings.NewReader(`{"rating":5}`)))
	if err != nil {
		t.Fatal(err)
	}
	reviewResp.Body.Close()
	if reviewResp.StatusCode != http.StatusOK {
		t.Fatalf("review fallback status = %d, want 200", reviewResp.StatusCode)
	}
	if primaryReviewCalls != 0 {
		t.Fatalf("review reached microservice %d times after monolith completed order; want 0", primaryReviewCalls)
	}
	if got := fmt.Sprint(replay.paths); !strings.Contains(got, "/accept") || !strings.Contains(got, "/reviews") {
		t.Fatalf("monolith did not receive both dependent operations: %s", got)
	}
}

func TestOrderIDFromPathIncludesUserScopedChatRoutes(t *testing.T) {
	for _, path := range []string{
		"/api/v2/orders/order-123/deliver",
		"/api/v2/users/buyer/orders/order-123/chat",
		"/api/v2/users/buyer/orders/order-123/chat/messages",
		"/api/v2/users/buyer/orders/order-123/chat/messages/message-123",
		"/api/v2/users/buyer/orders/order-123/chat/attachments/upload-url",
	} {
		if got := orderIDFromPath(path); got != "order-123" {
			t.Errorf("order route %q ID = %q, want order-123", path, got)
		}
	}
}

var _ migration.OrderAffinity = (*orderAffinityStub)(nil)
var _ migration.SessionAffinity = (*orderAffinityStub)(nil)
