package services

import (
	"context"
	"path/filepath"
	"testing"
)

// TestHealthChecksSeeTheDatabaseAndTheTileIndex guarantees the health
// checks pass on a working backend and that a tile index that cannot be read
// fails its check: without it the map is empty.
func TestHealthChecksSeeTheDatabaseAndTheTileIndex(t *testing.T) {
	app := newAccessTestApp(t)
	gen, err := NewMVTGeneratorSQLite(filepath.Join(t.TempDir(), "tiles.db"))
	if err != nil {
		t.Fatal(err)
	}
	checks := healthChecks(app, gen)

	for _, name := range []string{"database", "tile_index"} {
		if checks[name] == nil {
			t.Fatalf("no %s check", name)
		}
		if err := checks[name](context.Background()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	gen.Close()
	if err := checks["tile_index"](context.Background()); err == nil {
		t.Error("a closed tile index passes its check")
	}
}
