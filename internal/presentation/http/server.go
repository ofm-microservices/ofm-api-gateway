package http

import (
	"api-gateway/config"
	"api-gateway/internal/migration"
	"api-gateway/internal/presentation/faultinjection"
	"context"
	"errors"
	"fmt"
	commonjwt "github.com/ofm-microservices/ofm-common/pkg/jwt"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/google/uuid"
	"github.com/ofm-microservices/ofm-common/proto/paymentcheckout/v1"
	"github.com/ofm-microservices/ofm-common/proto/paymentconnect/v1"
)

type server struct {
	app *fiber.App
	cfg config.HTTPConfig
	log logging.Logger
}

// NewServer constructs the Fiber HTTP server used by api-gateway.
func NewServer(cfg config.HTTPConfig, log logging.Logger, dependencies ...any) (Server, error) {
	if log == nil {
		return nil, ErrNilLogger
	}

	app := fiber.New()
	app.Use(transportLoggingMiddleware(log))
	app.Use(cors.New(cors.Config{
		AllowOrigins:     "http://localhost:3000,http://127.0.0.1:3000,http://api.ofm.local",
		AllowMethods:     "GET,POST,PUT,PATCH,DELETE,OPTIONS",
		AllowHeaders:     "Origin,Content-Type,Accept,Authorization,Idempotency-Key",
		AllowCredentials: true,
	}))
	app.Use(tracingMiddleware())
	app.Use(metricsMiddleware)
	var fallbackWrite migration.FallbackWriteClient
	var fallbackRead migration.FallbackReadClient
	var orderAffinity migration.OrderAffinity
	var gigAffinity migration.GigAffinity
	var sessionAffinity migration.SessionAffinity
	var principalAffinity migration.PrincipalAffinity
	var paymentCheckout paymentcheckoutv1.PaymentCheckoutServiceClient
	var paymentConnect paymentconnectv1.PaymentOnboardingServiceClient
	for _, dependency := range dependencies {
		switch client := dependency.(type) {
		case migration.FallbackWriteClient:
			fallbackWrite = client
		case migration.FallbackReadClient:
			fallbackRead = client
		case migration.OrderAffinity:
			orderAffinity = client
		case migration.SessionAffinity:
			sessionAffinity = client
		case migration.GigAffinity:
			gigAffinity = client
		case migration.PrincipalAffinity:
			principalAffinity = client
		}
		if client, ok := dependency.(paymentcheckoutv1.PaymentCheckoutServiceClient); ok {
			paymentCheckout = client
		}
		if client, ok := dependency.(paymentconnectv1.PaymentOnboardingServiceClient); ok {
			paymentConnect = client
		}
	}
	if principalAffinity != nil {
		app.Use(principalFallbackAffinityMiddleware(fallbackWrite, fallbackRead, principalAffinity, sessionAffinity, cfg.JWTAccessSecret, log))
	}
	if gigAffinity != nil {
		app.Use(gigFallbackAffinityMiddleware(fallbackWrite, fallbackRead, gigAffinity, cfg.JWTAccessSecret, log))
	}
	if orderAffinity != nil {
		app.Use(orderFallbackAffinityMiddleware(fallbackWrite, fallbackRead, orderAffinity, cfg.JWTAccessSecret, log, gigAffinity))
	}
	if fallbackWrite != nil {
		app.Use(fallbackWriteMiddlewareWithAffinity(fallbackWrite, log, sessionAffinity, cfg.JWTAccessSecret))
	}
	if fallbackRead != nil {
		app.Use(fallbackReadMiddlewareWithLogger(fallbackRead, log))
	}
	app.Use(faultInjectionMiddleware(faultinjection.NewController(cfg.FaultInjection, cfg.Environment)))
	srv := &server{
		app: app,
		cfg: cfg,
		log: log.With(logging.String("module", "http-server")),
	}
	if paymentCheckout != nil && paymentConnect != nil {
		app.Post("/v1/payments/webhook", stripePaymentWebhookHandler(paymentCheckout, fallbackWrite, cfg, log))
		app.Post("/v1/freelancer/onboarding/webhook", stripeConnectWebhookHandler(paymentConnect, fallbackWrite, cfg, log))
		app.Get("/v1/freelancer/onboarding/return", connectBrowserCallback("returned"))
		app.Get("/v1/freelancer/onboarding/refresh", connectBrowserCallback("refresh_required"))
		if cfg.FakeStripeEnabled {
			app.Post("/v1/fake-stripe/webhooks/payment", paymentWebhookHandler(paymentCheckout, fallbackWrite, log))
			app.Post("/v1/fake-stripe/webhooks/connect", connectWebhookHandler(paymentConnect, fallbackWrite, cfg, log))
		}
	}

	return srv, nil
}

