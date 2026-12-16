package http

import (
	"api-gateway/config"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"api-gateway/internal/migration"
	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
	checkout "github.com/ofm-microservices/ofm-common/proto/paymentcheckout/v1"
	connect "github.com/ofm-microservices/ofm-common/proto/paymentconnect/v1"
	"github.com/stripe/stripe-go/v85"
	"github.com/stripe/stripe-go/v85/webhook"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakePaymentWebhook struct {
	EventID          string `json:"event_id"`
	Provider         string `json:"provider"`
	EventType        string `json:"event_type"`
	SagaID           string `json:"saga_id"`
	PaymentIntentID  string `json:"payment_intent_id"`
	ProviderIntentID string `json:"provider_intent_id"`
	OrderID          string `json:"order_id"`
	Status           string `json:"status"`
	PayloadJSON      string `json:"payload_json"`
	OccurredAt       string `json:"occurred_at"`
}

func paymentWebhookHandler(client checkout.PaymentCheckoutServiceClient, fallback migration.FallbackWriteClient, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var event fakePaymentWebhook
		if err := json.Unmarshal(c.Body(), &event); err != nil || event.OrderID == "" || event.PaymentIntentID == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid fake payment webhook"})
		}
		if event.EventID == "" {
			event.EventID = "evt_fake_payment"
		}
		if event.Provider == "" {
			event.Provider = "fake-stripe"
		}
		_, err := client.HandlePaymentWebhook(c.UserContext(), &checkout.HandlePaymentWebhookRequest{
			EventId: event.EventID, Provider: event.Provider, EventType: event.EventType, SagaId: event.SagaID,
			PaymentIntentId: event.PaymentIntentID, ProviderIntentId: event.ProviderIntentID, OrderId: event.OrderID,
			Status: event.Status, PayloadJson: event.PayloadJSON, OccurredAt: event.OccurredAt,
		})
		if err == nil {
			return c.SendStatus(fiber.StatusAccepted)
		}
		fallbackEligible := status.Code(err) == codes.NotFound || metrics.IsSyntheticFault(err)
		if !fallbackEligible || fallback == nil {
			log.Error("payment webhook command failed", logging.String("order_id", event.OrderID), logging.Err(err))
			return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "payment webhook processing failed"})
		}
		started := time.Now()
		c.Locals(gatewayBackendLocalKey, "monolith")
		statusCode, body, headers, replayErr := fallback.Replay(c.UserContext(), http.MethodPost, "/api/v2/internal/fake-stripe/payment-webhook", c.Body(), http.Header{"Content-Type": []string{"application/json"}})
		if replayErr != nil {
			metrics.Global().ObserveMigrationFallback("/v1/fake-stripe/webhooks/payment", "write", "failed", time.Since(started))
			log.Error("legacy payment webhook fallback failed", logging.String("order_id", event.OrderID), logging.Err(replayErr))
			return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "legacy payment webhook fallback failed"})
		}
		if statusCode >= 200 && statusCode < 300 {
			c.Set("X-Fallback-Accepted", "true")
			metrics.Global().ObserveMigrationFallback("/v1/fake-stripe/webhooks/payment", "write", "accepted", time.Since(started))
		} else {
			metrics.Global().ObserveMigrationFallback("/v1/fake-stripe/webhooks/payment", "write", "failed", time.Since(started))
			log.Error("legacy payment webhook fallback returned non-success",
				logging.String("order_id", event.OrderID),
				logging.Int("fallback_status", statusCode),
				logging.String("fallback_body", string(body)),
			)
		}
		for key, values := range headers {
			for _, value := range values {
				c.Append(key, value)
			}
		}
		return c.Status(statusCode).Send(body)
	}
}

type fakeConnectWebhook struct {
	EventID          string `json:"event_id"`
	Provider         string `json:"provider"`
	EventType        string `json:"event_type"`
	UserID           string `json:"user_id"`
	StripeAccountID  string `json:"stripe_account_id"`
	DetailsSubmitted bool   `json:"details_submitted"`
	ChargesEnabled   bool   `json:"charges_enabled"`
	PayoutsEnabled   bool   `json:"payouts_enabled"`
	DisabledReason   string `json:"disabled_reason"`
	PayloadJSON      string `json:"payload_json"`
	OccurredAt       string `json:"occurred_at"`
}

