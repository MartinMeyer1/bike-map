package pmtiles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ErrTooLarge means the area holds more tiles or bytes than the limits allow.
var ErrTooLarge = errors.New("area too large")

// errChanged means the remote archive was replaced during an extract.
var errChanged = errors.New("the archive changed during the extract")

// Limits bound one extract. Both are checked before any tile is downloaded.
type Limits struct {
	MaxTiles int   // tiles of the bbox, all zooms, before lookup
	MaxBytes int64 // size of the resulting archive
}

// Bbox is an area in degrees; it may not cross the antimeridian.
type Bbox struct{ MinLon, MinLat, MaxLon, MaxLat float64 }

// maxLat is the edge of Web Mercator.
const maxLat = 85.05112878

// ParseBbox reads "minLon,minLat,maxLon,maxLat".
func ParseBbox(s string) (Bbox, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return Bbox{}, errors.New("bbox: want minLon,minLat,maxLon,maxLat")
	}
	var v [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) {
			return Bbox{}, fmt.Errorf("bbox: %q is not a number", p)
		}
		v[i] = f
	}
	b := Bbox{v[0], v[1], v[2], v[3]}
	if b.MinLon < -180 || b.MaxLon > 180 || b.MinLat < -maxLat || b.MaxLat > maxLat {
		return Bbox{}, errors.New("bbox: out of range")
	}
	if b.MinLon >= b.MaxLon || b.MinLat >= b.MaxLat {
		return Bbox{}, errors.New("bbox: min must be below max")
	}
	return b, nil
}

// tileRange is the x and y span of the bbox at zoom z.
func (b Bbox) tileRange(z uint8) (minX, minY, maxX, maxY uint32) {
	n := float64(uint64(1) << z)
	clamp := func(v float64) uint32 { return uint32(math.Min(math.Max(math.Floor(v), 0), n-1)) }
	x := func(lon float64) uint32 { return clamp((lon + 180) / 360 * n) }
	y := func(lat float64) uint32 {
		r := lat * math.Pi / 180
		return clamp((1 - math.Log(math.Tan(r)+1/math.Cos(r))/math.Pi) / 2 * n)
	}
	return x(b.MinLon), y(b.MaxLat), x(b.MaxLon), y(b.MinLat)
}

// Tuning of the transfer, like go-pmtiles: close the smallest gaps between
// wanted ranges while the extra bytes stay under overfetch of the total,
// fetch a few ranges at once. maxChunk bounds a range, so memory holds at
// most parallel*maxChunk bytes per extract.
var maxChunk uint64 = 4 << 20

const (
	overfetch = 0.05
	parallel  = 4
)

// Extract is a planned extract: its layout and size are known, its tiles
// not yet downloaded.
type Extract struct {
	src    *remote
	prefix []byte // header, root directory, metadata, leaf directories
	chunks []chunk
	size   int64
}

// chunk is one range request on the source; pieces are the tile contents
// in it, in source order.
type chunk struct {
	start, end uint64
	pieces     []piece
}

type piece struct {
	offset uint64 // absolute, in the source
	length uint32
}

// Size is the exact length of the archive Stream writes.
func (e *Extract) Size() int64 { return e.size }

