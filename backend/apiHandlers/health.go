package apiHandlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// HealthCheck fails when a dependency the backend needs is unavailable.
type HealthCheck func(ctx context.Context) error

// healthTimeout bounds each check: a hung disk must fail the probe, not
// hang it.
const healthTimeout = 2 * time.Second

// HealthHandler adds the backend's own checks to PocketBase's
// GET /api/health, which it keeps answering when they all pass (its admin
// UI reads it).
type HealthHandler struct {
	checks map[string]HealthCheck
}

func NewHealthHandler(checks map[string]HealthCheck) *HealthHandler {
	return &HealthHandler{checks: checks}
}

func (h *HealthHandler) SetupRoutes(e *core.ServeEvent) {
	e.Router.BindFunc(func(re *core.RequestEvent) error {
		if re.Request.Pattern != "GET /api/health" {
			return re.Next()
		}
		failed := map[string]string{}
		for name, check := range h.checks {
			ctx, cancel := context.WithTimeout(re.Request.Context(), healthTimeout)
			err := check(ctx)
			cancel()
			if err != nil {
				// The reason stays in the logs: the route is public.
				slog.ErrorContext(re.Request.Context(), "health check failed", "check", name, "error", err)
				failed[name] = "unavailable"
			}
		}
		if len(failed) > 0 {
			// PocketBase's shape; an ApiError would hide the names in its data.
			return re.JSON(http.StatusServiceUnavailable, map[string]any{
				"message": "Unhealthy.", "code": http.StatusServiceUnavailable, "data": failed,
			})
		}
		return re.Next()
	})
}
