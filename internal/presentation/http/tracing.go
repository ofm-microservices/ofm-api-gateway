package http

import (
	"strings"

	requestmetadata "github.com/ofm-microservices/ofm-common/pkg/observability/metadata"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

type fiberCarrier struct {
	h *fasthttp.RequestHeader
}

func (c fiberCarrier) Get(key string) string { return strings.Clone(string(c.h.Peek(key))) }
func (c fiberCarrier) Set(key, value string) { c.h.Set(key, value) }
func (c fiberCarrier) Keys() []string {
	keys := make([]string, 0)
	c.h.VisitAll(func(k, _ []byte) {
		keys = append(keys, string(k))
	})
	return keys
}

func tracingMiddleware() fiber.Handler {
	tracer := otel.Tracer("api-gateway/http")
	return func(c *fiber.Ctx) error {
		if c.Path() == "/metrics" {
			return c.Next()
		}

		ctx := otel.GetTextMapPropagator().Extract(c.UserContext(), fiberCarrier{h: &c.Request().Header})
		method := strings.Clone(c.Method())
		path := strings.Clone(c.Path())
		testRunID := strings.Clone(c.Get("X-Test-Run-ID"))
		testScenarioID := strings.Clone(c.Get("X-Test-Scenario"))
		faultProfile := strings.Clone(c.Get("X-Fault-Profile"))
		faultTarget := strings.Clone(c.Get("X-Fault-Target"))
		requestID := strings.Clone(c.Get("X-Request-ID"))
		correlationID := strings.Clone(c.Get("X-Correlation-ID"))
		idempotencyKey := strings.Clone(c.Get("Idempotency-Key"))
		ctx, span := tracer.Start(ctx, method+" "+path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.method", method),
				attribute.String("ofm.test_run_id", testRunID),
				attribute.String("ofm.scenario_id", testScenarioID),
				attribute.String("ofm.fault_profile", faultProfile),
				attribute.String("ofm.fault_target", faultTarget),
			),
		)
		ctx = requestmetadata.WithValues(ctx, requestmetadata.Values{
			RequestID: requestID, CorrelationID: correlationID, IdempotencyKey: idempotencyKey, TestRunID: testRunID, TestScenarioID: testScenarioID,
		})
		defer span.End()
		c.SetUserContext(ctx)

		err := c.Next()
		route := strings.Clone(c.Route().Path)
		if route == "" {
			route = "unknown"
		}
		span.SetName(method + " " + route)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.SetAttributes(
			attribute.String("http.route", route),
			attribute.Int("http.status_code", c.Response().StatusCode()),
		)
		otel.GetTextMapPropagator().Inject(ctx, responseCarrier{h: &c.Response().Header})
		return err
	}
}

type responseCarrier struct {
	h *fasthttp.ResponseHeader
}

func (c responseCarrier) Get(key string) string { return strings.Clone(string(c.h.Peek(key))) }
func (c responseCarrier) Set(key, value string) { c.h.Set(key, value) }
func (c responseCarrier) Keys() []string {
	keys := make([]string, 0)
	c.h.VisitAll(func(k, _ []byte) {
		keys = append(keys, string(k))
	})
	return keys
}