// Plan reads the directories of the remote archive at url and lays out the
// extract of bbox at all its zooms. It downloads no tile.
func Plan(ctx context.Context, client *http.Client, url string, bbox Bbox, limits Limits) (*Extract, error) {
	src := &remote{client: client, url: url}

	h, section, root, err := open(ctx, src)
	if err != nil {
		return nil, err
	}

	var count uint64
	for z := h.MinZoom; z <= h.MaxZoom; z++ {
		minX, minY, maxX, maxY := bbox.tileRange(z)
		count += uint64(maxX-minX+1) * uint64(maxY-minY+1)
	}
	if count > uint64(limits.MaxTiles) {
		return nil, fmt.Errorf("%w: %d tiles", ErrTooLarge, count)
	}

	metadata, err := section(h.MetadataOffset, h.MetadataLength)
	if err != nil {
		return nil, err
	}

	ids := make([]uint64, 0, count)
	for z := h.MinZoom; z <= h.MaxZoom; z++ {
		minX, minY, maxX, maxY := bbox.tileRange(z)
		for x := minX; x <= maxX; x++ {
			for y := minY; y <= maxY; y++ {
				ids = append(ids, TileID(z, x, y))
			}
		}
	}
	tiles, err := lookup(ctx, src, h, root, ids)
	if err != nil {
		return nil, err
	}

	// Contents in source order, each once; their offsets in the extract.
	var contents []piece
	seen := map[uint64]bool{}
	for _, t := range tiles {
		if !seen[t.content.offset] {
			seen[t.content.offset] = true
			contents = append(contents, t.content)
		}
	}
	sort.Slice(contents, func(i, j int) bool { return contents[i].offset < contents[j].offset })
	newOffset := make(map[uint64]uint64, len(contents))
	var dataLength uint64
	for _, c := range contents {
		newOffset[c.offset] = dataLength
		dataLength += uint64(c.length)
	}

	var entries []entry
	for _, t := range tiles {
		off := newOffset[t.content.offset]
		if n := len(entries); n > 0 && entries[n-1].TileID+uint64(entries[n-1].RunLength) == t.id && entries[n-1].Offset == off {
			entries[n-1].RunLength++
			continue
		}
		entries = append(entries, entry{TileID: t.id, Offset: off, Length: t.content.length, RunLength: 1})
	}
	rootOut, leavesOut, err := buildDirectories(entries, h.InternalCompression)
	if err != nil {
		return nil, err
	}

	out := h
	out.RootOffset, out.RootLength = headerLen, uint64(len(rootOut))
	out.MetadataOffset, out.MetadataLength = out.RootOffset+out.RootLength, uint64(len(metadata))
	out.LeafOffset, out.LeafLength = out.MetadataOffset+out.MetadataLength, uint64(len(leavesOut))
	out.DataOffset, out.DataLength = out.LeafOffset+out.LeafLength, dataLength
	out.AddressedTiles = uint64(len(tiles))
	out.TileEntries = uint64(len(entries))
	out.TileContents = uint64(len(contents))
	out.Clustered = false // contents are in source order, not tile order
	e7 := func(deg float64) int32 { return int32(math.Round(deg * 1e7)) }
	out.MinLonE7, out.MinLatE7 = max(h.MinLonE7, e7(bbox.MinLon)), max(h.MinLatE7, e7(bbox.MinLat))
	out.MaxLonE7, out.MaxLatE7 = min(h.MaxLonE7, e7(bbox.MaxLon)), min(h.MaxLatE7, e7(bbox.MaxLat))
	out.CenterLonE7, out.CenterLatE7 = (out.MinLonE7+out.MaxLonE7)/2, (out.MinLatE7+out.MaxLatE7)/2

	prefix := append(out.bytes(), rootOut...)
	prefix = append(prefix, metadata...)
	prefix = append(prefix, leavesOut...)
	size := int64(len(prefix)) + int64(dataLength)
	if size > limits.MaxBytes {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, size)
	}
	return &Extract{src: src, prefix: prefix, chunks: merge(contents), size: size}, nil
}

// Tiles reads the tiles ids of the remote archive at url: the content of
// each one the archive holds; the ones it lacks are not in the map.
func Tiles(ctx context.Context, client *http.Client, url string, ids []uint64) (map[uint64][]byte, error) {
	src := &remote{client: client, url: url}
	h, _, root, err := open(ctx, src)
	if err != nil {
		return nil, err
	}
	tiles, err := lookup(ctx, src, h, root, ids)
	if err != nil {
		return nil, err
	}

	var contents []piece
	seen := map[uint64]bool{}
	for _, t := range tiles {
		if !seen[t.content.offset] {
			seen[t.content.offset] = true
			contents = append(contents, t.content)
		}
	}
	data := map[uint64][]byte{} // by offset in the source
	for _, c := range merge(contents) {
		b, err := src.get(ctx, c.start, c.end-c.start, false)
		if err != nil {
			return nil, err
		}
		for _, p := range c.pieces {
			data[p.offset] = b[p.offset-c.start : p.offset-c.start+uint64(p.length)]
		}
	}
	out := make(map[uint64][]byte, len(tiles))
	for _, t := range tiles {
		out[t.id] = data[t.content.offset]
	}
	return out, nil
}

// open reads the header and the root directory of the archive. section
// reads a part of it, from what is already fetched when it can.
func open(ctx context.Context, src *remote) (h Header, section func(offset, length uint64) ([]byte, error), root []entry, err error) {
	start, err := src.get(ctx, 0, rootMax, true)
	if err != nil {
		return h, nil, nil, err
	}
	if h, err = parseHeader(start); err != nil {
		return h, nil, nil, err
	}
	section = func(offset, length uint64) ([]byte, error) {
		if offset > math.MaxInt64 || length > maxDirectory { // also keeps offset+length from wrapping
			return nil, errors.New("corrupt archive")
		}
		if length == 0 {
			return nil, nil
		}
		if offset+length <= uint64(len(start)) {
			return start[offset : offset+length], nil
		}
		return src.get(ctx, offset, length, false)
	}
	rootBytes, err := section(h.RootOffset, h.RootLength)
	if err != nil {
		return h, nil, nil, err
	}
	root, err = parseDirectory(rootBytes, h.InternalCompression)
	return h, section, root, err
}

// tile is a tile of the source and where its content is.
type tile struct {
	id      uint64
	content piece
}

