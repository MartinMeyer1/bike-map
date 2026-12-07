package apiHandlers

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// TestHealthReportsFailedChecks guarantees /api/health answers 503 as soon
// as one dependency fails, naming it but not leaking its error (the route is
// public), and keeps PocketBase's own answer when all pass: its admin UI
// reads that one.
func TestHealthReportsFailedChecks(t *testing.T) {
	ok := func(context.Context) error { return nil }
	broken := func(context.Context) error { return errors.New("disk I/O error at /tmp/secret.db") }

	scenario := func(name string, checks map[string]HealthCheck, status int, expected, notExpected []string) tests.ApiScenario {
		return tests.ApiScenario{
			Name:               name,
			Method:             http.MethodGet,
			URL:                "/api/health",
			ExpectedStatus:     status,
			ExpectedContent:    expected,
			NotExpectedContent: notExpected,
			TestAppFactory: func(t testing.TB) *tests.TestApp {
				app, err := tests.NewTestApp()
				if err != nil {
					t.Fatal(err)
				}
				app.OnServe().BindFunc(func(e *core.ServeEvent) error {
					NewHealthHandler(checks).SetupRoutes(e)
					return e.Next()
				})
				return app
			},
		}
	}

	for _, s := range []tests.ApiScenario{
		scenario("all checks pass", map[string]HealthCheck{"database": ok, "tile_index": ok},
			http.StatusOK, []string{`"message":"API is healthy."`}, nil),
		scenario("the tile index fails", map[string]HealthCheck{"database": ok, "tile_index": broken},
			http.StatusServiceUnavailable, []string{`"tile_index":"unavailable"`}, []string{"secret", `"database"`}),
	} {
		s.Test(t)
	}
}
