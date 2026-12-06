package pmtiles

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// TestExtractOfARealProtomapsArchive guarantees we handle a real planet
// build: testdata/protomaps-z13-15.pmtiles was cut from the Protomaps
// daily build by the go-pmtiles CLI (gzip tiles, real metadata, z13-15).
func TestExtractOfARealProtomapsArchive(t *testing.T) {
	real, err := os.ReadFile("testdata/protomaps-z13-15.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	h, want, err := Read(real)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != int(h.AddressedTiles) {
		t.Fatalf("read %d tiles, the header says %d", len(want), h.AddressedTiles)
	}

	out, err := extract(t, serve(t, &upstream{data: real, ranged: true}), Bbox{7.300, 46.100, 7.312, 46.108}, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	gotHeader, got := readArchive(t, out)
	if len(got) != len(want) {
		t.Errorf("extract holds %d tiles, want %d", len(got), len(want))
	}
	for id, content := range want {
		if !bytes.Equal(got[id], content) {
			t.Errorf("tile %d differs from the source", id)
		}
	}
	if gotHeader.TileCompression != h.TileCompression || gotHeader.TileType != h.TileType {
		t.Error("the extract must keep the tile type and compression of the source")
	}
	if _, meta, _ := bytes.Cut(out[gotHeader.MetadataOffset:], nil); len(meta) == 0 && gotHeader.MetadataLength != h.MetadataLength {
		t.Error("the metadata (layer list) must be copied")
	}
}

// TestExtractOfAnAreaWithoutTiles guarantees an area with nothing in it
// (sparse sources: the trails, terrain over the ocean) still gives a valid,
// empty archive rather than an error.
func TestExtractOfAnAreaWithoutTiles(t *testing.T) {
	source := writeArchive(t, map[uint64][]byte{TileID(3, 0, 0): []byte("far away")}, 3, 3)
	out, err := extract(t, serve(t, &upstream{data: source, ranged: true}), Bbox{6.9, 45.9, 7.6, 46.3}, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	if _, tiles := readArchive(t, out); len(tiles) != 0 {
		t.Errorf("got %d tiles, want none", len(tiles))
	}

	empty := writeArchive(t, nil, 6, 12)
	if _, tiles := readArchive(t, empty); len(tiles) != 0 {
		t.Errorf("an archive built from no tiles holds %d", len(tiles))
	}
}

// TestExtractAtTheEdgesOfTheWorld guarantees bboxes touching the
// antimeridian and the Mercator limits pick the edge tiles, not tiles
// past them (x = 2^z would be another tile's ID).
func TestExtractAtTheEdgesOfTheWorld(t *testing.T) {
	tiles := map[uint64][]byte{}
	for z := uint8(0); z <= 4; z++ {
		for x := uint32(0); x < 1<<z; x++ {
			for y := uint32(0); y < 1<<z; y++ {
				tiles[TileID(z, x, y)] = []byte{z, byte(x), byte(y)}
			}
		}
	}
	url := serve(t, &upstream{data: writeArchive(t, tiles, 0, 4), ranged: true})

	out, err := extract(t, url, Bbox{-180, -maxLat, 180, maxLat}, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	if _, got := readArchive(t, out); len(got) != len(tiles) {
		t.Errorf("whole world: %d tiles, want %d", len(got), len(tiles))
	}

	out, err = extract(t, url, Bbox{179.9999, 85.05, 180, maxLat}, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	_, got := readArchive(t, out)
	if len(got) != 5 {
		t.Errorf("north-east corner: %d tiles, want one per zoom", len(got))
	}
	for z := uint8(0); z <= 4; z++ {
		if _, ok := got[TileID(z, 1<<z-1, 0)]; !ok {
			t.Errorf("z%d: the corner tile is missing", z)
		}
	}
}

// TestParseBboxRejectsBadInput guarantees a malformed bbox is a 400, never
// a huge or inverted area reaching the planner.
func TestParseBboxRejectsBadInput(t *testing.T) {
	for _, s := range []string{
		"", "1,2,3", "1,2,3,4,5", "a,b,c,d",
		"NaN,45,7,46", "-Inf,45,7,46", "6,45,+Inf,46",
		"7,45,6,46", "6,46,7,45", "6,45,6,46", // inverted or flat
		"-181,45,7,46", "6,45,181,46", "6,-86,7,46", "6,45,7,86",
	} {
		if _, err := ParseBbox(s); err == nil {
			t.Errorf("ParseBbox(%q) accepted", s)
		}
	}
	if _, err := ParseBbox(" 6.9, 45.9, 7.6, 46.3 "); err != nil {
		t.Errorf("a valid bbox was refused: %v", err)
	}
}

// TestPlanRefusesAWorldAtHighZoomWithoutListingIt guarantees the tile cap is
// computed, not counted: the world at z0-15 is 1.4 billion tiles, which
// listed would take 11 GB and kill the server.
func TestPlanRefusesAWorldAtHighZoomWithoutListingIt(t *testing.T) {
	url := serve(t, &upstream{data: writeArchive(t, map[uint64][]byte{0: []byte("x")}, 0, 15), ranged: true})
	_, err := Plan(context.Background(), http.DefaultClient, url, world, Limits{MaxTiles: 50_000, MaxBytes: math.MaxInt64})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
}

// TestHeadersWithImpossibleZoomsAreRefused guarantees a corrupt or hostile
// header cannot make the zoom loop run forever (uint8 z <= 255 never ends)
// or shift tile IDs past 64 bits.
func TestHeadersWithImpossibleZoomsAreRefused(t *testing.T) {
	for _, zooms := range [][2]uint8{{0, 255}, {0, 27}, {12, 6}} {
		b := writeArchive(t, nil, zooms[0], zooms[1])
		if _, _, err := Read(b); err == nil {
			t.Errorf("zooms %d-%d accepted", zooms[0], zooms[1])
		}
		if _, err := Plan(context.Background(), http.DefaultClient, serve(t, &upstream{data: b, ranged: true}), world, noLimits); err == nil {
			t.Errorf("zooms %d-%d planned", zooms[0], zooms[1])
		}
	}
}

// TestExtractFailsCleanlyOnABrokenUpstream guarantees a source that errors
// or cuts a range short fails the extract, without a panic or a partial
// archive passed off as complete.
func TestExtractFailsCleanlyOnABrokenUpstream(t *testing.T) {
	ref, err := os.ReadFile("testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	for name, misbehave := range map[string]http.HandlerFunc{
		"not found": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"server error": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		},
		"short range": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Range", "bytes 0-1/661")
			w.WriteHeader(http.StatusPartialContent)
			w.Write([]byte("PM"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			// The header and directories come through; the tile data does not.
			var requests int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests++; requests == 1 {
					http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(ref))
					return
				}
				misbehave(w, r)
			}))
			defer srv.Close()
			if _, err := extract(t, srv.URL, world, noLimits); err == nil {
				t.Error("extract succeeded")
			}

			// The same failure on the very first request.
			requests = 1
			if _, err := Plan(context.Background(), http.DefaultClient, srv.URL, world, noLimits); err == nil {
				t.Error("plan succeeded")
			}
		})
	}
}

