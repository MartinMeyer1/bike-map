package services

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"bike-map/utils"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"github.com/paulmach/orb"
)

// fakeDEM is an elevation model where the ground rises 100 m per 0.01° of
// latitude from 1000 m at 46.5°, or that fails.
type fakeDEM struct {
	calls  atomic.Int32
	err    error
	during func() // runs during each lookup
}

func (f *fakeDEM) Elevations(_ context.Context, points []orb.Point) ([]float64, error) {
	f.calls.Add(1)
	if f.during != nil {
		f.during()
	}
	if f.err != nil {
		return nil, f.err
	}
	out := make([]float64, len(points))
	for i, p := range points {
		out[i] = 1000 + (p.Lat()-46.5)*10000
	}
	return out, nil
}

// withFakeDEM is testGPX as the backend should store it: its track
// elevations from fakeDEM, and marked.
func withFakeDEM(t testing.TB, gpx string) string {
	t.Helper()
	points, err := utils.TrackPoints([]byte(gpx))
	if err != nil {
		t.Fatal(err)
	}
	elevations, _ := (&fakeDEM{}).Elevations(context.Background(), points)
	out, err := utils.SetTrackElevations([]byte(gpx), elevations)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// newDEMTestApp is the test app with elevations looked up in dem.
func newDEMTestApp(dem ElevationSource) func(testing.TB) *tests.TestApp {
	return func(t testing.TB) *tests.TestApp {
		app := newTestApp(t, nil)
		NewHookManagerService(NewAuthService(nil), nil, dem).SetupAllHooks(app)
		return app
	}
}

func storedGPX(t testing.TB, app core.App, trailID string) string {
	t.Helper()
	trail, err := app.FindRecordById("trails", trailID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := readGPXFromPocketBase(app, trail, trail.GetString("file"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The GPX of the last trail created.
func lastStoredGPX(t testing.TB, app core.App) string {
	t.Helper()
	trails, err := app.FindRecordsByFilter("trails", "", "-created", 1, 0)
	if err != nil || len(trails) != 1 {
		t.Fatal(err)
	}
	return storedGPX(t, app, trails[0].Id)
}

// TestUploadedGPXGetsElevationsFromTheDEM guarantees a GPX uploaded with a
// new trail, or to replace a trail's file, is stored with the elevations of
// the elevation model, not those of the device that recorded it.
func TestUploadedGPXGetsElevationsFromTheDEM(t *testing.T) {
	dem := &fakeDEM{}
	body, headers := trailUpload(editorID, testGPX)
	s := scenario(tests.ApiScenario{
		Name: "create", Method: http.MethodPost, URL: "/api/collections/trails/records",
		Body: body, Headers: headers, ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, _ *http.Response) {
			if got, want := lastStoredGPX(t, app), withFakeDEM(t, testGPX); got != want {
				t.Errorf("stored:\n%s\nwant:\n%s", got, want)
			}
		},
	}, editorID)
	s.TestAppFactory = newDEMTestApp(dem)
	s.Test(t)

	body, headers = multipartBody(map[string]string{"name": "renamed"}, testGPX)
	s = scenario(tests.ApiScenario{
		Name: "replace the file", Method: http.MethodPatch, URL: "/api/collections/trails/records/" + riddenTrailID,
		Body: body, Headers: headers, ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, _ *http.Response) {
			if got, want := storedGPX(t, app, riddenTrailID), withFakeDEM(t, testGPX); got != want {
				t.Errorf("stored:\n%s\nwant:\n%s", got, want)
			}
		},
	}, editorID)
	s.TestAppFactory = newDEMTestApp(dem)
	s.Test(t)
}

// TestUploadKeepsTheGPXWhenTheDEMFails guarantees an upload still succeeds
// when the elevation model cannot be reached, with the file as uploaded,
// unmarked so that the startup pass sets its elevations later.
func TestUploadKeepsTheGPXWhenTheDEMFails(t *testing.T) {
	body, headers := trailUpload(editorID, testGPX)
	s := scenario(tests.ApiScenario{
		Name: "create", Method: http.MethodPost, URL: "/api/collections/trails/records",
		Body: body, Headers: headers, ExpectedStatus: http.StatusOK, ExpectedContent: []string{""},
		AfterTestFunc: func(t testing.TB, app *tests.TestApp, _ *http.Response) {
			if got := lastStoredGPX(t, app); got != testGPX {
				t.Errorf("stored:\n%s\nwant the upload:\n%s", got, testGPX)
			}
		},
	}, editorID)
	s.TestAppFactory = newDEMTestApp(&fakeDEM{err: errors.New("unreachable")})
	s.Test(t)
}

// TestEditingATrailLeavesItsGPXAlone guarantees an edit that does not
// replace the file neither looks elevations up nor touches the file.
func TestEditingATrailLeavesItsGPXAlone(t *testing.T) {
	dem := &fakeDEM{}
	s := jsonRequest("rename", http.MethodPatch, "/api/collections/trails/records/"+riddenTrailID,
		`{"name":"renamed"}`, editorID, http.StatusOK)
	s.TestAppFactory = newDEMTestApp(dem)
	s.AfterTestFunc = func(t testing.TB, app *tests.TestApp, _ *http.Response) {
		if got := storedGPX(t, app, riddenTrailID); got != testGPX {
			t.Errorf("stored:\n%s\nwant it unchanged:\n%s", got, testGPX)
		}
		if n := dem.calls.Load(); n != 0 {
			t.Errorf("%d elevation lookups, want none", n)
		}
	}
	s.Test(t)
}

// TestStoredTrailsGetElevationsFromTheDEM guarantees the startup pass sets
// the elevations of every stored GPX not marked yet, and only of those,
// leaving the rest of each trail (name, owner, ridden) as it was.
func TestStoredTrailsGetElevationsFromTheDEM(t *testing.T) {
	app := newTestApp(t, nil)
	marked := withFakeDEM(t, testGPX)
	file, err := filesystem.NewFileFromBytes([]byte(marked), "marked.gpx")
	if err != nil {
		t.Fatal(err)
	}
	newRecord(t, app, "trails", "marked000000001", map[string]any{
		"name": "marked", "level": "S1", "owner": otherEditorID, "ridden": true, "file": file,
	})
	dem := &fakeDEM{}

	SetDEMElevationsOfStoredTrails(context.Background(), app, dem)

	for _, id := range []string{riddenTrailID, draftTrailID, "marked000000001"} {
		if got := storedGPX(t, app, id); got != marked {
			t.Errorf("%s stored:\n%s\nwant:\n%s", id, got, marked)
		}
	}
	if n := dem.calls.Load(); n != 2 {
		t.Errorf("%d elevation lookups, want 2: the marked trail is skipped", n)
	}
	for id, want := range map[string]struct {
		owner  string
		ridden bool
	}{riddenTrailID: {editorID, true}, draftTrailID: {editorID, false}} {
		trail, err := app.FindRecordById("trails", id)
		if err != nil {
			t.Fatal(err)
		}
		if trail.GetString("name") != id || trail.GetString("owner") != want.owner || trail.GetBool("ridden") != want.ridden {
			t.Errorf("%s is now %v", id, trail.FieldsData())
		}
	}
}

// TestStoredTrailsAreLeftForLaterWhenTheDEMFails guarantees a failed
// lookup leaves the stored GPX as it was and unmarked, so that the next
// startup tries again.
func TestStoredTrailsAreLeftForLaterWhenTheDEMFails(t *testing.T) {
	app := newTestApp(t, nil)

	SetDEMElevationsOfStoredTrails(context.Background(), app, &fakeDEM{err: errors.New("unreachable")})
	if got := storedGPX(t, app, riddenTrailID); got != testGPX {
		t.Fatalf("stored:\n%s\nwant it unchanged", got)
	}

	SetDEMElevationsOfStoredTrails(context.Background(), app, &fakeDEM{})
	if got, want := storedGPX(t, app, riddenTrailID), withFakeDEM(t, testGPX); got != want {
		t.Errorf("stored:\n%s\nwant:\n%s", got, want)
	}
}

// TestStoredTrailReplacedDuringTheLookupKeepsTheNewFile guarantees the
// startup pass never overwrites a GPX uploaded while it looked up the
// elevations of the previous one.
func TestStoredTrailReplacedDuringTheLookupKeepsTheNewFile(t *testing.T) {
	app := newTestApp(t, nil)
	newer := strings.Replace(testGPX, `lon="6.6100"`, `lon="6.6200"`, 1)
	replaced := false
	dem := &fakeDEM{during: func() {
		if replaced {
			return
		}
		replaced = true
		trail, err := app.FindRecordById("trails", riddenTrailID)
		if err != nil {
			t.Fatal(err)
		}
		file, _ := filesystem.NewFileFromBytes([]byte(newer), "newer.gpx")
		trail.Set("file", file)
		if err := app.Save(trail); err != nil {
			t.Fatal(err)
		}
	}}

	SetDEMElevationsOfStoredTrails(context.Background(), app, dem)
	if got := storedGPX(t, app, riddenTrailID); got != newer {
		t.Errorf("stored:\n%s\nwant the file uploaded meanwhile:\n%s", got, newer)
	}
}