// lookup finds the tiles ids, sorted, that the archive holds, reading the
// leaf directories they need in merged ranges.
func lookup(ctx context.Context, src *remote, h Header, root []entry, ids []uint64) ([]tile, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)

	needed := map[uint64]entry{}
	for _, id := range ids {
		if e, ok := findTile(root, id); ok && e.RunLength == 0 {
			if e.Length > maxDirectory {
				return nil, errors.New("corrupt archive")
			}
			needed[e.Offset] = e
		}
	}
	leaves := map[uint64][]entry{}
	var leafPieces []piece
	for _, e := range needed {
		leafPieces = append(leafPieces, piece{h.LeafOffset + e.Offset, e.Length})
	}
	for _, c := range merge(leafPieces) {
		b, err := src.get(ctx, c.start, c.end-c.start, false)
		if err != nil {
			return nil, err
		}
		for _, p := range c.pieces {
			dir, err := parseDirectory(b[p.offset-c.start:p.offset-c.start+uint64(p.length)], h.InternalCompression)
			if err != nil {
				return nil, err
			}
			leaves[p.offset-h.LeafOffset] = dir
		}
	}

	var tiles []tile
	for _, id := range ids {
		e, ok := findTile(root, id)
		if ok && e.RunLength == 0 {
			e, ok = findTile(leaves[e.Offset], id)
			if ok && e.RunLength == 0 {
				return nil, errors.New("nested leaf directories are not supported")
			}
		}
		if ok {
			tiles = append(tiles, tile{id, piece{h.DataOffset + e.Offset, e.Length}})
		}
	}
	return tiles, nil
}

// merge groups pieces, sorted by offset, into range requests.
func merge(pieces []piece) []chunk {
	if len(pieces) == 0 {
		return nil
	}
	sort.Slice(pieces, func(i, j int) bool { return pieces[i].offset < pieces[j].offset })
	var total uint64
	for _, p := range pieces {
		total += uint64(p.length)
	}
	type gap struct {
		after int
		size  uint64
	}
	gaps := make([]gap, 0, len(pieces)-1)
	for i := 1; i < len(pieces); i++ {
		gaps = append(gaps, gap{i - 1, pieces[i].offset - (pieces[i-1].offset + uint64(pieces[i-1].length))})
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].size < gaps[j].size })
	join := make([]bool, len(pieces))
	budget := uint64(overfetch * float64(total))
	for _, g := range gaps {
		if g.size > budget {
			break
		}
		budget -= g.size
		join[g.after] = true
	}

	var chunks []chunk
	for i, p := range pieces {
		end := p.offset + uint64(p.length)
		if n := len(chunks); n > 0 && join[i-1] && end-chunks[n-1].start <= maxChunk {
			chunks[n-1].end = end
			chunks[n-1].pieces = append(chunks[n-1].pieces, p)
			continue
		}
		chunks = append(chunks, chunk{start: p.offset, end: end, pieces: []piece{p}})
	}
	return chunks
}

// Stream downloads the tiles and writes the archive to w: exactly Size()
// bytes, or an error. Ranges are fetched in parallel and written in order.
func (e *Extract) Stream(ctx context.Context, w io.Writer) error {
	if _, err := w.Write(e.prefix); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type result struct {
		data []byte
		err  error
	}
	results := make([]chan result, len(e.chunks))
	for i := range results {
		results[i] = make(chan result, 1)
	}
	slots := make(chan struct{}, parallel)
	go func() {
		for i, c := range e.chunks {
			select {
			case slots <- struct{}{}: // released once the chunk is written
			case <-ctx.Done():
				return
			}
			go func() {
				data, err := e.src.get(ctx, c.start, c.end-c.start, false)
				results[i] <- result{data, err}
			}()
		}
	}()

	for i, c := range e.chunks {
		var r result
		select {
		case r = <-results[i]:
		case <-ctx.Done():
			return ctx.Err()
		}
		if r.err != nil {
			return r.err
		}
		for _, p := range c.pieces {
			if _, err := w.Write(r.data[p.offset-c.start : p.offset-c.start+uint64(p.length)]); err != nil {
				return err
			}
		}
		<-slots
	}
	return nil
}

// remote reads byte ranges of one archive over HTTP, and fails when the
// archive is replaced between two reads (its ETag changes).
type remote struct {
	client *http.Client
	url    string

	mu   sync.Mutex
	etag string
}

// get reads length bytes at offset. Only the first read of an archive may
// come back shorter: the archive may be smaller than what is asked.
func (r *remote) get(ctx context.Context, offset, length uint64, first bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	// Anything but 206 would be the whole archive: never read it.
	if resp.StatusCode != http.StatusPartialContent {
		return nil, fmt.Errorf("upstream answered %s to a range request", resp.Status)
	}

	etag := resp.Header.Get("ETag")
	r.mu.Lock()
	if first {
		r.etag = etag
	}
	changed := etag != r.etag
	r.mu.Unlock()
	if changed {
		return nil, errChanged
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(length)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) > length || (!first && uint64(len(data)) != length) {
		return nil, fmt.Errorf("upstream sent %d bytes for a range of %d", len(data), length)
	}
	return data, nil
}
