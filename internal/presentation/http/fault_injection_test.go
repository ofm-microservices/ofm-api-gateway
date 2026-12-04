package http

import (
	"api-gateway/config"
	"api-gateway/internal/presentation/faultinjection"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestFaultInjectionDoesNotFailAtHTTPBoundary(t *testing.T) {
	app := fiber.New()
	controller := faultinjection.NewController(config.FaultInjectionConfig{
		Enabled:   true,
		Profile:   "error",
		Target:    "*",
		TestToken: "secret",
	}, "k3d")
	app.Use(faultInjectionMiddleware(controller))
	app.Get("/health", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	withoutToken, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	if err != nil || withoutToken.StatusCode != fiber.StatusOK {
		t.Fatalf("request without token: status=%d err=%v", withoutToken.StatusCode, err)
	}

	request := httptest.NewRequest("GET", "/health", nil)
	request.Header.Set("X-Fault-Test-Token", "secret")
	request.Header.Set("X-Fault-Target", "*")
	request.Header.Set("X-Fault-Profile", "error")
	request.Header.Set("X-Fault-Rate", "100")
	withToken, err := app.Test(request)
	if err != nil || withToken.StatusCode != fiber.StatusOK {
		t.Fatalf("request with token: status=%d err=%v", withToken.StatusCode, err)
	}
}

func TestFaultInjectorIsDisabledInProduction(t *testing.T) {
	app := fiber.New()
	controller := faultinjection.NewController(config.FaultInjectionConfig{
		Enabled:   true,
		Profile:   "error",
		TestToken: "secret",
	}, "production")
	app.Use(faultInjectionMiddleware(controller))
	app.Get("/health", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	request := httptest.NewRequest("GET", "/health", nil)
	request.Header.Set("X-Fault-Test-Token", "secret")
	response, err := app.Test(request)
	if err != nil || response.StatusCode != fiber.StatusOK {
		t.Fatalf("production request: status=%d err=%v", response.StatusCode, err)
	}
}
