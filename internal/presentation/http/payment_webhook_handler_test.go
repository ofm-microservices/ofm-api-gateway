package http

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"api-gateway/config"
	"api-gateway/internal/migration"
	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	checkout "github.com/ofm-microservices/ofm-common/proto/paymentcheckout/v1"
	connect "github.com/ofm-microservices/ofm-common/proto/paymentconnect/v1"
	"github.com/stripe/stripe-go/v85/webhook"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type paymentWebhookCheckoutStub struct {
	checkout.PaymentCheckoutServiceClient
	err error
}

func (s paymentWebhookCheckoutStub) HandlePaymentWebhook(context.Context, *checkout.HandlePaymentWebhookRequest, ...grpc.CallOption) (*checkout.HandlePaymentWebhookResponse, error) {
	return nil, s.err
}

type paymentWebhookFallbackStub struct {
	calls      int
	statusCode int
	body       []byte
	path       string
	request    []byte
	headers    http.Header
}

func (s *paymentWebhookFallbackStub) Replay(_ context.Context, _ string, path string, request []byte, headers http.Header) (int, []byte, http.Header, error) {
	s.calls++
	s.path = path
	s.request = append([]byte(nil), request...)
	s.headers = headers.Clone()
	return s.statusCode, s.body, http.Header{}, nil
}

type paymentWebhookConnectStub struct {
	connect.PaymentOnboardingServiceClient
	err error
}

func (s paymentWebhookConnectStub) HandleConnectWebhook(context.Context, *connect.HandleConnectWebhookRequest, ...grpc.CallOption) (*connect.HandleConnectWebhookResponse, error) {
	return nil, s.err
}

func TestPaymentWebhookFallsBackOnInjectedPaymentServiceError(t *testing.T) {
	fallback := &paymentWebhookFallbackStub{statusCode: fiber.StatusAccepted}
	logger, err := logging.New("payment-webhook-test", "test", "error")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/v1/fake-stripe/webhooks/payment", paymentWebhookHandler(
		paymentWebhookCheckoutStub{err: status.Error(codes.Unavailable, "OFM_SYNTHETIC_FAULT: direct: mixed")},
		fallback,
		logger,
	))

	req, err := http.NewRequest(http.MethodPost, "/v1/fake-stripe/webhooks/payment", strings.NewReader(`{"order_id":"order-1","payment_intent_id":"intent-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != fiber.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusAccepted)
	}
	if fallback.calls != 1 {
		t.Fatalf("fallback calls = %d, want 1", fallback.calls)
	}
	if fallback.path != "/api/v2/internal/fake-stripe/payment-webhook" {
		t.Fatalf("fallback path = %q, want the versioned monolith route", fallback.path)
	}
}

func TestPaymentWebhookDoesNotFallbackOnUnexpectedServiceError(t *testing.T) {
	fallback := &paymentWebhookFallbackStub{statusCode: fiber.StatusAccepted}
	logger, err := logging.New("payment-webhook-test", "test", "error")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/v1/fake-stripe/webhooks/payment", paymentWebhookHandler(
		paymentWebhookCheckoutStub{err: status.Error(codes.Internal, "payment database unavailable")},
		fallback,
		logger,
	))

	req, err := http.NewRequest(http.MethodPost, "/v1/fake-stripe/webhooks/payment", strings.NewReader(`{"order_id":"order-1","payment_intent_id":"intent-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != fiber.StatusBadGateway {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusBadGateway)
	}
	if fallback.calls != 0 {
		t.Fatalf("fallback calls = %d, want 0", fallback.calls)
	}
}

func TestFakeConnectWebhookFallsBackOnInjectedPaymentServiceError(t *testing.T) {
	const secret = "whsec_test"
	fallback := &paymentWebhookFallbackStub{statusCode: fiber.StatusAccepted}
	logger, err := logging.New("payment-webhook-test", "test", "error")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Post("/v1/fake-stripe/webhooks/connect", connectWebhookHandler(
		paymentWebhookConnectStub{err: status.Error(codes.Unavailable, "OFM_SYNTHETIC_FAULT: direct: mixed")},
		fallback,
		config.HTTPConfig{ConnectWebhookSecret: secret},
		logger,
	))

	req, err := http.NewRequest(http.MethodPost, "/v1/fake-stripe/webhooks/connect", strings.NewReader(`{"event_id":"evt-1","event_type":"account.updated","user_id":"user-1","stripe_account_id":"acct-1","details_submitted":true,"charges_enabled":true,"payouts_enabled":true}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != fiber.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.StatusCode, fiber.StatusAccepted)
	}
	if fallback.calls != 1 || fallback.path != "/api/v2/payment/freelancer/onboarding/webhook" {
		t.Fatalf("fallback calls/path = %d/%q, want 1/onboarding webhook", fallback.calls, fallback.path)
	}
	if err := webhook.ValidatePayloadIgnoringTolerance(fallback.request, fallback.headers.Get("Stripe-Signature"), secret); err != nil {
		t.Fatalf("fallback Stripe signature is invalid: %v", err)
	}
}

var _ migration.FallbackWriteClient = (*paymentWebhookFallbackStub)(nil)