// fallbackReadMiddleware sends dependency failures to the monolith compatibility
// API. The HTTP handler is invoked once; retries belong at the idempotent gRPC
// boundary where the failed downstream method is known.
func fallbackReadMiddleware(client migration.FallbackReadClient) fiber.Handler {
	return fallbackReadMiddlewareWithLogger(client, nil)
}

func fallbackReadMiddlewareWithLogger(client migration.FallbackReadClient, log logging.Logger) fiber.Handler {
	breaker := migration.NewReadBreaker()
	return func(c *fiber.Ctx) error {
		if c.Method() != http.MethodGet || !isReadFallbackPath(c.Path()) || c.Get("X-Read-Fallback-Attempt") != "" {
			return c.Next()
		}
		var err error
		if breaker.Allow(time.Now()) {
			err = c.Next()
			if !readDependencyFailure(c.Response().StatusCode(), err) {
				breaker.Success()
				return err
			}
			breaker.Failure(time.Now())
			c.Response().Reset()
		} else {
			err = fiber.ErrServiceUnavailable
		}
		headers := make(http.Header)
		for _, key := range []string{"Authorization", "X-Request-ID", "X-Correlation-ID", "Traceparent", "X-Test-Run-ID", "X-Test-Scenario"} {
			if value := c.Get(key); value != "" {
				headers.Set(key, value)
			}
		}
		if claims, ok := c.Locals(jwtClaimsLocalKey).(*commonjwt.Claims); ok && claims != nil {
			// The gateway already validated this bearer token. Monolith fallback
			// must use that trusted identity instead of revalidating a token with
			// its own JWT configuration, which can reject otherwise valid reads.
			headers.Del("Authorization")
			headers.Set("X-Recovery-Replay", "true")
			principal := strings.TrimSpace(claims.Subject)
			if localPrincipal, localOK := c.Locals(jwtPrincipalLocalKey).(string); localOK && strings.TrimSpace(localPrincipal) != "" {
				principal = strings.TrimSpace(localPrincipal)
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
		}
		headers.Set("X-Read-Fallback-Attempt", "true")
		requestPath := c.Path()
		if query := string(c.Request().URI().QueryString()); query != "" {
			requestPath += "?" + query
		}
		fallbackStarted := time.Now()
		retryPolicy := fallbackReplayRetryPolicy{}
		recoveryCtx, cancelRecovery := context.WithTimeout(context.WithoutCancel(c.UserContext()), retryPolicy.recoveryTimeout(http.MethodGet, c.Path()))
		defer cancelRecovery()
		var status int
		var body []byte
		var responseHeaders http.Header
		var fallbackErr error
		for attempt := 1; attempt <= retryPolicy.maxAttempts(http.MethodGet, c.Path()); attempt++ {
			c.Locals(gatewayBackendLocalKey, "monolith")
			status, body, responseHeaders, fallbackErr = client.Read(recoveryCtx, requestPath, headers)
			if !retryPolicy.shouldRetryRead(status, fallbackErr) || attempt == retryPolicy.maxAttempts(http.MethodGet, c.Path()) {
				break
			}
			timer := time.NewTimer(retryPolicy.backoff(attempt))
			select {
			case <-recoveryCtx.Done():
				timer.Stop()
				attempt = retryPolicy.maxAttempts(http.MethodGet, c.Path())
			case <-timer.C:
			}
		}
		fallbackResult := "accepted"
		if fallbackErr != nil || status >= http.StatusBadRequest {
			fallbackResult = "failed"
		}
		metrics.Global().ObserveMigrationFallback(routePattern(c), "read", fallbackResult, time.Since(fallbackStarted))
		if log != nil {
			fields := []logging.Field{
				logging.String("path", requestPath),
				logging.Int("primary_status", c.Response().StatusCode()),
				logging.Int("fallback_status", status),
				logging.String("run_id", c.Get("X-Test-Run-ID")),
				logging.String("scenario_id", c.Get("X-Test-Scenario")),
			}
			if fallbackErr != nil {
				fields = append(fields, logging.Err(fallbackErr))
				log.Error("read fallback failed", append(fields, logging.Operation("migration.read_fallback.failed"))...)
			} else {
				log.Info("read fallback completed", append(fields, logging.Operation("migration.read_fallback.completed"))...)
			}
		}
		if fallbackErr != nil || status >= 500 {
			if err == nil {
				err = fiber.ErrServiceUnavailable
			}
			return err
		}
		for key, values := range responseHeaders {
			if key != "Content-Length" && key != "Transfer-Encoding" {
				for _, value := range values {
					c.Set(key, value)
				}
			}
		}
		c.Status(status).Set("X-Read-Fallback", "monolith")
		return c.Send(body)
	}
}

func isReadFallbackPath(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v2/") || strings.HasPrefix(path, "/api/v1/") || strings.HasPrefix(path, "/api/v2/")
}

func readDependencyFailure(status int, err error) bool {
	if err != nil {
		var fiberErr *fiber.Error
		if errors.As(err, &fiberErr) {
			return isFallbackStatus(fiberErr.Code)
		}
		if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
			return false
		}
		return true
	}
	return isFallbackStatus(status)
}

