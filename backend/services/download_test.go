package services

import (
	"compress/gzip"
	"io"
	"net/http"
	"testing"

	"bike-map/apiHandlers"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// TestGPXDownloadsAreCompressed guarantees a trail's GPX, which the
// elevation profile downloads at every trail opened, comes gzipped to the
// clients that accept it, with the same content as uncompressed, and plain
// to the others.
func TestGPXDownloadsAreCompressed(t *testing.T) {
	download := func(name string, headers map[string]string, check func(testing.TB, *http.Response) string) string {
		var body string
		s := tests.ApiScenario{
			Name: name, Method: http.MethodGet, Headers: headers,
			ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
			TestAppFactory: newAccessTestApp,
			BeforeTestFunc: func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
				apiHandlers.CompressGPXDownloads(e)
			},
			AfterTestFunc: func(t testing.TB, app *tests.TestApp, res *http.Response) {
				body = check(t, res)
			},
		}
		// The file name is random: ask the fixture for it once the app exists.
		app := newAccessTestApp(t)
		trail, err := app.FindRecordById("trails", riddenTrailID)
		if err != nil {
			t.Fatal(err)
		}
		s.URL = "/api/files/trails/" + riddenTrailID + "/" + trail.GetString("file")
		s.TestAppFactory = func(testing.TB) *tests.TestApp { return app }
		s.Test(t)
		return body
	}

	plain := download("without gzip", nil, func(t testing.TB, res *http.Response) string {
		if enc := res.Header.Get("Content-Encoding"); enc != "" {
			t.Errorf("Content-Encoding %q for a client that does not accept gzip", enc)
		}
		b, _ := io.ReadAll(res.Body)
		return string(b)
	})
	gzipped := download("with gzip", map[string]string{"Accept-Encoding": "gzip"}, func(t testing.TB, res *http.Response) string {
		if enc := res.Header.Get("Content-Encoding"); enc != "gzip" {
			t.Fatalf("Content-Encoding %q, want gzip", enc)
		}
		r, err := gzip.NewReader(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	})
	if plain == "" || gzipped != plain {
		t.Errorf("gzipped download:\n%s\nplain download:\n%s", gzipped, plain)
	}
}
