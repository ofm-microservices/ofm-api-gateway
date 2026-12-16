package http

import (
	"api-gateway/internal/migration"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
)

func principalFallbackAffinityMiddleware(write migration.FallbackWriteClient, read migration.FallbackReadClient, principals migration.PrincipalAffinity, sessions migration.SessionAffinity, jwtSecret string, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Get("X-Recovery-Replay") == "true" || c.Get("X-Recovery-Loop-Guard") == "true" {
			return c.Next()
		}
		if principals != nil && c.Path() == "/api/v2/auth/sign-up/complete" {
			err := c.Next()
			if err != nil || c.Response().StatusCode() >= http.StatusBadRequest || sessions == nil {
				return err
			}
			var request struct {
				SessionID string `json:"session_id"`
			}
			if json.Unmarshal(c.Body(), &request) != nil || strings.TrimSpace(request.SessionID) == "" {
				return err
			}
			legacy, affinityErr := sessions.IsLegacySession(context.WithoutCancel(c.UserContext()), request.SessionID)
			if affinityErr != nil {
				if log != nil {
					log.Error("registration session affinity lookup failed", logging.Err(affinityErr))
				}
				return fiber.ErrInternalServerError
			}
			if legacy {
				var result struct {
					UserID      string `json:"user_id"`
					AccessToken string `json:"access_token"`
				}
				if json.Unmarshal(c.Response().Body(), &result) != nil || strings.TrimSpace(result.UserID) == "" {
					if log != nil {
						log.Error("legacy registration response omitted principal id")
					}
					return fiber.ErrInternalServerError
				}
				principalIDs := []string{strings.TrimSpace(result.UserID)}
				if subject := principalFromAuthorization("Bearer "+result.AccessToken, jwtSecret); subject != "" && subject != principalIDs[0] {
					// Monolith's numeric user_id is not necessarily the JWT subject.
					// Authenticated routing must be pinned by the subject actually
					// presented on later requests.
					principalIDs = append(principalIDs, subject)
				}
				for _, principalID := range principalIDs {
					if affinityErr = principals.SetLegacyPrincipal(context.WithoutCancel(c.UserContext()), principalID); affinityErr != nil {
						if log != nil {
							log.Error("store legacy principal affinity failed", logging.Err(affinityErr))
						}
						return fiber.ErrInternalServerError
					}
				}
				c.Set("X-Migration-Owner", "monolith")
			}
			return err
		}

		if principals == nil || !strings.HasPrefix(c.Path(), "/api/v2/") || strings.HasPrefix(c.Path(), "/api/v2/auth/sign-up") {
			return c.Next()
		}
		principalID := principalFromAuthorization(c.Get("Authorization"), jwtSecret)
		if principalID == "" {
			return c.Next()
		}
		legacy, err := principals.IsLegacyPrincipal(context.WithoutCancel(c.UserContext()), principalID)
		if err != nil {
			if log != nil {
				log.Error("principal fallback affinity lookup failed", logging.Err(err))
			}
			return c.Next()
		}
		if !legacy {
			return c.Next()
		}
		return replayStickyMonolithRequest(c, principalID, write, read, jwtSecret, log)
	}
}
