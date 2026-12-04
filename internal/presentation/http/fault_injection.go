package http

import (
	"api-gateway/internal/presentation/faultinjection"
	"github.com/gofiber/fiber/v2"
)

func faultInjectionMiddleware(controller *faultinjection.Controller) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ctx := controller.WithRequest(c.UserContext(), faultinjection.RequestHeaders{
			Profile:        c.Get("X-Fault-Profile"),
			Target:         c.Get("X-Fault-Target"),
			Rate:           c.Get("X-Fault-Rate"),
			Token:          c.Get("X-Fault-Test-Token"),
			RecoveryReplay: c.Get("X-Recovery-Replay") == "true",
			LoopGuard:      c.Get("X-Recovery-Loop-Guard") == "true",
		})
		c.SetUserContext(ctx)
		err := c.Next()
		if faultinjection.WasInjected(ctx) {
			controller.RecordInjected(ctx)
			c.Set("X-Fault-Injected", "true")
		}
		return err
	}
}
