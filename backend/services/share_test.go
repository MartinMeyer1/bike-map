package services

import (
	"net/http"
	"testing"

	"bike-map/apiHandlers"
	"bike-map/config"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// A shared trail link opens the app on the production domain, taken from
// BASE_DOMAIN: the preview page social networks read and the redirect both
// point there, never to localhost.
func TestShareLinksPointToBaseDomain(t *testing.T) {
	t.Setenv("BASE_DOMAIN", "bike-map.example")
	cfg := config.Load()

	s := tests.ApiScenario{
		Method:         http.MethodGet,
		URL:            "/api/meta/" + riddenTrailID + "?bbox=1,2,3,4",
		TestAppFactory: newAccessTestApp,
		BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
			apiHandlers.NewMetaHandler(app, cfg.Server.PublicURL).SetupRoutes(e)
		},
		ExpectedStatus: http.StatusOK,
		ExpectedContent: []string{
			`<meta property="og:url" content="https://bike-map.example?trail=` + riddenTrailID + `&bbox=1,2,3,4">`,
			`<meta property="og:image" content="https://bike-map.example/rock.png">`,
			`window.location.replace("https://bike-map.example?trail=` + riddenTrailID + `&bbox=1,2,3,4")`,
		},
		NotExpectedContent: []string{"localhost"},
	}
	s.Test(t)
}
