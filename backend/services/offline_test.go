package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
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
