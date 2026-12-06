package pmtiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// upstream serves an archive like a static file host: ranges, ETag.
type upstream struct {
	data     []byte
	etag     func(request int) string
	requests atomic.Int32
	ranged   bool // false: ignore Range and send the whole file
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := int(u.requests.Add(1))
	if u.etag != nil {
		w.Header().Set("ETag", u.etag(n))
	}
	if !u.ranged {
		w.WriteHeader(http.StatusOK)
		w.Write(u.data)
		return
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(u.data))
}

func serve(t *testing.T, u *upstream) string {
	t.Helper()
	srv := httptest.NewServer(u)
	t.Cleanup(srv.Close)
	return srv.URL + "/planet.pmtiles"
}

func extract(t *testing.T, url string, bbox Bbox, limits Limits) ([]byte, error) {
	t.Helper()
	e, err := Plan(context.Background(), http.DefaultClient, url, bbox, limits)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := e.Stream(context.Background(), &out); err != nil {
		return nil, err
	}
	if int64(out.Len()) != e.Size() {
		t.Fatalf("streamed %d bytes, planned %d: Content-Length would lie", out.Len(), e.Size())
	}
	return out.Bytes(), nil
}

var world = Bbox{-180, -85, 180, 85}
var noLimits = Limits{MaxTiles: math.MaxInt, MaxBytes: math.MaxInt64}