func isFallbackStatus(status int) bool {
	return status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// fallbackWriteMiddleware retries failed v2 writes through the monolith. It
// only handles dependency failures after the normal gRPC route has run; reads,
// validation errors and successful microservice responses remain untouched.
func fallbackWriteMiddleware(client migration.FallbackWriteClient, jwtSecret ...string) fiber.Handler {
	return fallbackWriteMiddlewareWithLogger(client, nil, jwtSecret...)
}

func fallbackWriteMiddlewareWithLogger(client migration.FallbackWriteClient, log logging.Logger, jwtSecret ...string) fiber.Handler {
	return fallbackWriteMiddlewareWithAffinity(client, log, nil, jwtSecret...)
}

func fallbackWriteMiddlewareWithAffinity(client migration.FallbackWriteClient, log logging.Logger, sessionAffinity migration.SessionAffinity, jwtSecret ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		loopGuard := c.Get("X-Recovery-Replay") == "true" || c.Get("X-Recovery-Loop-Guard") == "true"
		if !isFallbackWritePath(c.Path()) || !isWriteMethod(c.Method()) {
			return c.Next()
		}
		requestBody := append([]byte(nil), c.Body()...)
		err := c.Next()
		statusCode := c.Response().StatusCode()
		if err != nil {
			if fiberErr, ok := err.(*fiber.Error); ok && fiberErr.Code >= 100 {
				statusCode = fiberErr.Code
			}
		}
		if loopGuard || statusCode < 500 {
			return err
		}
		if !registrationFallbackAllowed(c.Path(), requestBody, sessionAffinity, context.WithoutCancel(c.UserContext())) {
			return err
		}
		fallbackStarted := time.Now()
		fallbackRecorded := false
		defer func() {
			if !fallbackRecorded {
				metrics.Global().ObserveMigrationFallback(routePattern(c), "write", "failed", time.Since(fallbackStarted))
			}
		}()
		headers := fallbackIdentityHeaders(c, jwtSecret...)
		commandID := c.Get("X-Command-ID")
		if commandID == "" {
			commandID = uuid.NewString()
		}
		correlationID := c.Get("X-Correlation-ID")
		if correlationID == "" {
			correlationID = uuid.NewString()
		}
		// The shared identity mapper forwards only claims already verified by
		// the gateway middleware, including the role required by admin recovery
		// operations. Keep the separately verified principal fallback for routes
		// whose authentication middleware did not populate request locals.
		headers.Set("X-Command-ID", commandID)
		headers.Set("X-Correlation-ID", correlationID)
		// The replay is an internal recovery request. The gateway must use the
		// explicit recovery principal instead of trying to parse a bearer token
		// that is intentionally not transported through the recovery queue.
		headers.Set("X-Recovery-Replay", "true")
		principal := ""
		if len(jwtSecret) > 0 {
			principal = principalFromAuthorization(c.Get("Authorization"), jwtSecret[0])
		}
		if principal != "" && headers.Get("X-Recovery-Principal-ID") == "" {
			headers.Set("X-Recovery-Principal-ID", principal)
		}
		if headers.Get("Idempotency-Key") == "" {
			headers.Set("Idempotency-Key", commandID)
		}
		// The primary dependency call may have canceled the request context after
		// its timeout. Recovery is a new bounded attempt and must not inherit
		// that cancellation; WithoutCancel preserves request values used for
		// tracing and correlation while removing the expired deadline.
		retryPolicy := fallbackReplayRetryPolicy{}
		retryAttempts := retryPolicy.maxAttempts(c.Method(), c.Path())
		recoveryTimeout := retryPolicy.recoveryTimeout(c.Method(), c.Path())
		recoveryCtx, cancelRecovery := context.WithTimeout(context.WithoutCancel(c.UserContext()), recoveryTimeout)
		defer cancelRecovery()
		var status int
		var body []byte
		var responseHeaders http.Header
		var fallbackErr error
		for attempt := 1; attempt <= retryAttempts; attempt++ {
			c.Locals(gatewayBackendLocalKey, "monolith")
			status, body, responseHeaders, fallbackErr = client.Replay(recoveryCtx, c.Method(), c.OriginalURL(), requestBody, headers)
			// Order review creation can race the monolith's CDC projection of an
			// order-completed event. Keep the same command/idempotency IDs while
			// retrying that specific precondition, as well as transient 503s.
			if fallbackErr == nil && !retryPolicy.shouldRetry(c.Method(), c.Path(), status) {
				break
			}
			if attempt == retryAttempts {
				break
			}
			timer := time.NewTimer(retryPolicy.backoff(attempt))
			select {
			case <-recoveryCtx.Done():
				timer.Stop()
				attempt = retryAttempts
			case <-timer.C:
			}
		}
		if fallbackErr != nil {
			if log != nil {
				log.Error("legacy fallback replay failed", logging.Int("fallback_status", status), logging.String("fallback_body", string(body)), logging.String("path", c.OriginalURL()), logging.String("run_id", c.Get("X-Test-Run-ID")), logging.Err(fallbackErr))
			}
			fallbackRecorded = true
			return err
		}
		if status < http.StatusOK || status >= http.StatusMultipleChoices {
			if log != nil {
				log.Error("legacy fallback replay returned non-success", logging.Int("fallback_status", status), logging.String("fallback_body", string(body)), logging.String("path", c.OriginalURL()), logging.String("run_id", c.Get("X-Test-Run-ID")))
			}
		}
		if status < http.StatusMultipleChoices && c.Path() == "/api/v2/auth/sign-up" && sessionAffinity != nil {
			sessionID := registrationSessionID(body)
			if sessionID == "" {
				return fiber.ErrInternalServerError
			}
			if affinityErr := sessionAffinity.SetLegacySession(context.WithoutCancel(c.UserContext()), sessionID); affinityErr != nil {
				if log != nil {
					log.Error("store fallback registration session affinity failed", logging.String("session_id", sessionID), logging.Err(affinityErr))
				}
				return fiber.ErrInternalServerError
			}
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
		// A fallback is accepted only when the monolith completed the command.
		// Validation/auth/domain failures must remain failures and must not be
		// counted as successful migration fallback evidence.
		if status >= http.StatusOK && status < http.StatusBadRequest {
			c.Set("X-Fallback-Accepted", "true")
		}
		fallbackResult := "failed"
		if status >= http.StatusOK && status < http.StatusBadRequest {
			fallbackResult = "accepted"
		}
		metrics.Global().ObserveMigrationFallback(routePattern(c), "write", fallbackResult, time.Since(fallbackStarted))
		fallbackRecorded = true
		return c.Send(body)
	}
}

func isFallbackWritePath(path string) bool {
	return strings.HasPrefix(path, "/api/v2/")
}

func isWriteMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func routePattern(c *fiber.Ctx) string {
	if route := c.Route().Path; route != "" {
		return route
	}
	return "unknown"
}

func metricsMiddleware(c *fiber.Ctx) error {
	meter := metrics.Global()
	meter.IncHTTPInFlight()
	started := time.Now()
	err := c.Next()
	route := c.Route().Path
	if route == "" {
		route = "unknown"
	}
	meter.ObserveHTTP(c.Method(), route, metrics.HTTPStatusClass(c.Response().StatusCode()), time.Since(started), len(c.Body()), len(c.Response().Body()))
	if c.Method() != http.MethodOptions && (strings.HasPrefix(c.Path(), "/api/") || strings.HasPrefix(c.Path(), "/v1/") || strings.HasPrefix(c.Path(), "/v2/")) && route != "unknown" {
		backend := "microservice"
		if selected, ok := c.Locals(gatewayBackendLocalKey).(string); ok && selected == "monolith" {
			backend = selected
		}
		result := "failed"
		if err == nil && c.Response().StatusCode() >= http.StatusOK && c.Response().StatusCode() < http.StatusBadRequest {
			result = "success"
		}
		meter.ObserveGatewayBackendRequest(backend, result)
	}
	meter.DecHTTPInFlight()
	return err
}

const gatewayBackendLocalKey = "ofm.gateway.backend"

// App returns the underlying Fiber application for route registration.
func (s *server) App() *fiber.App {
	return s.app
}

// Start begins serving the public HTTP API.
func (s *server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
	s.log.Info("starting http server", logging.String("addr", addr))
	return s.app.Listen(addr)
}

// Shutdown stops the HTTP server using the provided context deadline.
func (s *server) Shutdown(ctx context.Context) error {
	s.log.Info("shutting down http server")
	return s.app.ShutdownWithContext(ctx)
}