func connectWebhookHandler(client connect.PaymentOnboardingServiceClient, fallback migration.FallbackWriteClient, cfg config.HTTPConfig, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var event fakeConnectWebhook
		if err := json.Unmarshal(c.Body(), &event); err != nil || event.StripeAccountID == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid fake connect webhook"})
		}
		if event.EventID == "" {
			event.EventID = "evt_fake_connect"
		}
		if event.Provider == "" {
			event.Provider = "fake-stripe"
		}
		_, err := client.HandleConnectWebhook(c.UserContext(), &connect.HandleConnectWebhookRequest{
			EventId: event.EventID, Provider: event.Provider, EventType: event.EventType, UserId: event.UserID,
			StripeAccountId: event.StripeAccountID, DetailsSubmitted: event.DetailsSubmitted,
			ChargesEnabled: event.ChargesEnabled, PayoutsEnabled: event.PayoutsEnabled,
			DisabledReason: event.DisabledReason, PayloadJson: event.PayloadJSON, OccurredAt: event.OccurredAt,
		})
		if err != nil {
			if fallback != nil && (status.Code(err) == codes.NotFound || metrics.IsSyntheticFault(err)) {
				eventType := strings.TrimSpace(event.EventType)
				if eventType == "" {
					eventType = "account.updated"
				}
				payload, payloadErr := json.Marshal(map[string]any{
					"id":          event.EventID,
					"type":        eventType,
					"created":     time.Now().Unix(),
					"api_version": stripe.APIVersion,
					"data": map[string]any{"object": map[string]any{
						"id": event.StripeAccountID, "object": "account",
						"details_submitted": event.DetailsSubmitted, "charges_enabled": event.ChargesEnabled,
						"payouts_enabled": event.PayoutsEnabled,
						"metadata":        map[string]string{"user_id": event.UserID},
						"requirements":    map[string]string{"disabled_reason": event.DisabledReason},
					}},
				})
				if payloadErr != nil {
					log.Error("fake connect webhook fallback payload failed", logging.String("stripe_account_id", event.StripeAccountID), logging.Err(payloadErr))
					return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "connect webhook fallback failed"})
				}
				signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: cfg.ConnectWebhookSecret})
				return replayLegacyWebhook(c, fallback, "/api/v2/payment/freelancer/onboarding/webhook", payload, signed.Header, log)
			}
			log.Error("connect webhook command failed", logging.String("stripe_account_id", event.StripeAccountID), logging.Err(err))
			if status.Code(err) == codes.NotFound {
				return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "connect account not found"})
			}
			return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "connect webhook processing failed"})
		}
		return c.SendStatus(fiber.StatusAccepted)
	}
}

func stripePaymentWebhookHandler(client checkout.PaymentCheckoutServiceClient, fallback migration.FallbackWriteClient, cfg config.HTTPConfig, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		event, err := webhook.ConstructEvent(c.Body(), c.Get("Stripe-Signature"), cfg.PaymentWebhookSecret)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).SendString("invalid webhook signature")
		}
		var pi stripe.PaymentIntent
		if event.Data == nil || json.Unmarshal(event.Data.Raw, &pi) != nil {
			return c.Status(fiber.StatusBadRequest).SendString("invalid webhook payload")
		}
		if !strings.HasPrefix(string(event.Type), "payment_intent.") {
			return c.SendStatus(fiber.StatusAccepted)
		}
		statusValue := "pending"
		switch event.Type {
		case "payment_intent.succeeded":
			statusValue = "captured"
		case "payment_intent.payment_failed", "payment_intent.canceled":
			statusValue = "failed"
		case "payment_intent.requires_action":
			statusValue = "requires_action"
		default:
			statusValue = string(pi.Status)
		}
		_, err = client.HandlePaymentWebhook(c.UserContext(), &checkout.HandlePaymentWebhookRequest{
			EventId: event.ID, Provider: "stripe", EventType: string(event.Type), PaymentIntentId: pi.ID,
			ProviderIntentId: pi.ID, OrderId: pi.Metadata["order_id"], SagaId: pi.Metadata["saga_id"], Status: statusValue,
			PayloadJson: string(c.Body()), OccurredAt: time.Unix(event.Created, 0).UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			if fallback != nil && (status.Code(err) == codes.NotFound || metrics.IsSyntheticFault(err)) {
				return replayLegacyWebhook(c, fallback, "/api/v2/payment/webhook", c.Body(), c.Get("Stripe-Signature"), log)
			}
			if status.Code(err) == codes.NotFound {
				return c.Status(fiber.StatusNotFound).SendString("payment intent not found")
			}
			log.Error("payment webhook command failed", logging.String("event_id", event.ID), logging.Err(err))
			return c.Status(fiber.StatusBadGateway).SendString("webhook failed")
		}
		return c.SendStatus(fiber.StatusAccepted)
	}
}

