package services

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"bike-map/pmtiles"
)

// archived reads back the current trail archive.
func archived(t *testing.T, a *TrailArchive) (pmtiles.Header, map[uint64][]byte, string) {
	t.Helper()
	data, etag, _, ok := a.Current()
	if !ok {
		t.Fatal("no archive built")
	}
	h, tiles, err := pmtiles.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	return h, tiles, etag
}

// TestTrailArchiveHoldsEveryTrailTile guarantees the offline file is the
// map: every non-empty tile the server would serve for any trail, at every
// zoom, byte for byte.
func TestTrailArchiveHoldsEveryTrailTile(t *testing.T) {
	g := tileDB(t)
	ctx := context.Background()
	if err := g.CreateTrail(ctx, trailOn(t, "lausanne", lausanneTrack)); err != nil {
		t.Fatal(err)
	}
	if err := g.CreateTrail(ctx, trailOn(t, "zermatt", zermattTrack)); err != nil {
		t.Fatal(err)
	}

	a := NewTrailArchive(g)
	if err := a.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	h, got, _ := archived(t, a)

	want := map[uint64][]byte{}
	for _, id := range []string{"lausanne", "zermatt"} {
		for _, c := range indexedTiles(t, g, id) {
			data, err := g.GetTile(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			want[pmtiles.TileID(uint8(c.Z), uint32(c.X), uint32(c.Y))] = data
		}
	}
	if len(got) != len(want) {
		t.Errorf("archive holds %d tiles, the server serves %d", len(got), len(want))
	}
	for id, data := range want {
		if !bytes.Equal(got[id], data) {
			t.Errorf("tile %d differs from the served one", id)
		}
	}
	if h.MinZoom != 6 || h.MaxZoom != 12 {
		t.Errorf("zooms %d-%d, want those of the tile source, 6-12", h.MinZoom, h.MaxZoom)
	}
}

// TestTrailArchiveForgetsDeletedTrails guarantees a deleted trail leaves no
// ghost in the offline file once the archive is invalidated, and that
// nothing is rebuilt while nothing changed.
func TestTrailArchiveForgetsDeletedTrails(t *testing.T) {
	g := tileDB(t)
	ctx := context.Background()
	_ = g.CreateTrail(ctx, trailOn(t, "lausanne", lausanneTrack))
	_ = g.CreateTrail(ctx, trailOn(t, "zermatt", zermattTrack))
	zermattTiles := indexedTiles(t, g, "zermatt")

	a := NewTrailArchive(g)
	if err := a.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, first := archived(t, a)
	if err := a.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, again := archived(t, a); again != first {
		t.Error("rebuilt although no trail changed")
	}

	if err := g.DeleteTrail(ctx, "zermatt"); err != nil {
		t.Fatal(err)
	}
	a.Invalidate()
	if err := a.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	_, tiles, etag := archived(t, a)
	if etag == first {
		t.Error("the ETag did not change: clients would keep the old file")
	}
	kept := indexedTiles(t, g, "lausanne")
	for _, c := range zermattTiles {
		archivedTile, ok := tiles[pmtiles.TileID(uint8(c.Z), uint32(c.X), uint32(c.Y))]
		if !slices.Contains(kept, c) {
			if ok {
				t.Errorf("deleted trail's tile %v still in the archive", c)
			}
			continue
		}
		// A low-zoom tile shared with the other trail stays, as served now.
		served, err := g.GetTile(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(archivedTile, served) {
			t.Errorf("shared tile %v still draws the deleted trail", c)
		}
	}
	if len(tiles) != len(kept) {
		t.Errorf("archive holds %d tiles, the remaining trail has %d", len(tiles), len(kept))
	}
}
