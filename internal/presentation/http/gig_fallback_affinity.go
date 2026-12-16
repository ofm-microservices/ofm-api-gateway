package http

import (
	"api-gateway/internal/migration"
	"context"
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
)

func gigFallbackAffinityMiddleware(write migration.FallbackWriteClient, read migration.FallbackReadClient, affinity migration.GigAffinity, jwtSecret string, log logging.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Get("X-Recovery-Replay") == "true" || c.Get("X-Recovery-Loop-Guard") == "true" || affinity == nil {
			return c.Next()
		}
		ctx := context.WithoutCancel(c.UserContext())
		gigID := gigIDFromPath(c.Path())
		if gigID != "" {
			legacy, err := affinity.IsLegacyGig(ctx, gigID)
			if err != nil {
				if log != nil {
					log.Error("gig fallback affinity lookup failed", logging.String("gig_id", gigID), logging.Err(err))
				}
			} else if legacy {
				return replayStickyMonolithRequest(c, gigID, write, read, jwtSecret, log)
			}
		}

		err := c.Next()
		if c.GetRespHeader("X-Fallback-Accepted") != "true" {
			return err
		}
		if gigID == "" && c.Path() == "/api/v2/gigs/drafts" {
			gigID = fallbackGigID(c.Response().Body())
		}
		if gigID == "" {
			return err
		}
		if affinityErr := affinity.SetLegacyGig(ctx, gigID); affinityErr != nil && log != nil {
			log.Error("fallback gig affinity store failed", logging.String("gig_id", gigID), logging.Err(affinityErr))
		}
		c.Set("X-Migration-Owner", "monolith")
		return err
	}
}

func gigIDFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "api" || parts[1] != "v2" || parts[2] != "gigs" || parts[3] == "drafts" {
		return ""
	}
	return strings.TrimSpace(parts[3])
}

func fallbackGigID(body []byte) string {
	var result struct {
		GigID string `json:"gig_id"`
		ID    string `json:"id"`
	}
	if json.Unmarshal(body, &result) != nil {
		return ""
	}
	if result.GigID != "" {
		return strings.TrimSpace(result.GigID)
	}
	return strings.TrimSpace(result.ID)
}
