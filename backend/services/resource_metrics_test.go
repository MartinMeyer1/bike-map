package services

import (
	"os"
	"path/filepath"
	"testing"

	"bike-map/telemetry/telemetrytest"

	"go.opentelemetry.io/otel/attribute"
)

// TestStorageIsGauged guarantees the disk of the data dir (free, total),
// the size of both databases and of the stored files are reported: a full
// disk stops uploads and backups, and the dashboards alert on it.
func TestStorageIsGauged(t *testing.T) {
	app := newAccessTestApp(t)
	tileIndex := filepath.Join(t.TempDir(), "tiles.db")
	gen, err := NewMVTGeneratorSQLite(tileIndex)
	if err != nil {
		t.Fatal(err)
	}
	defer gen.Close()
	m := telemetrytest.NewMetrics(t)
	reg, err := RegisterGauges(app, NewMVTService(), tileIndex)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Unregister()

	total, _ := m.Gauge(t, "bikemap.disk.total")
	free, _ := m.Gauge(t, "bikemap.disk.free")
	if total <= 0 || free <= 0 || free > total {
		t.Errorf("disk free %v of %v", free, total)
	}

	main, _ := os.Stat(filepath.Join(app.DataDir(), "data.db"))
	if got, _ := m.Gauge(t, "bikemap.db.size", attribute.String("db", "pocketbase")); got < float64(main.Size()) {
		t.Errorf("pocketbase db %v bytes, the file alone has %d", got, main.Size())
	}
	index, _ := os.Stat(tileIndex)
	if got, _ := m.Gauge(t, "bikemap.db.size", attribute.String("db", "tile_index")); got < float64(index.Size()) {
		t.Errorf("tile index %v bytes, the file alone has %d", got, index.Size())
	}

	before, ok := m.Gauge(t, "bikemap.storage.size")
	if !ok || before <= 0 {
		t.Fatalf("stored files: %v bytes", before)
	}
	newTrail(t, app, "another00000001", editorID, true)
	// PocketBase writes a metadata file (.attrs) next to each upload: it
	// takes disk space too.
	if after, _ := m.Gauge(t, "bikemap.storage.size"); after-before < float64(len(testGPX)) {
		t.Errorf("a GPX of %d bytes added %v bytes", len(testGPX), after-before)
	}
}
