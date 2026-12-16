package http

import (
	"api-gateway/internal/migration"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	commonjwt "github.com/ofm-microservices/ofm-common/pkg/jwt"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
)

func orderFallbackAffinityMiddleware(write migration.FallbackWriteClient, read migration.FallbackReadClient, affinity migration.OrderAffinity, jwtSecret string, log logging.Logger, gigAffinities ...migration.GigAffinity) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Get("X-Recovery-Replay") == "true" || c.Get("X-Recovery-Loop-Guard") == "true" {
			return c.Next()
		}
		if c.Path() == "/api/v2/orders/start" && c.Method() == http.MethodPost && affinity != nil && len(gigAffinities) > 0 && gigAffinities[0] != nil {
			var request struct {
				GigID string `json:"gig_id"`
			}
			if json.Unmarshal(c.Body(), &request) == nil && strings.TrimSpace(request.GigID) != "" {
				ctx := context.WithoutCancel(c.UserContext())
				legacyGig, lookupErr := gigAffinities[0].IsLegacyGig(ctx, strings.TrimSpace(request.GigID))
				if lookupErr != nil {
					if log != nil {
						log.Error("order start gig affinity lookup failed", logging.String("gig_id", request.GigID), logging.Err(lookupErr))
					}
					return fiber.ErrInternalServerError
				}
				if legacyGig {
					if err := replayStickyMonolithRequest(c, strings.TrimSpace(request.GigID), write, read, jwtSecret, log); err != nil {
						return err
					}
					if c.GetRespHeader("X-Fallback-Accepted") == "true" {
						if orderID := fallbackOrderID(c.Response().Body()); orderID != "" {
							if err := affinity.SetLegacyOrder(ctx, orderID); err != nil {
								if log != nil {
									log.Error("monolith-created order affinity store failed", logging.String("order_id", orderID), logging.Err(err))
								}
								return fiber.ErrInternalServerError
							}
						}
					}
					return nil
				}
			}
		}
		orderID := orderIDFromPath(c.Path())
		ctx := context.WithoutCancel(c.UserContext())
		if orderID == "" {
			err := c.Next()
			if c.Path() == "/api/v2/orders/start" && affinity != nil && (c.GetRespHeader("X-Fallback-Accepted") == "true" || c.GetRespHeader("X-Read-Fallback") == "monolith") {
				if createdOrderID := fallbackOrderID(c.Response().Body()); createdOrderID != "" {
					if affinityErr := affinity.SetLegacyOrder(ctx, createdOrderID); affinityErr != nil && log != nil {
						log.Error("fallback-created order affinity store failed", logging.String("order_id", createdOrderID), logging.Err(affinityErr))
					}
				}
			}
			return err
		}
		if affinity == nil {
			return c.Next()
		}
		legacy, err := affinity.IsLegacyOrder(ctx, orderID)
		if err != nil {
			if log != nil {
				log.Error("order fallback affinity lookup failed", logging.String("order_id", orderID), logging.Err(err))
			}
			return c.Next()
		}
		if legacy {
			return replayStickyOrderRequest(c, orderID, write, read, jwtSecret, log)
		}

		err = c.Next()
		if c.GetRespHeader("X-Fallback-Accepted") == "true" || c.GetRespHeader("X-Read-Fallback") == "monolith" {
			if affinityErr := affinity.SetLegacyOrder(ctx, orderID); affinityErr != nil && log != nil {
				log.Error("order fallback affinity store failed", logging.String("order_id", orderID), logging.Err(affinityErr))
			}
		}
		return err
	}
}

func replayStickyOrderRequest(c *fiber.Ctx, orderID string, write migration.FallbackWriteClient, read migration.FallbackReadClient, jwtSecret string, log logging.Logger) error {
	return replayStickyMonolithRequest(c, orderID, write, read, jwtSecret, log)
}

