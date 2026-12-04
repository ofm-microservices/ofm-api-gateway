package faultinjection

import (
	"context"
	"testing"

	"api-gateway/config"
	requestmetadata "github.com/ofm-microservices/ofm-common/pkg/observability/metadata"
)

func TestWithRequestSamplesOneHTTPRequestAndSelectsAtFullBackendRate(t *testing.T) {
	controller := NewController(config.FaultInjectionConfig{Enabled: true, Profile: "mixed", Target: "*", Rate: 5, TestToken: "secret"}, "test")
	controller.sampleRate = func() float64 { return 0.02 }
	ctx := controller.WithRequest(context.Background(), RequestHeaders{Token: "secret"})
	values := requestmetadata.FromContext(ctx)
	if values.FaultProfile != "mixed" {
		t.Fatalf("selected request profile = %q, want mixed", values.FaultProfile)
	}
	if values.FaultRate != "1" {
		t.Fatalf("selected request backend fault rate = %q, want 1", values.FaultRate)
	}
}

func TestWithRequestDoesNotAttachFaultsToUnselectedHTTPRequest(t *testing.T) {
	controller := NewController(config.FaultInjectionConfig{Enabled: true, Profile: "mixed", Target: "*", Rate: 5, TestToken: "secret"}, "test")
	controller.sampleRate = func() float64 { return 0.9 }
	ctx := controller.WithRequest(context.Background(), RequestHeaders{Token: "secret"})
	values := requestmetadata.FromContext(ctx)
	if values.FaultProfile != "" || values.FaultRate != "" {
		t.Fatalf("unselected request unexpectedly carries fault metadata: %+v", values)
	}
}
