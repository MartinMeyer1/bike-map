package apiHandlers

import (
	"context"
	"net/http"
	"testing"

	"bike-map/entities"
	"bike-map/interfaces"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// oneTrailTiles holds a single non-empty tile; every other tile is empty.
type oneTrailTiles struct {
	interfaces.MVTCache
}

func (oneTrailTiles) GetTile(_ context.Context, c entities.TileCoordinates) ([]byte, error) {
	if c == (entities.TileCoordinates{Z: 12, X: 2133, Y: 1453}) {
		return []byte("mvt"), nil
	}
	return nil, nil
}
func (oneTrailTiles) GetMinZoom() int { return 6 }
func (oneTrailTiles) GetMaxZoom() int { return 18 }

// TestTilesAreCacheableEvenWhenEmpty guarantees the browser may cache every
// tile, empty ones included. Past the source's max zoom MapLibre re-requests
// the same z12 tile at each zoom level; an uncacheable empty tile sent every
// one of those requests back to the server.
func TestTilesAreCacheableEvenWhenEmpty(t *testing.T) {
	tile := func(name, url string, status int, expected []string) tests.ApiScenario {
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
					NewMVTHandler(oneTrailTiles{}).SetupRoutes(e)
					return e.Next()
				})
				return app
			},
			AfterTestFunc: func(t testing.TB, _ *tests.TestApp, res *http.Response) {
				if got := res.Header.Get("Cache-Control"); got != "public, max-age=86400" {
					t.Errorf("Cache-Control: got %q", got)
				}
			},
		}
	}

	for _, s := range []tests.ApiScenario{
		tile("a tile with a trail", "/api/tiles/12/2133/1453.mvt", http.StatusOK, []string{"mvt"}),
		tile("an empty tile", "/api/tiles/12/2134/1453.mvt", http.StatusNoContent, nil),
	} {
		s.Test(t)
	}
}