func replayStickyMonolithRequest(c *fiber.Ctx, ownerID string, write migration.FallbackWriteClient, read migration.FallbackReadClient, jwtSecret string, log logging.Logger) error {
	started := time.Now()
	path := c.Path()
	if query := string(c.Request().URI().QueryString()); query != "" {
		path += "?" + query
	}
	headers := fallbackIdentityHeaders(c, jwtSecret)
	var status int
	var body []byte
	var responseHeaders http.Header
	var err error
	if c.Method() == http.MethodGet && read != nil {
		headers.Set("X-Read-Fallback-Attempt", "true")
		if headers.Get("X-Recovery-Principal-ID") != "" {
			// Monolith accepts the gateway's verified recovery identity only on
			// internal replay requests; do not make it revalidate the gateway JWT.
			headers.Set("X-Recovery-Replay", "true")
			headers.Del("Authorization")
		}
		retryPolicy := fallbackReplayRetryPolicy{}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.UserContext()), retryPolicy.recoveryTimeout(http.MethodGet, c.Path()))
		defer cancel()
		attempts := retryPolicy.maxAttempts(http.MethodGet, c.Path())
		for attempt := 1; attempt <= attempts; attempt++ {
			c.Locals(gatewayBackendLocalKey, "monolith")
			status, body, responseHeaders, err = read.Read(ctx, path, headers)
			if !retryPolicy.shouldRetryRead(status, err) || attempt == attempts {
				break
			}
			timer := time.NewTimer(retryPolicy.backoff(attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				attempt = attempts
			case <-timer.C:
			}
		}
	} else if isWriteMethod(c.Method()) && write != nil {
		commandID := c.Get("X-Command-ID")
		if commandID == "" {
			commandID = uuid.NewString()
		}
		headers.Set("X-Command-ID", commandID)
		headers.Set("X-Correlation-ID", firstNonEmpty(c.Get("X-Correlation-ID"), uuid.NewString()))
		headers.Set("X-Recovery-Replay", "true")
		if jwtSecret != "" {
			if principal := principalFromAuthorization(c.Get("Authorization"), jwtSecret); principal != "" {
				headers.Set("X-Recovery-Principal-ID", principal)
			}
		}
		if headers.Get("Idempotency-Key") == "" {
			headers.Set("Idempotency-Key", commandID)
		}
		retryPolicy := fallbackReplayRetryPolicy{}
		attempts := retryPolicy.maxAttempts(c.Method(), c.Path())
		timeout := retryPolicy.recoveryTimeout(c.Method(), c.Path())
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.UserContext()), timeout)
		defer cancel()
		for attempt := 1; attempt <= attempts; attempt++ {
			c.Locals(gatewayBackendLocalKey, "monolith")
			status, body, responseHeaders, err = write.Replay(ctx, c.Method(), c.OriginalURL(), append([]byte(nil), c.Body()...), headers)
			if !retryPolicy.shouldRetrySticky(c.Method(), c.Path(), status, err) || attempt == attempts {
				break
			}
			timer := time.NewTimer(retryPolicy.backoff(attempt))
			select {
			case <-ctx.Done():
				timer.Stop()
				attempt = attempts
			case <-timer.C:
			}
		}
	} else {
		return c.Next()
	}
	result := "accepted"
	if err != nil || status >= http.StatusBadRequest {
		result = "failed"
	}
	metrics.Global().ObserveMigrationFallback(routePattern(c), fallbackOperation(c.Method()), result, time.Since(started))
	if err != nil || status >= http.StatusInternalServerError {
		if log != nil {
			log.Error("sticky monolith fallback failed", logging.String("owner_id", ownerID), logging.String("path", path), logging.Int("fallback_status", status), logging.String("fallback_body", string(body)), logging.Err(err))
		}
		return fiber.ErrServiceUnavailable
	}
	for key, values := range responseHeaders {
		if key == "Content-Length" || key == "Transfer-Encoding" {
			continue
		}
		for _, value := range values {
			c.Set(key, value)
		}
	}
	c.Status(status)
	if status >= http.StatusOK && status < http.StatusBadRequest {
		c.Set("X-Fallback-Accepted", "true")
		c.Set("X-Migration-Owner", "monolith")
	}
	return c.Send(body)
}

func fallbackIdentityHeaders(c *fiber.Ctx, jwtSecrets ...string) http.Header {
	headers := make(http.Header)
	for _, key := range []string{"Authorization", "Content-Type", "Idempotency-Key", "X-Request-ID", "X-Correlation-ID", "X-Test-Run-ID", "X-Test-Scenario", "Traceparent"} {
		if value := c.Get(key); value != "" {
			headers.Set(key, value)
		}
	}
	claims, _ := c.Locals(jwtClaimsLocalKey).(*commonjwt.Claims)
	if claims == nil && len(jwtSecrets) > 0 {
		claims = claimsFromAuthorization(c.Get("Authorization"), jwtSecrets[0])
	}
	if claims != nil {
		principal := strings.TrimSpace(claims.Subject)
		if local, ok := c.Locals(jwtPrincipalLocalKey).(string); ok && strings.TrimSpace(local) != "" {
			principal = strings.TrimSpace(local)
		}
		if principal != "" {
			headers.Set("X-Recovery-Principal-ID", principal)
		}
		if claims.Username != "" {
			headers.Set("X-Recovery-Username", claims.Username)
		}
		if claims.Email != "" {
			headers.Set("X-Recovery-Email", claims.Email)
		}
		role := "user"
		for _, claimRole := range claims.Roles {
			if strings.EqualFold(strings.TrimSpace(claimRole), "admin") {
				role = "admin"
				break
			}
		}
		headers.Set("X-Recovery-Role", role)
	}
	return headers
}

func orderIDFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "api" || parts[1] != "v2" {
		return ""
	}
	orderIndex := -1
	switch {
	case parts[2] == "orders":
		orderIndex = 3
	case len(parts) >= 6 && parts[2] == "users" && parts[4] == "orders":
		orderIndex = 5
	}
	if orderIndex < 0 || len(parts) <= orderIndex {
		return ""
	}
	orderID := strings.TrimSpace(parts[orderIndex])
	if orderID == "" || orderID == "start" {
		return ""
	}
	return orderID
}

func fallbackOperation(method string) string {
	if method == http.MethodGet {
		return "read"
	}
	return "write"
}
