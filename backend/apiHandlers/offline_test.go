package apiHandlers

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bike-map/pmtiles"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// planetHost serves the reference archive (z0-3) like a static host.
func planetHost(t testing.TB) string {
	t.Helper()
	archive, err := os.ReadFile("../pmtiles/testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(archive))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/planet.pmtiles"
}

var generous = OfflineLimits{
	Extract: pmtiles.Limits{MaxTiles: math.MaxInt, MaxBytes: math.MaxInt64},
	Slots:   2, PerHour: 10, Timeout: time.Minute,
}

// offlineApp is a test app with one user and the offline routes.
func offlineApp(t testing.TB, sources map[string]OfflineSource, limits OfflineLimits) (*tests.TestApp, string) {
	t.Helper()
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatal(err)
	}
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		t.Fatal(err)
	}
	user := core.NewRecord(users)
	user.SetEmail("rider@example.com")
	user.SetPassword("1234567890")
	if err := app.Save(user); err != nil {
		t.Fatal(err)
	}
	token, err := user.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	h := NewOfflineHandler(sources, limits)
	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		h.SetupRoutes(e)
		return e.Next()
	})
	return app, token
}

// TestOfflineExtractEndpoint guarantees who may extract and how each
// failure answers: the client tells "try a smaller area" (422) from "try
// later" (429, 503) from "the source is down" (502).
func TestOfflineExtractEndpoint(t *testing.T) {
	planet := planetHost(t)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()
	sources := map[string]OfflineSource{
		"osm":    func(context.Context) (string, error) { return planet, nil },
		"broken": func(context.Context) (string, error) { return broken.URL, nil },
	}
	const area = "/api/offline/osm.pmtiles?bbox=6.9,45.9,7.6,46.3"

	for _, c := range []struct {
		name    string
		url     string
		signed  bool
		limits  OfflineLimits
		status  int
		headers map[string]string
	}{
		{name: "anonymous", url: area, status: http.StatusUnauthorized},
		{name: "unknown source", url: "/api/offline/nope.pmtiles?bbox=6.9,45.9,7.6,46.3", signed: true, status: http.StatusNotFound},
		{name: "bad bbox", url: "/api/offline/osm.pmtiles?bbox=7.6,45.9,6.9,46.3", signed: true, status: http.StatusBadRequest},
		{name: "extract", url: area, signed: true, status: http.StatusOK, headers: map[string]string{
			"Content-Type": "application/vnd.pmtiles", "Cache-Control": "no-store",
		}},
		{name: "area too large", url: area, signed: true, status: http.StatusUnprocessableEntity,
			limits: OfflineLimits{Extract: pmtiles.Limits{MaxTiles: 3, MaxBytes: math.MaxInt64}, Slots: 1, PerHour: 1, Timeout: time.Minute}},
		{name: "hourly quota used", url: area, signed: true, status: http.StatusTooManyRequests,
			limits: OfflineLimits{Extract: generous.Extract, Slots: 1, PerHour: 0, Timeout: time.Minute}, headers: map[string]string{"Retry-After": "3600"}},
		{name: "server busy", url: area, signed: true, status: http.StatusServiceUnavailable,
			limits: OfflineLimits{Extract: generous.Extract, Slots: 0, PerHour: 1, Timeout: time.Minute}, headers: map[string]string{"Retry-After": "60"}},
		{name: "source down", url: "/api/offline/broken.pmtiles?bbox=6.9,45.9,7.6,46.3", signed: true, status: http.StatusBadGateway},
	} {
		limits := c.limits
		if limits.Timeout == 0 {
			limits = generous
		}
		var token string
		headers := map[string]string{}
		(&tests.ApiScenario{
			Name:           c.name,
			Method:         http.MethodGet,
			URL:            c.url,
			Headers:        headers, // filled once the app, and so the user, exists
			ExpectedStatus: c.status,
			ExpectedContent: func() []string {
				if c.status == http.StatusOK {
					return []string{"PMTiles"}
				}
				return []string{`"message"`}
			}(),
			TestAppFactory: func(t testing.TB) *tests.TestApp {
				app, tok := offlineApp(t, sources, limits)
				token = tok
				return app
			},
			BeforeTestFunc: func(t testing.TB, _ *tests.TestApp, _ *core.ServeEvent) {
				if c.signed {
					headers["Authorization"] = token
				}
			},
			AfterTestFunc: func(t testing.TB, _ *tests.TestApp, res *http.Response) {
				for k, v := range c.headers {
					if got := res.Header.Get(k); got != v {
						t.Errorf("%s: got %q, want %q", k, got, v)
					}
				}
				if c.status == http.StatusOK && res.Header.Get("Content-Length") == "" {
					t.Error("no Content-Length: the client could not show progress")
				}
			},
		}).Test(t)
	}
}