func stripeConnectWebhookHandler(client connect.PaymentOnboardingServiceClient, fallback migration.FallbackWriteClient, cfg config.HTTPConfig, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		event, err := webhook.ConstructEvent(c.Body(), c.Get("Stripe-Signature"), cfg.ConnectWebhookSecret)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).SendString("invalid webhook signature")
		}
		if event.Type != "account.updated" && event.Type != "account.application.deauthorized" {
			return c.SendStatus(fiber.StatusAccepted)
		}
		var acct stripe.Account
		if event.Data == nil || json.Unmarshal(event.Data.Raw, &acct) != nil {
			return c.Status(fiber.StatusBadRequest).SendString("invalid webhook payload")
		}
		accountID := event.Account
		if accountID == "" {
			accountID = acct.ID
		}
		disabled := ""
		if acct.Requirements != nil {
			disabled = string(acct.Requirements.DisabledReason)
		}
		_, err = client.HandleConnectWebhook(c.UserContext(), &connect.HandleConnectWebhookRequest{
			EventId: event.ID, Provider: "stripe", EventType: string(event.Type), UserId: acct.Metadata["user_id"], StripeAccountId: accountID,
			DetailsSubmitted: acct.DetailsSubmitted, ChargesEnabled: acct.ChargesEnabled, PayoutsEnabled: acct.PayoutsEnabled,
			DisabledReason: disabled, PayloadJson: string(c.Body()), OccurredAt: time.Unix(event.Created, 0).UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			if status.Code(err) == codes.NotFound && fallback != nil {
				return replayLegacyWebhook(c, fallback, "/api/v2/payment/freelancer/onboarding/webhook", c.Body(), c.Get("Stripe-Signature"), log)
			}
			if status.Code(err) == codes.NotFound {
				return c.Status(fiber.StatusNotFound).SendString("connect account not found")
			}
			log.Error("connect webhook command failed", logging.String("event_id", event.ID), logging.Err(err))
			return c.Status(fiber.StatusBadGateway).SendString("webhook failed")
		}
		return c.SendStatus(fiber.StatusAccepted)
	}
}

func replayLegacyWebhook(c *fiber.Ctx, fallback migration.FallbackWriteClient, path string, body []byte, signature string, log logging.Logger) error {
	started := time.Now()
	c.Locals(gatewayBackendLocalKey, "monolith")
	headers := http.Header{"Content-Type": []string{"application/json"}}
	if signature != "" {
		headers.Set("Stripe-Signature", signature)
	}
	statusCode, responseBody, responseHeaders, err := fallback.Replay(c.UserContext(), http.MethodPost, path, body, headers)
	if err != nil {
		metrics.Global().ObserveMigrationFallback(routePattern(c), "write", "failed", time.Since(started))
		log.Error("legacy payment webhook fallback failed", logging.String("path", path), logging.Err(err))
		return c.Status(fiber.StatusBadGateway).SendString("legacy webhook fallback failed")
	}
	for key, values := range responseHeaders {
		for _, value := range values {
			c.Append(key, value)
		}
	}
	if statusCode >= 200 && statusCode < 300 {
		c.Set("X-Fallback-Accepted", "true")
		metrics.Global().ObserveMigrationFallback(routePattern(c), "write", "accepted", time.Since(started))
	} else {
		metrics.Global().ObserveMigrationFallback(routePattern(c), "write", "failed", time.Since(started))
		log.Error("legacy payment webhook fallback returned non-success",
			logging.String("path", path),
			logging.Int("fallback_status", statusCode),
			logging.String("fallback_body", string(responseBody)),
		)
	}
	return c.Status(statusCode).Send(responseBody)
}

func connectBrowserCallback(state string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		message := "Stripe Connect onboarding returned. Account status is finalized by webhook."
		if state == "refresh_required" {
			message = "Create a new Stripe Connect onboarding link and retry."
		}
		return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": state, "message": message})
	}
}
