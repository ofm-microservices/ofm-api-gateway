package faultinjection

import (
	"context"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"api-gateway/config"
	requestmetadata "github.com/ofm-microservices/ofm-common/pkg/observability/metadata"
	"github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
)

// RequestHeaders contains the test settings authorized for a load-test call.
type RequestHeaders struct {
	Profile, Target, Rate, Token string
	RecoveryReplay, LoopGuard    bool
}

// Controller validates fault controls and propagates them to backend gRPC
// servers, where synthetic failures are produced and measured.
type Controller struct {
	cfg         config.FaultInjectionConfig
	environment string
	startedAt   time.Time
	failures    atomic.Int64
	sampleRate  func() float64
}

// NewController creates a request-scoped synthetic-fault controller.
func NewController(cfg config.FaultInjectionConfig, environment string) *Controller {
	return &Controller{cfg: cfg, environment: strings.TrimSpace(environment), startedAt: time.Now(), sampleRate: rand.Float64}
}

// WithRequest attaches authorized fault settings to the request metadata that
// gateway gRPC clients forward to service-owned gRPC servers.
func (c *Controller) WithRequest(ctx context.Context, headers RequestHeaders) context.Context {
	if c == nil || !c.cfg.Enabled || isProduction(c.environment) || headers.RecoveryReplay || headers.LoopGuard || !c.active() {
		return ctx
	}
	if c.cfg.TestToken == "" || headers.Token != c.cfg.TestToken {
		return ctx
	}
	profile := strings.ToLower(strings.TrimSpace(headers.Profile))
	if profile == "" {
		profile = strings.ToLower(strings.TrimSpace(c.cfg.Profile))
	}
	target := normalizeTarget(headers.Target)
	if headers.Target == "" {
		target = normalizeTarget(c.cfg.Target)
	}
	rate := c.cfg.Rate
	if headers.Rate != "" {
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(headers.Rate), 64); err == nil {
			rate = parsed
		}
	}
	if profile == "" || profile == "none" || rate <= 0 || !targetAllowed(c.cfg.Target, target) {
		return ctx
	}
	if rate > 100 {
		rate = 100
	}
	rate /= 100
	if c.sampleRate() >= rate {
		return ctx
	}
	values := requestmetadata.FromContext(ctx)
	values.FaultProfile = profile
	values.FaultTarget = target
	// The gateway already sampled this HTTP request. Mark the downstream
	// request as 100% so every matching backend call in this request is faulted.
	values.FaultRate = "100"
	values.FaultTestToken = c.cfg.TestToken
	return requestmetadata.WithValues(ctx, values)
}

// WasInjected reports whether a downstream service marked this request as a
// synthetic fault, including faults that originated in a nested service call.
func WasInjected(ctx context.Context) bool {
	return requestmetadata.FaultInjected(ctx)
}

// RecordInjected updates the request limit after a backend response confirms
// that a synthetic fault occurred.
func (c *Controller) RecordInjected(ctx context.Context) {
	if c != nil && WasInjected(ctx) {
		c.failures.Add(1)
		profile := requestmetadata.FromContext(ctx).FaultProfile
		metrics.Global().IncFaultInjected("api-gateway", "http", profile)
	}
}

func (c *Controller) active() bool {
	if c.cfg.TTL > 0 && time.Since(c.startedAt) >= c.cfg.TTL {
		return false
	}
	return c.cfg.MaxFailures <= 0 || c.failures.Load() < c.cfg.MaxFailures
}

func targetAllowed(configured, requested string) bool {
	configured = normalizeTarget(configured)
	return configured == "" || configured == "*" || configured == requested
}

func normalizeTarget(target string) string {
	target = strings.ToLower(strings.TrimSpace(target))
	if target == "" {
		return "*"
	}
	return target
}

func isProduction(environment string) bool {
	environment = strings.ToLower(strings.TrimSpace(environment))
	return environment == "production" || environment == "prod"
}