// TestOfflineExtractGivesUpOnAStalledSource guarantees a source that never
// answers costs at most the timeout, then frees its slot.
func TestOfflineExtractGivesUpOnAStalledSource(t *testing.T) {
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer stalled.Close()

	limits := generous
	limits.Slots, limits.Timeout = 1, 200*time.Millisecond
	h := NewOfflineHandler(map[string]OfflineSource{
		"osm": func(context.Context) (string, error) { return stalled.URL, nil },
	}, limits)

	start := time.Now()
	status, _ := h.extract(context.Background(), "user", "osm", "6.9,45.9,7.6,46.3", httptest.NewRecorder())
	if status != http.StatusBadGateway {
		t.Errorf("status %d, want 502", status)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("took %s, want about the timeout", elapsed)
	}
	if release, err := h.gate.acquire("user"); err != nil {
		t.Errorf("slot still taken after the timeout: %v", err)
	} else {
		release()
	}
}

// TestExtractGateLimits guarantees the anti-spam rules: a bounded number of
// extracts server-wide, one at a time per user, and an hourly quota per user.
func TestExtractGateLimits(t *testing.T) {
	now := time.Now()
	g := newExtractGate(2, 3)
	g.now = func() time.Time { return now }

	releaseA, err := g.acquire("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.acquire("a"); !errors.Is(err, errUserBusy) {
		t.Errorf("second extract of the same user: got %v, want errUserBusy", err)
	}
	releaseB, err := g.acquire("b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.acquire("c"); !errors.Is(err, errServerBusy) {
		t.Errorf("extract past the server-wide slots: got %v, want errServerBusy", err)
	}
	releaseA()
	releaseA() // a second release must not free someone else's slot
	releaseB()

	// Refusals cost nothing; "a" started 1 extract, 2 more fit in the hour.
	for range 2 {
		if r, err := g.acquire("a"); err != nil {
			t.Errorf("extract within the quota: %v", err)
		} else {
			r()
		}
	}
	if _, err := g.acquire("a"); !errors.Is(err, errQuota) {
		t.Errorf("fourth extract within the hour: got %v, want errQuota", err)
	}
	now = now.Add(time.Hour + time.Second)
	if r, err := g.acquire("a"); err != nil {
		t.Errorf("extract an hour later: %v", err)
	} else {
		r()
	}
}

// TestExtractGateUnderConcurrency guarantees the server-wide limit holds when
// many users ask at the same instant (run with -race).
func TestExtractGateUnderConcurrency(t *testing.T) {
	g := newExtractGate(3, 100)
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := g.acquire("user" + strconv.Itoa(i))
			if err != nil {
				return
			}
			n := running.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			time.Sleep(time.Millisecond)
			running.Add(-1)
			release()
		}()
	}
	wg.Wait()
	if p := peak.Load(); p > 3 {
		t.Errorf("%d extracts at once, limit 3", p)
	}
}

// fixedArchive is a trail archive built once, or not yet.
type fixedArchive struct {
	data []byte
	etag string
}

func (a fixedArchive) Current() ([]byte, string, time.Time, bool) {
	return a.data, a.etag, time.Unix(1_700_000_000, 0), a.data != nil
}

// TestTrailArchiveEndpoint guarantees the offline trail file is public like
// the tiles, tells the client when its copy is current (304, so checking
// costs nothing) and resumes interrupted downloads (Range).
func TestTrailArchiveEndpoint(t *testing.T) {
	built := fixedArchive{data: []byte("PMTiles archive bytes"), etag: `"v7"`}
	for _, c := range []struct {
		name    string
		archive fixedArchive
		headers map[string]string
		status  int
		body    []string
	}{
		{name: "not built yet", archive: fixedArchive{}, status: http.StatusServiceUnavailable, body: []string{`"message"`}},
		{name: "download", archive: built, status: http.StatusOK, body: []string{"PMTiles archive bytes"}},
		{name: "copy is current", archive: built, headers: map[string]string{"If-None-Match": `"v7"`}, status: http.StatusNotModified},
		{name: "copy is stale", archive: built, headers: map[string]string{"If-None-Match": `"v6"`}, status: http.StatusOK, body: []string{"PMTiles archive bytes"}},
		{name: "resume", archive: built, headers: map[string]string{"Range": "bytes=8-"}, status: http.StatusPartialContent, body: []string{"archive bytes"}},
	} {
		(&tests.ApiScenario{
			Name:            c.name,
			Method:          http.MethodGet,
			URL:             "/api/offline/trails.pmtiles",
			Headers:         c.headers,
			ExpectedStatus:  c.status,
			ExpectedContent: c.body,
			TestAppFactory: func(t testing.TB) *tests.TestApp {
				app, err := tests.NewTestApp()
				if err != nil {
					t.Fatal(err)
				}
				h := NewTrailArchiveHandler(c.archive)
				app.OnServe().BindFunc(func(e *core.ServeEvent) error {
					h.SetupRoutes(e)
					return e.Next()
				})
				return app
			},
			AfterTestFunc: func(t testing.TB, _ *tests.TestApp, res *http.Response) {
				if c.archive.data == nil {
					return
				}
				if got := res.Header.Get("ETag"); got != `"v7"` {
					t.Errorf("ETag: got %q", got)
				}
				if got := res.Header.Get("Cache-Control"); got != "no-cache" {
					t.Errorf("Cache-Control: got %q, want no-cache (revalidate with the ETag)", got)
				}
			},
		}).Test(t)
	}
}
