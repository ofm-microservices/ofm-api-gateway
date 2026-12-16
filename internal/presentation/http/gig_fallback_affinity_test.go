package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestFallbackCreatedGigRemainsMonolithOwnedForMutations(t *testing.T) {
	affinity := &gigAffinityStub{owners: make(map[string]bool)}
	replay := &orderReplayStub{body: []byte(`{"gig_id":"legacy-gig-1"}`), statuses: []int{http.StatusAccepted, http.StatusAccepted}}
	primaryMutationCalls := 0
	app := fiber.New()
	app.Use(gigFallbackAffinityMiddleware(replay, &readFallbackStub{}, affinity, "", nil))
	app.Use(fallbackWriteMiddleware(replay))
	app.Post("/api/v2/gigs/drafts", func(*fiber.Ctx) error { return fiber.ErrServiceUnavailable })
	app.Patch("/api/v2/gigs/:gig_id/basic-info", func(*fiber.Ctx) error {
		primaryMutationCalls++
		return fiber.ErrNotFound
	})

	createResp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v2/gigs/drafts", strings.NewReader(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusAccepted {
		t.Fatalf("draft fallback status = %d, want 202", createResp.StatusCode)
	}
	if !affinity.owners["legacy-gig-1"] {
		t.Fatal("fallback-created gig was not pinned to monolith ownership")
	}

	mutationResp, err := app.Test(httptest.NewRequest(http.MethodPatch, "/api/v2/gigs/legacy-gig-1/basic-info", strings.NewReader(`{"title":"test"}`)))
	if err != nil {
		t.Fatal(err)
	}
	mutationResp.Body.Close()
	if mutationResp.StatusCode != http.StatusAccepted {
		t.Fatalf("sticky gig mutation status = %d, want 202", mutationResp.StatusCode)
	}
	if primaryMutationCalls != 0 {
		t.Fatalf("sticky mutation reached gig service %d times, want 0", primaryMutationCalls)
	}
	if len(replay.paths) != 2 || replay.paths[1] != "PATCH /api/v2/gigs/legacy-gig-1/basic-info" {
		t.Fatalf("fallback calls = %v, want draft creation and sticky mutation", replay.paths)
	}
}

type gigAffinityStub struct{ owners map[string]bool }

func (s *gigAffinityStub) SetLegacyGig(_ context.Context, gigID string) error {
	if s.owners == nil {
		s.owners = make(map[string]bool)
	}
	s.owners[gigID] = true
	return nil
}

func (s *gigAffinityStub) IsLegacyGig(_ context.Context, gigID string) (bool, error) {
	return s.owners[gigID], nil
}
