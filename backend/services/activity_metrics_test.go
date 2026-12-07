package services

import (
	"net/http"
	"testing"

	"bike-map/apiHandlers"
	"bike-map/telemetry/telemetrytest"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"go.opentelemetry.io/otel/attribute"
)

// upload is a trail creation scenario as asUser, uploads counted.
func upload(name, gpx, asUser string, status int) tests.ApiScenario {
	body, headers := trailUpload(editorID, gpx)
	return tests.ApiScenario{
		Name: name, Method: http.MethodPost, URL: "/api/collections/trails/records",
		Body: body, Headers: headers, ExpectedStatus: status, ExpectedContent: []string{""},
		TestAppFactory: newAccessTestApp,
		BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
			CountUploads(e)
			headers["Authorization"] = authHeader(t, app, asUser)["Authorization"]
		},
	}
}

// TestUploadsAreCountedByResult guarantees every upload attempt is counted
// once, telling an unusable GPX from a refusal (role, rules).
func TestUploadsAreCountedByResult(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	for _, s := range []tests.ApiScenario{
		upload("accepted", testGPX, editorID, http.StatusOK),
		upload("route-only GPX", routeOnlyGPX, editorID, http.StatusBadRequest),
		upload("viewer", testGPX, viewerID, http.StatusBadRequest), // refused by the create rule
	} {
		s.Test(t)
	}
	for _, result := range []string{"success", "invalid_gpx", "refused"} {
		if got := m.Delta(t, "bikemap.trails.uploads", attribute.String("result", result)); got != 1 {
			t.Errorf("%s: %v uploads, want 1", result, got)
		}
	}
}

// TestTrailActivityIsCounted guarantees the edits, deletions, ratings and
// comments made through the API are counted, and only the successful ones.
func TestTrailActivityIsCounted(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	for _, s := range []tests.ApiScenario{
		jsonRequest("edit", http.MethodPatch, "/api/collections/trails/records/"+riddenTrailID, `{"name":"renamed"}`, editorID, http.StatusOK),
		jsonRequest("refused edit", http.MethodPatch, "/api/collections/trails/records/"+riddenTrailID, `{"name":"renamed"}`, viewerID, http.StatusNotFound),
		jsonRequest("delete", http.MethodDelete, "/api/collections/trails/records/"+draftTrailID, "", editorID, http.StatusNoContent),
		jsonRequest("rate", http.MethodPost, "/api/collections/trail_ratings/records",
			`{"trail":"`+riddenTrailID+`","user":"`+viewerID+`","rating":5}`, viewerID, http.StatusOK),
		jsonRequest("comment", http.MethodPost, "/api/collections/trail_comments/records",
			`{"trail":"`+riddenTrailID+`","user":"`+viewerID+`","comment":"great"}`, viewerID, http.StatusOK),
	} {
		s.Test(t)
	}
	for _, name := range []string{"bikemap.trails.updates", "bikemap.trails.deletes", "bikemap.ratings.created", "bikemap.comments.created"} {
		if got := m.Delta(t, name); got != 1 {
			t.Errorf("%s: %v, want 1", name, got)
		}
	}
}

// TestGPXDownloadsAndShareViewsAreCounted guarantees each GPX served and
// each shared link opened is counted.
func TestGPXDownloadsAndShareViewsAreCounted(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	app := newAccessTestApp(t)
	trail, err := app.FindRecordById("trails", riddenTrailID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []tests.ApiScenario{
		{Method: http.MethodGet, URL: "/api/files/trails/" + riddenTrailID + "/" + trail.GetString("file"), ExpectedStatus: http.StatusOK, ExpectedContent: []string{"gpx"}},
		{Method: http.MethodGet, URL: "/api/meta/" + riddenTrailID, ExpectedStatus: http.StatusOK, ExpectedContent: []string{"og:title"},
			BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
				apiHandlers.NewMetaHandler(app, "https://bike-map.example").SetupRoutes(e)
			}},
	} {
		s.TestAppFactory = func(testing.TB) *tests.TestApp { return app }
		s.DisableTestAppCleanup = true
		s.Test(t)
	}
	app.Cleanup()
	for _, name := range []string{"bikemap.gpx.downloads", "bikemap.shares.views"} {
		if got := m.Delta(t, name); got != 1 {
			t.Errorf("%s: %v, want 1", name, got)
		}
	}
}

// TestOAuth2LoginsAndSignupsAreCounted guarantees a Google sign-in counts
// as a login of that provider, and as a sign-up when it creates the user.
// The hook is triggered directly: a real OAuth2 exchange needs Google.
func TestOAuth2LoginsAndSignupsAreCounted(t *testing.T) {
	app := newAccessTestApp(t)
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	m := telemetrytest.NewMetrics(t)

	for _, isNew := range []bool{true, false} {
		e := &core.RecordAuthWithOAuth2RequestEvent{RequestEvent: &core.RequestEvent{App: app}, ProviderName: "google", IsNewRecord: isNew}
		e.Collection = users
		if err := app.OnRecordAuthWithOAuth2Request().Trigger(e, func(*core.RecordAuthWithOAuth2RequestEvent) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Delta(t, "bikemap.auth.logins", attribute.String("provider", "google")); got != 2 {
		t.Errorf("%v logins, want 2", got)
	}
	if got := m.Delta(t, "bikemap.users.signups"); got != 1 {
		t.Errorf("%v sign-ups, want 1", got)
	}
}

// TestTrailAndUserTotalsAreGauged guarantees the totals of trails and users
// are read from PocketBase at each collection.
func TestTrailAndUserTotalsAreGauged(t *testing.T) {
	m := telemetrytest.NewMetrics(t)
	reg, err := RegisterGauges(newAccessTestApp(t), NewMVTService(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Unregister()

	if got, _ := m.Gauge(t, "bikemap.trails.total"); got != 2 {
		t.Errorf("%v trails, want 2", got)
	}
	if got, _ := m.Gauge(t, "bikemap.users.total"); got != 4 {
		t.Errorf("%v users, want 4", got)
	}
}

// TestPasswordLoginsAreCounted guarantees a password sign-in counts too,
// as provider "password", should password auth be enabled (the e2e tests
// do; production is Google only).
func TestPasswordLoginsAreCounted(t *testing.T) {
	app := newAccessTestApp(t)
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	m := telemetrytest.NewMetrics(t)
	e := &core.RecordAuthWithPasswordRequestEvent{RequestEvent: &core.RequestEvent{App: app}}
	e.Collection = users
	if err := app.OnRecordAuthWithPasswordRequest().Trigger(e, func(*core.RecordAuthWithPasswordRequestEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := m.Delta(t, "bikemap.auth.logins", attribute.String("provider", "password")); got != 1 {
		t.Errorf("%v logins, want 1", got)
	}
}

// TestGaugesSurviveTheAppShuttingDown guarantees the last metric collection,
// made at shutdown after PocketBase has closed its database, skips the
// counts instead of crashing the process before telemetry is flushed.
func TestGaugesSurviveTheAppShuttingDown(t *testing.T) {
	app := newAccessTestApp(t)
	m := telemetrytest.NewMetrics(t)
	reg, err := RegisterGauges(app, NewMVTService(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Unregister()

	if err := app.ResetBootstrapState(); err != nil { // as on SIGTERM
		t.Fatal(err)
	}
	if _, ok := m.Gauge(t, "bikemap.trails.total"); ok {
		t.Error("trails counted in a closed database")
	}
	if _, ok := m.Gauge(t, "bikemap.tiles.cached"); !ok {
		t.Error("the other gauges are no longer reported")
	}
}
