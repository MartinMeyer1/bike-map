package apiHandlers

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// TestFrontendServing guarantees the backend serves the React app the way a
// browser needs it: deep links get the app, hashed assets are cached forever
// but never replaced by the app, and the catch-all doesn't swallow the API.
func TestFrontendServing(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"index.html":           "<html>bikemap</html>",
		"assets/index-abc1.js": "console.log('bikemap')",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	get := func(name, url string, status int, expected []string, headers map[string]string) tests.ApiScenario {
		return tests.ApiScenario{
			Name:            name,
			Method:          http.MethodGet,
			URL:             url,
			ExpectedStatus:  status,
			ExpectedContent: expected,
			TestAppFactory: func(t testing.TB) *tests.TestApp {
				app, err := tests.NewTestApp()
				if err != nil {
					t.Fatal(err)
				}
				app.OnServe().BindFunc(func(e *core.ServeEvent) error {
					NewFrontendHandler(dir).SetupRoutes(e)
					return e.Next()
				})
				return app
			},
			AfterTestFunc: func(t testing.TB, _ *tests.TestApp, res *http.Response) {
				for key, value := range headers {
					if got := res.Header.Get(key); got != value {
						t.Errorf("%s: got %q, want %q", key, got, value)
					}
				}
			},
		}
	}

	staleAsset := get("an asset from an older build 404s instead of getting the app", "/assets/index-old0.js",
		http.StatusNotFound, nil, map[string]string{"Cache-Control": ""})
	staleAsset.NotExpectedContent = []string{"<html>"}

	scenarios := []tests.ApiScenario{
		get("a deep link gets the app, revalidated on every load", "/trails/abc", http.StatusOK,
			[]string{"bikemap"}, map[string]string{"Cache-Control": "no-cache"}),
		get("a hashed asset is cached for good", "/assets/index-abc1.js", http.StatusOK,
			[]string{"console.log"}, map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}),
		staleAsset,
		get("an unknown API path stays a JSON 404", "/api/nope", http.StatusNotFound,
			[]string{`"status":404`}, map[string]string{"Content-Type": "application/json"}),
	}
	for _, s := range scenarios {
		s.Test(t)
	}
}
