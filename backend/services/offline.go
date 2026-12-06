package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"bike-map/apiHandlers"
	"bike-map/config"
	"bike-map/pmtiles"
)

// Offline extracts come from public planet archives; see docs/offline-maps.md.
const (
	protomapsBuildList = "https://build-metadata.protomaps.dev/builds.json"
	protomapsBuilds    = "https://build.protomaps.com/"
	mapterhornPlanet   = "https://download.mapterhorn.com/planet.pmtiles"
)

// offlineLimits: a 55×45 km area is ~40 MB of base map and ~17 MB of
// terrain. Nothing is written to disk; memory is bounded per extract.
var offlineLimits = apiHandlers.OfflineLimits{
	Extract: pmtiles.Limits{MaxTiles: 50_000, MaxBytes: 300 << 20},
	Slots:   3,
	PerHour: 10,
	Timeout: 10 * time.Minute,
}

// buildListTimeout bounds the lookup of the newest build, made under a lock
// every extract of the base map waits on.
var buildListTimeout = 10 * time.Second

func offlineSources(client *http.Client, cfg config.OfflineConfig) map[string]apiHandlers.OfflineSource {
	osm := protomapsSource(client, protomapsBuildList, protomapsBuilds)
	if cfg.OSMURL != "" {
		osm = fixedSource(cfg.OSMURL)
	}
	return map[string]apiHandlers.OfflineSource{
		"osm": osm,
		"dem": fixedSource(cmp.Or(cfg.DEMURL, mapterhornPlanet)),
	}
}

func fixedSource(url string) apiHandlers.OfflineSource {
	return func(context.Context) (string, error) { return url, nil }
}

// protomapsSource resolves the newest Protomaps daily build. Builds are
// deleted after a week, so the name is looked up, and cached for a while.
func protomapsSource(client *http.Client, listURL, base string) apiHandlers.OfflineSource {
	var mu sync.Mutex
	var url string
	var fetched time.Time

	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if url != "" && time.Since(fetched) < 6*time.Hour {
			return url, nil
		}
		listCtx, cancel := context.WithTimeout(ctx, buildListTimeout)
		defer cancel()
		newest, err := newestProtomapsBuild(listCtx, client, listURL)
		if err != nil {
			if url != "" {
				return url, nil // the cached build lives a week
			}
			return "", err
		}
		url, fetched = base+newest, time.Now()
		return url, nil
	}
}

func newestProtomapsBuild(ctx context.Context, client *http.Client, listURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("build list: %s", resp.Status)
	}
	var builds []struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&builds); err != nil {
		return "", fmt.Errorf("build list: %w", err)
	}
	if len(builds) == 0 {
		return "", errors.New("build list is empty")
	}
	// Keys are dates (20261206.pmtiles): the greatest is the newest.
	newest := builds[0].Key
	for _, b := range builds[1:] {
		newest = max(newest, b.Key)
	}
	return newest, nil
}
