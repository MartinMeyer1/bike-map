package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestProtomapsSourceUsesTheNewestBuild guarantees extracts read the newest
// daily build (older ones are deleted after a week, so a stale name breaks
// extracts), and that the build list is fetched once, not per extract.
func TestProtomapsSourceUsesTheNewestBuild(t *testing.T) {
	var requests atomic.Int32
	index := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Write([]byte(`[{"key":"20261204.pmtiles"},{"key":"20261206.pmtiles"},{"key":"20261205.pmtiles"}]`))
	}))
	defer index.Close()

	source := protomapsSource(http.DefaultClient, index.URL, "https://builds.example/")
	for range 2 {
		url, err := source(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if url != "https://builds.example/20261206.pmtiles" {
			t.Errorf("got %s", url)
		}
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("build list fetched %d times", n)
	}
}

// TestProtomapsSourceGivesUpOnAHungBuildList guarantees a build list that
// never answers fails the extract quickly: the lookup holds a lock, so a
// hang would hold every base map extract for their whole timeout.
func TestProtomapsSourceGivesUpOnAHungBuildList(t *testing.T) {
	defer func(d time.Duration) { buildListTimeout = d }(buildListTimeout)
	buildListTimeout = 50 * time.Millisecond

	hung := make(chan struct{})
	index := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hung:
		case <-r.Context().Done():
		}
	}))
	defer index.Close()
	defer close(hung)

	source := protomapsSource(http.DefaultClient, index.URL, "https://builds.example/")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := source(ctx); err == nil {
		t.Fatal("resolved a source from a build list that never answered")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("gave up after %s", d)
	}
}

// TestExtractLimitsMatchTheAreaPicker guarantees the area picker
// (frontend/src/offline/size.ts) refuses exactly what the server refuses:
// a picker allowing more lets riders choose areas that fail with a 422.
func TestExtractLimitsMatchTheAreaPicker(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "offline", "size.ts"))
	if err != nil {
		t.Fatal(err)
	}
	find := func(pattern string) int64 {
		m := regexp.MustCompile(pattern).FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s not found in size.ts", pattern)
		}
		n, _ := strconv.ParseInt(strings.ReplaceAll(string(m[1]), "_", ""), 10, 64)
		return n
	}
	tiles := find(`const MAX_TILES = ([\d_]+);`)
	bytes := find(`const MAX_BYTES = (\d+) \* 2 \*\* 20;`) << 20

	if got := offlineLimits.Extract; int64(got.MaxTiles) != tiles || got.MaxBytes != bytes {
		t.Errorf("picker %d tiles / %d bytes, server %d tiles / %d bytes", tiles, bytes, got.MaxTiles, got.MaxBytes)
	}
}
