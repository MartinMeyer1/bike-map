// Unit tests for OrchestrationService, the glue between trail changes, the
// tile generator and the tile cache. The generator is replaced by
// fakeGenerator so that the cache invalidation and regeneration logic can be
// tested alone; the same scenarios against the real one live in
// mvt_generator_sqlite_test.go.
package services

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bike-map/entities"
	"bike-map/interfaces"
)

// fakeGenerator is an in-memory MVTGenerator. A tile's content is the sorted,
// comma-joined list of trail ids on it, which is enough to tell from the cache
// alone whether a trail is (still) being served.
type fakeGenerator struct {
	mu     sync.Mutex
	trails map[string][]entities.TileCoordinates

	// beforeReturn, when set, runs after GetTile has read the trail state but
	// before it returns. Tests use it to hold a generation in flight.
	beforeReturn func(c entities.TileCoordinates)
}

func newFakeGenerator() *fakeGenerator {
	return &fakeGenerator{trails: map[string][]entities.TileCoordinates{}}
}

func (f *fakeGenerator) put(id string, tiles ...entities.TileCoordinates) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trails[id] = tiles
}

func (f *fakeGenerator) GetTile(ctx context.Context, c entities.TileCoordinates) ([]byte, error) {
	if err := ctx.Err(); err != nil { // as the SQLite generator
		return nil, err
	}
	f.mu.Lock()
	var ids []string
	for id, tiles := range f.trails {
		if slices.Contains(tiles, c) {
			ids = append(ids, id)
		}
	}
	hook := f.beforeReturn
	f.mu.Unlock()

	slices.Sort(ids)
	if hook != nil {
		hook(c)
	}
	return []byte(strings.Join(ids, ",")), nil
}

func (f *fakeGenerator) GetTrailTiles(_ context.Context, id string) ([]entities.TileCoordinates, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.trails[id]), nil
}

func (f *fakeGenerator) DeleteTrail(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.trails, id)
	return nil
}

func (f *fakeGenerator) ClearAllTrails(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trails = map[string][]entities.TileCoordinates{}
	return nil
}

func (f *fakeGenerator) CreateTrail(context.Context, entities.Trail) error { return nil }
func (f *fakeGenerator) UpdateTrail(context.Context, entities.Trail) error { return nil }
func (f *fakeGenerator) GetMinZoom() int                                   { return 6 }
func (f *fakeGenerator) GetMaxZoom() int                                   { return 12 }
func (f *fakeGenerator) Close() error                                      { return nil }

var _ interfaces.MVTGenerator = (*fakeGenerator)(nil)

func newTestOrchestration(t *testing.T, gen *fakeGenerator) (*OrchestrationService, *MVTMemoryStorage) {
	t.Helper()
	cache := NewMVTService()
	o := NewOrchestrationService(gen, nil, cache, nil, SnapshotConfig{})
	cache.SetTileRequester(o)
	t.Cleanup(o.Stop)
	return o, cache
}

// served returns what a client would get for the tile right now.
func served(t *testing.T, cache *MVTMemoryStorage, c entities.TileCoordinates) string {
	t.Helper()
	data, err := cache.GetTile(context.Background(), c)
	if err != nil {
		t.Fatalf("GetTile(%v): %v", c, err)
	}
	return string(data)
}

func waitForQueuesToDrain(t *testing.T, o *OrchestrationService) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(o.backgroundQueue) > 0 || len(o.priorityQueue) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("tile queues did not drain")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The worker may still be finishing the last tile it dequeued.
	time.Sleep(20 * time.Millisecond)
}

var (
	tileA = entities.TileCoordinates{Z: 12, X: 2127, Y: 1450}
	tileB = entities.TileCoordinates{Z: 12, X: 2128, Y: 1450}
	tileC = entities.TileCoordinates{Z: 12, X: 2129, Y: 1450}
)