// writeArchive builds a source archive from tiles.
func writeArchive(t *testing.T, tiles map[uint64][]byte, minZoom, maxZoom uint8) []byte {
	t.Helper()
	b, err := Build(tiles, minZoom, maxZoom)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// readArchive decodes every tile of an archive.
func readArchive(t *testing.T, b []byte) (Header, map[uint64][]byte) {
	t.Helper()
	h, tiles, err := Read(b)
	if err != nil {
		t.Fatal(err)
	}
	if h.RootOffset+h.RootLength > rootMax {
		t.Fatalf("root directory ends at byte %d: readers fetch only the first %d", h.RootOffset+h.RootLength, rootMax)
	}
	return h, tiles
}

func lon2x(lon float64, z uint8) int {
	return int(math.Floor((lon + 180) / 360 * float64(int(1)<<z)))
}

func lat2y(lat float64, z uint8) int {
	r := lat * math.Pi / 180
	return int(math.Floor((1 - math.Log(math.Tan(r)+1/math.Cos(r))/math.Pi) / 2 * float64(int(1)<<z)))
}

// TestTileIDsMatchTheReferenceImplementation guarantees our Hilbert tile IDs
// are the ones of the pmtiles JS reader the frontend uses: a wrong ID reads
// the wrong tile, silently.
func TestTileIDsMatchTheReferenceImplementation(t *testing.T) {
	// Values printed by zxyToTileId of the pmtiles npm package, v4.5.0.
	for _, c := range []struct {
		z    uint8
		x, y uint32
		id   uint64
	}{
		{0, 0, 0, 0}, {1, 0, 0, 1}, {1, 0, 1, 2}, {1, 1, 1, 3}, {1, 1, 0, 4}, {2, 0, 0, 5},
		{3, 7, 0, 84}, {12, 2133, 1453, 19844253}, {15, 17000, 11500, 1269962607},
	} {
		if got := TileID(c.z, c.x, c.y); got != c.id {
			t.Errorf("TileID(%d,%d,%d) = %d, want %d", c.z, c.x, c.y, got, c.id)
		}
	}
}

// TestExtractReadsAnArchiveWrittenByGoPmtiles guarantees we read the format
// as the reference implementation writes it (testdata/reference.pmtiles was
// written by go-pmtiles: z0-3, each tile holds "z/x/y").
func TestExtractReadsAnArchiveWrittenByGoPmtiles(t *testing.T) {
	ref, err := os.ReadFile("testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	out, err := extract(t, serve(t, &upstream{data: ref, ranged: true}), world, noLimits)
	if err != nil {
		t.Fatal(err)
	}

	_, tiles := readArchive(t, out)
	if len(tiles) != 85 {
		t.Errorf("got %d tiles, want the 85 of z0-3", len(tiles))
	}
	for z := uint8(0); z <= 3; z++ {
		for x := uint32(0); x < 1<<z; x++ {
			for y := uint32(0); y < 1<<z; y++ {
				if got, want := string(tiles[TileID(z, x, y)]), fmt.Sprintf("%d/%d/%d", z, x, y); got != want {
					t.Errorf("tile %d/%d/%d holds %q", z, x, y, got)
				}
			}
		}
	}
}

// TestExtractKeepsExactlyTheTilesOfTheBbox guarantees an extract holds every
// tile crossing the bbox, at every zoom, with its content, and nothing else.
// The source is large enough to have leaf directories, shares contents
// between tiles (deduplicated, run-length encoded) as planet builds do, and
// the transfer is cut in many small ranges fetched in parallel.
func TestExtractKeepsExactlyTheTilesOfTheBbox(t *testing.T) {
	const maxZoom = 8
	tiles := map[uint64][]byte{}
	for z := uint8(0); z <= maxZoom; z++ {
		for x := uint32(0); x < 1<<z; x++ {
			for y := uint32(0); y < 1<<z; y++ {
				content := fmt.Sprintf("%d/%d/%d%s", z, x, y, strings.Repeat("·", int(x*7+y*13)%97))
				if z == maxZoom && x%4 == 0 {
					content = "ocean" // same bytes for many tiles
				}
				tiles[TileID(z, x, y)] = []byte(content)
			}
		}
	}
	source := writeArchive(t, tiles, 0, maxZoom)
	if h, _ := parseHeader(source); h.LeafLength == 0 {
		t.Fatal("the source should have leaf directories")
	}

	defer func(c uint64) { maxChunk = c }(maxChunk)
	maxChunk = 512

	bbox := Bbox{6.9, 45.9, 7.6, 46.3}
	out, err := extract(t, serve(t, &upstream{data: source, ranged: true, etag: func(int) string { return `"v1"` }}), bbox, noLimits)
	if err != nil {
		t.Fatal(err)
	}

	h, got := readArchive(t, out)
	want := map[uint64][]byte{}
	for z := uint8(0); z <= maxZoom; z++ {
		for x := lon2x(bbox.MinLon, z); x <= lon2x(bbox.MaxLon, z); x++ {
			for y := lat2y(bbox.MaxLat, z); y <= lat2y(bbox.MinLat, z); y++ {
				id := TileID(z, uint32(x), uint32(y))
				want[id] = tiles[id]
			}
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d tiles, want %d", len(got), len(want))
	}
	for id, content := range want {
		if !bytes.Equal(got[id], content) {
			t.Errorf("tile %d holds %q, want %q", id, got[id], content)
		}
	}
	if h.MinZoom != 0 || h.MaxZoom != maxZoom {
		t.Errorf("zooms %d-%d, want 0-%d", h.MinZoom, h.MaxZoom, maxZoom)
	}
	if h.MinLonE7 != 69e6 || h.MaxLatE7 != 463e6 {
		t.Errorf("bounds %d,%d: want the bbox", h.MinLonE7, h.MaxLatE7)
	}
}

// TestExtractRefusesTooLargeAreasBeforeDownloadingTiles guarantees the
// limits apply before any tile is fetched: a world bbox at z15 is a billion
// tiles, and the byte cap is checked against the planned size.
func TestExtractRefusesTooLargeAreasBeforeDownloadingTiles(t *testing.T) {
	ref, err := os.ReadFile("testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	u := &upstream{data: ref, ranged: true}
	url := serve(t, u)

	for name, limits := range map[string]Limits{
		"too many tiles": {MaxTiles: 84, MaxBytes: math.MaxInt64},
		"too many bytes": {MaxTiles: math.MaxInt, MaxBytes: 300},
	} {
		if _, err := Plan(context.Background(), http.DefaultClient, url, world, limits); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: got %v, want ErrTooLarge", name, err)
		}
	}
	if n := u.requests.Load(); n != 2 {
		t.Errorf("%d upstream requests: only the header of each plan should be read", n)
	}
}

// TestExtractRefusesAnUpstreamThatIgnoresRanges guarantees a host answering
// 200 with the whole file is dropped at once: for a planet that is 120 GB.
func TestExtractRefusesAnUpstreamThatIgnoresRanges(t *testing.T) {
	ref, err := os.ReadFile("testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Plan(context.Background(), http.DefaultClient, serve(t, &upstream{data: ref}), world, noLimits); err == nil {
		t.Error("planned against an upstream that ignores Range")
	}
}

// TestExtractFailsWhenTheArchiveChangesMidway guarantees a build replaced
// during an extract fails it rather than mixing offsets of two archives.
func TestExtractFailsWhenTheArchiveChangesMidway(t *testing.T) {
	ref, err := os.ReadFile("testdata/reference.pmtiles")
	if err != nil {
		t.Fatal(err)
	}
	etag := func(request int) string {
		if request == 1 {
			return `"v1"`
		}
		return `"v2"`
	}
	if _, err := extract(t, serve(t, &upstream{data: ref, ranged: true, etag: etag}), world, noLimits); err == nil {
		t.Error("extract succeeded across two versions of the archive")
	}
}

// TestTilesReadsExactlyTheTilesAsked guarantees Tiles returns the content of
// each tile asked that the archive holds, at the right ID, through leaf
// directories and shared contents, and nothing for the tiles it lacks.
func TestTilesReadsExactlyTheTilesAsked(t *testing.T) {
	const maxZoom = 8
	tiles := map[uint64][]byte{}
	for x := uint32(0); x < 1<<maxZoom; x++ {
		for y := uint32(0); y < 1<<maxZoom; y++ {
			if y == 0 {
				continue // absent from the archive
			}
			content := fmt.Sprintf("%d/%d%s", x, y, strings.Repeat("·", int(x*7+y*13)%97))
			if x%4 == 0 {
				content = "ocean" // same bytes for many tiles
			}
			tiles[TileID(maxZoom, x, y)] = []byte(content)
		}
	}
	source := writeArchive(t, tiles, maxZoom, maxZoom)
	if h, _ := parseHeader(source); h.LeafLength == 0 {
		t.Fatal("the source should have leaf directories")
	}
	url := serve(t, &upstream{data: source, ranged: true, etag: func(int) string { return `"v1"` }})

	asked := []uint64{TileID(maxZoom, 133, 89), TileID(maxZoom, 134, 89), TileID(maxZoom, 4, 200), TileID(maxZoom, 255, 255), TileID(maxZoom, 7, 0)}
	got, err := Tiles(context.Background(), http.DefaultClient, url, asked)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Errorf("got %d tiles, want the 4 the archive holds", len(got))
	}
	for _, id := range asked[:4] {
		if !bytes.Equal(got[id], tiles[id]) {
			t.Errorf("tile %d holds %q, want %q", id, got[id], tiles[id])
		}
	}
	if _, ok := got[asked[4]]; ok {
		t.Error("a tile the archive lacks was returned")
	}
}
