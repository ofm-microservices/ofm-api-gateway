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
	if values.FaultRate != "100" {
		t.Fatalf("selected request backend fault rate = %q, want 100", values.FaultRate)
	}
}

func TestWithRequestTreatsOneAsOnePercent(t *testing.T) {
	controller := NewController(config.FaultInjectionConfig{Enabled: true, Profile: "mixed", Target: "*", Rate: 1, TestToken: "secret"}, "test")
	controller.sampleRate = func() float64 { return 0.005 }
	selected := controller.WithRequest(context.Background(), RequestHeaders{Token: "secret"})
	if values := requestmetadata.FromContext(selected); values.FaultProfile != "mixed" {
		t.Fatalf("request at 0.5%% sample was not selected: %+v", values)
	}

	controller.sampleRate = func() float64 { return 0.02 }
	unselected := controller.WithRequest(context.Background(), RequestHeaders{Token: "secret"})
	if values := requestmetadata.FromContext(unselected); values.FaultProfile != "" {
		t.Fatalf("request at 2%% sample was selected for a 1%% fault rate: %+v", values)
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