// After a trail is deleted, its tiles stop serving it while still serving the
// other trails they hold.
func TestDeletedTrailDisappearsFromItsTiles(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("gone", tileA, tileB)
	gen.put("kept", tileB)
	o, cache := newTestOrchestration(t, gen)

	o.invalidateAndQueueTiles([]entities.TileCoordinates{tileA, tileB})
	waitForQueuesToDrain(t, o)
	if got := served(t, cache, tileB); got != "gone,kept" {
		t.Fatalf("before delete: tile B = %q", got)
	}

	if err := o.HandleTrailDeleted(context.Background(), "gone"); err != nil {
		t.Fatal(err)
	}

	if got := served(t, cache, tileA); got != "" {
		t.Errorf("tile A still serves %q after its only trail was deleted", got)
	}
	if got := served(t, cache, tileB); got != "kept" {
		t.Errorf("tile B = %q, want only the remaining trail", got)
	}
}

// When a trail's geometry changes, both its old and new tiles are refreshed:
// the old position goes blank and the new one draws the trail.
func TestMovedTrailLeavesItsOldTiles(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("trail", tileA)
	o, cache := newTestOrchestration(t, gen)

	o.invalidateAndQueueTiles([]entities.TileCoordinates{tileA})
	waitForQueuesToDrain(t, o)

	// HandleTrailUpdated needs PocketBase to re-read the GPX, so reproduce its
	// steps directly: old tiles, move, new tiles, invalidate the union.
	oldTiles, _ := gen.GetTrailTiles(context.Background(), "trail")
	gen.put("trail", tileC)
	newTiles, _ := gen.GetTrailTiles(context.Background(), "trail")
	o.invalidateAndQueueTiles(mergeTiles(oldTiles, newTiles))

	if got := served(t, cache, tileA); got != "" {
		t.Errorf("old tile still serves %q after the trail moved away", got)
	}
	if got := served(t, cache, tileC); got != "trail" {
		t.Errorf("new tile = %q, want the moved trail", got)
	}
}

// A tile whose generation started before a delete must not end up cached as
// valid with the pre-delete content.
func TestDeleteDuringInFlightGenerationLeavesNoGhost(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("ghost", tileA)
	o, cache := newTestOrchestration(t, gen)

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	gen.beforeReturn = func(c entities.TileCoordinates) {
		once.Do(func() {
			close(started)
			<-release
		})
	}

	o.invalidateAndQueueTiles([]entities.TileCoordinates{tileA})
	<-started // worker has read "ghost" from the generator and is about to store it

	if err := o.HandleTrailDeleted(context.Background(), "ghost"); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitForQueuesToDrain(t, o)

	if got := served(t, cache, tileA); got != "" {
		t.Errorf("tile serves deleted trail %q: stale in-flight generation was cached as valid", got)
	}
}

// mergeTiles (old + new tiles of an updated trail) drops duplicates and keeps
// first-seen order.
func TestMergeTilesDeduplicatesAndKeepsOrder(t *testing.T) {
	got := mergeTiles(
		[]entities.TileCoordinates{tileA, tileB},
		[]entities.TileCoordinates{tileB, tileC, tileA},
	)
	want := []entities.TileCoordinates{tileA, tileB, tileC}
	if !slices.Equal(got, want) {
		t.Errorf("mergeTiles = %v, want %v", got, want)
	}
	if got := mergeTiles(nil, nil); len(got) != 0 {
		t.Errorf("mergeTiles(nil, nil) = %v, want empty", got)
	}
}

// staleArchive records whether the trail archive was told to rebuild.
type staleArchive struct{ invalidated atomic.Bool }

func (a *staleArchive) Invalidate()                    { a.invalidated.Store(true) }
func (a *staleArchive) Snapshot(context.Context) error { return nil }

// TestTrailChangesMakeTheOfflineArchiveStale guarantees an edit reaches the
// offline file: whatever invalidates a trail's tiles also marks the archive
// for rebuild, so a deleted trail does not live on offline.
func TestTrailChangesMakeTheOfflineArchiveStale(t *testing.T) {
	gen := newFakeGenerator()
	gen.put("gone", tileA)
	archive := &staleArchive{}
	o := NewOrchestrationService(gen, nil, NewMVTService(), archive, SnapshotConfig{})
	t.Cleanup(o.Stop)

	if err := o.HandleTrailDeleted(context.Background(), "gone"); err != nil {
		t.Fatal(err)
	}
	if !archive.invalidated.Load() {
		t.Error("deleting a trail left the offline archive as it was")
	}
}