// TestStreamStopsWhenTheClientLeaves guarantees a client that disconnects
// mid-download frees the extract at once: no more upstream requests, no
// goroutine left behind.
func TestStreamStopsWhenTheClientLeaves(t *testing.T) {
	tiles := map[uint64][]byte{}
	for x := uint32(0); x < 64; x++ {
		for y := uint32(0); y < 64; y++ {
			tiles[TileID(6, x, y)] = bytes.Repeat([]byte{byte(x), byte(y)}, 200)
		}
	}
	source := writeArchive(t, tiles, 6, 6)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-16383" {
			time.Sleep(50 * time.Millisecond) // a slow upstream
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(source))
	}))
	defer srv.Close()

	defer func(c uint64) { maxChunk = c }(maxChunk)
	maxChunk = 4096

	transport := &http.Transport{}
	e, err := Plan(context.Background(), &http.Client{Transport: transport}, srv.URL, world, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	// Connections are not ours to count: close them and let them wind down.
	settle := func() int {
		transport.CloseIdleConnections()
		srv.CloseClientConnections()
		time.Sleep(100 * time.Millisecond)
		return runtime.NumGoroutine()
	}
	before := settle()
	ctx, cancel := context.WithCancel(context.Background())
	w := &cancelAfter{n: 1 << 14, cancel: cancel}
	start := time.Now()
	if err := e.Stream(ctx, w); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Stream returned %s after the client left", took)
	}
	deadline := time.Now().Add(2 * time.Second)
	n := settle()
	for n > before && time.Now().Before(deadline) {
		n = settle()
	}
	if n > before {
		t.Errorf("%d goroutines left behind", n-before)
	}
}

// cancelAfter is a client that goes away after n bytes.
type cancelAfter struct {
	n      int
	cancel func()
}

func (c *cancelAfter) Write(b []byte) (int, error) {
	if c.n -= len(b); c.n < 0 {
		c.cancel()
	}
	return len(b), nil
}

var _ io.Writer = (*cancelAfter)(nil)

// FuzzRead guarantees corrupt or hostile bytes give an error, never a panic
// or an unbounded allocation: the directories come from a remote host.
func FuzzRead(f *testing.F) {
	for _, name := range []string{"testdata/reference.pmtiles", "testdata/protomaps-z13-15.pmtiles"} {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Read(b)
	})
}

// FuzzPlan guarantees a hostile or corrupt upstream archive gives an error,
// never a panic of the server.
func FuzzPlan(f *testing.F) {
	for _, name := range []string{"testdata/reference.pmtiles", "testdata/protomaps-z13-15.pmtiles"} {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	var archive atomic.Pointer[[]byte]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(*archive.Load()))
	}))
	defer srv.Close()
	f.Fuzz(func(t *testing.T, b []byte) {
		archive.Store(&b)
		e, err := Plan(context.Background(), http.DefaultClient, srv.URL, Bbox{7.300, 46.100, 7.312, 46.108}, Limits{MaxTiles: 1000, MaxBytes: 1 << 20})
		if err == nil {
			e.Stream(context.Background(), io.Discard)
		}
	})
}

// TestOffsetsThatOverflowAreRefused guarantees offset+length wrapping past
// 2^64 cannot pass the bounds check and panic the server.
func TestOffsetsThatOverflowAreRefused(t *testing.T) {
	b := writeArchive(t, map[uint64][]byte{0: []byte("x")}, 0, 0)
	binary.LittleEndian.PutUint64(b[8:], math.MaxUint64-10) // root directory offset
	binary.LittleEndian.PutUint64(b[16:], 20)               // and length
	if _, _, err := Read(b); err == nil {
		t.Error("Read accepted the archive")
	}
	if _, err := Plan(context.Background(), http.DefaultClient, serve(t, &upstream{data: b, ranged: true}), world, noLimits); err == nil {
		t.Error("Plan accepted the archive")
	}
}

// TestHugeLeafDirectoriesAreRefusedBeforeDownload guarantees a leaf pointer
// claiming gigabytes is refused like an oversized root directory, before the
// server asks for (and buffers) that many bytes.
func TestHugeLeafDirectoriesAreRefusedBeforeDownload(t *testing.T) {
	root, err := serializeDirectory([]entry{{TileID: 0, Offset: 0, Length: maxDirectory + 1}}, compressionGzip)
	if err != nil {
		t.Fatal(err)
	}
	h := Header{
		RootOffset: headerLen, RootLength: uint64(len(root)),
		LeafOffset: headerLen + uint64(len(root)), LeafLength: maxDirectory + 1,
		InternalCompression: compressionGzip, TileCompression: compressionNone, TileType: tileTypeMVT,
	}
	b := append(h.bytes(), root...)

	var largest atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var from, to int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to); err == nil && to-from+1 > largest.Load() {
			largest.Store(to - from + 1)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
	defer srv.Close()

	if _, err := Plan(context.Background(), http.DefaultClient, srv.URL, world, noLimits); err == nil {
		t.Error("Plan accepted the archive")
	}
	if n := largest.Load(); n > maxDirectory {
		t.Errorf("asked the upstream for %d bytes of directory", n)
	}
}
