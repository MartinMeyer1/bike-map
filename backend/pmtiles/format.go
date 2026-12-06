// Package pmtiles reads and writes PMTiles v3 archives
// (https://github.com/protomaps/PMTiles/blob/main/spec/v3/spec.md), enough
// to extract an area of a remote archive.
package pmtiles

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

const (
	headerLen = 127
	// rootMax is what readers fetch first: the header and the root
	// directory must fit in it.
	rootMax = 16384

	compressionNone = 1
	compressionGzip = 2

	tileTypeMVT = 1

	maxZoom = 26
)

// Header is the fixed-size start of an archive. Offsets are absolute.
type Header struct {
	RootOffset, RootLength         uint64
	MetadataOffset, MetadataLength uint64
	LeafOffset, LeafLength         uint64
	DataOffset, DataLength         uint64
	AddressedTiles                 uint64
	TileEntries                    uint64
	TileContents                   uint64
	Clustered                      bool
	InternalCompression            uint8
	TileCompression                uint8
	TileType                       uint8
	MinZoom, MaxZoom               uint8
	MinLonE7, MinLatE7             int32
	MaxLonE7, MaxLatE7             int32
	CenterZoom                     uint8
	CenterLonE7, CenterLatE7       int32
}

func parseHeader(b []byte) (Header, error) {
	if len(b) < headerLen || string(b[0:7]) != "PMTiles" {
		return Header{}, errors.New("not a PMTiles archive")
	}
	if b[7] != 3 {
		return Header{}, fmt.Errorf("PMTiles version %d, want 3", b[7])
	}
	// Past z26 tile IDs no longer fit the readers (pmtiles JS stops there).
	if b[100] > b[101] || b[101] > maxZoom {
		return Header{}, fmt.Errorf("impossible zooms %d-%d", b[100], b[101])
	}
	u64 := func(at int) uint64 { return binary.LittleEndian.Uint64(b[at:]) }
	i32 := func(at int) int32 { return int32(binary.LittleEndian.Uint32(b[at:])) }
	return Header{
		RootOffset: u64(8), RootLength: u64(16),
		MetadataOffset: u64(24), MetadataLength: u64(32),
		LeafOffset: u64(40), LeafLength: u64(48),
		DataOffset: u64(56), DataLength: u64(64),
		AddressedTiles: u64(72), TileEntries: u64(80), TileContents: u64(88),
		Clustered:           b[96] == 1,
		InternalCompression: b[97], TileCompression: b[98], TileType: b[99],
		MinZoom: b[100], MaxZoom: b[101],
		MinLonE7: i32(102), MinLatE7: i32(106), MaxLonE7: i32(110), MaxLatE7: i32(114),
		CenterZoom:  b[118],
		CenterLonE7: i32(119), CenterLatE7: i32(123),
	}, nil
}

func (h Header) bytes() []byte {
	b := make([]byte, headerLen)
	copy(b, "PMTiles")
	b[7] = 3
	u64 := func(at int, v uint64) { binary.LittleEndian.PutUint64(b[at:], v) }
	i32 := func(at int, v int32) { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
	u64(8, h.RootOffset)
	u64(16, h.RootLength)
	u64(24, h.MetadataOffset)
	u64(32, h.MetadataLength)
	u64(40, h.LeafOffset)
	u64(48, h.LeafLength)
	u64(56, h.DataOffset)
	u64(64, h.DataLength)
	u64(72, h.AddressedTiles)
	u64(80, h.TileEntries)
	u64(88, h.TileContents)
	if h.Clustered {
		b[96] = 1
	}
	b[97], b[98], b[99] = h.InternalCompression, h.TileCompression, h.TileType
	b[100], b[101] = h.MinZoom, h.MaxZoom
	i32(102, h.MinLonE7)
	i32(106, h.MinLatE7)
	i32(110, h.MaxLonE7)
	i32(114, h.MaxLatE7)
	b[118] = h.CenterZoom
	i32(119, h.CenterLonE7)
	i32(123, h.CenterLatE7)
	return b
}

// entry is one directory entry. RunLength 0 points to a leaf directory
// (Offset relative to the leaf section); otherwise RunLength consecutive
// tile IDs share the data at Offset (relative to the data section).
type entry struct {
	TileID    uint64
	Offset    uint64
	Length    uint32
	RunLength uint32
}

func parseDirectory(b []byte, compression uint8) ([]entry, error) {
	raw, err := decompress(b, compression)
	if err != nil {
		return nil, err
	}
	r := bytes.NewReader(raw)
	next := func() uint64 {
		v, e := binary.ReadUvarint(r)
		if e != nil && err == nil {
			err = fmt.Errorf("corrupt directory: %w", e)
		}
		return v
	}
	n := next()
	if err != nil || n > uint64(len(raw)) { // each entry takes at least a byte
		return nil, fmt.Errorf("corrupt directory: %d entries in %d bytes", n, len(raw))
	}
	entries := make([]entry, n)
	var id uint64
	for i := range entries {
		id += next()
		entries[i].TileID = id
	}
	for i := range entries {
		entries[i].RunLength = uint32(next())
	}
	for i := range entries {
		entries[i].Length = uint32(next())
	}
	for i := range entries {
		v := next()
		if v == 0 && i > 0 {
			entries[i].Offset = entries[i-1].Offset + uint64(entries[i-1].Length)
		} else {
			entries[i].Offset = v - 1
		}
	}
	return entries, err
}

func serializeDirectory(entries []entry, compression uint8) ([]byte, error) {
	var b []byte
	b = binary.AppendUvarint(b, uint64(len(entries)))
	var last uint64
	for _, e := range entries {
		b = binary.AppendUvarint(b, e.TileID-last)
		last = e.TileID
	}
	for _, e := range entries {
		b = binary.AppendUvarint(b, uint64(e.RunLength))
	}
	for _, e := range entries {
		b = binary.AppendUvarint(b, uint64(e.Length))
	}
	for i, e := range entries {
		if i > 0 && e.Offset == entries[i-1].Offset+uint64(entries[i-1].Length) {
			b = binary.AppendUvarint(b, 0)
		} else {
			b = binary.AppendUvarint(b, e.Offset+1)
		}
	}
	return compress(b, compression)
}

// buildDirectories serializes entries as a root directory that fits in the
// first rootMax bytes, splitting them into leaf directories when it would not.
func buildDirectories(entries []entry, compression uint8) (root, leaves []byte, err error) {
	root, err = serializeDirectory(entries, compression)
	if err != nil || len(root) <= rootMax-headerLen {
		return root, nil, err
	}
	for leafSize := 4096; ; leafSize *= 2 {
		var pointers []entry
		leaves = nil
		for start := 0; start < len(entries); start += leafSize {
			leaf, err := serializeDirectory(entries[start:min(start+leafSize, len(entries))], compression)
			if err != nil {
				return nil, nil, err
			}
			pointers = append(pointers, entry{TileID: entries[start].TileID, Offset: uint64(len(leaves)), Length: uint32(len(leaf))})
			leaves = append(leaves, leaf...)
		}
		if root, err = serializeDirectory(pointers, compression); err != nil || len(root) <= rootMax-headerLen {
			return root, leaves, err
		}
	}
}

// findTile returns the entry holding id: a tile entry, or the pointer to the
// leaf directory to look in next.
func findTile(entries []entry, id uint64) (entry, bool) {
	i := sort.Search(len(entries), func(i int) bool { return entries[i].TileID > id }) - 1
	if i < 0 {
		return entry{}, false
	}
	e := entries[i]
	if e.RunLength == 0 || id-e.TileID < uint64(e.RunLength) {
		return e, true
	}
	return entry{}, false
}

// TileID is the position of a tile on the Hilbert curve of all zooms, as
// PMTiles numbers them.
func TileID(z uint8, x, y uint32) uint64 {
	id := ((uint64(1) << (2 * uint64(z))) - 1) / 3 // tiles of the zooms below
	xx, yy := uint64(x), uint64(y)
	for s := uint64(1) << z >> 1; s > 0; s >>= 1 {
		var rx, ry uint64
		if xx&s > 0 {
			rx = 1
		}
		if yy&s > 0 {
			ry = 1
		}
		id += s * s * ((3 * rx) ^ ry)
		if ry == 0 {
			if rx == 1 {
				xx, yy = s-1-xx, s-1-yy
			}
			xx, yy = yy, xx
		}
	}
	return id
}

func compress(b []byte, compression uint8) ([]byte, error) {
	switch compression {
	case compressionNone:
		return b, nil
	case compressionGzip:
		var out bytes.Buffer
		w := gzip.NewWriter(&out)
		w.Write(b)
		if err := w.Close(); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
	return nil, fmt.Errorf("unsupported compression %d", compression)
}

// maxDirectory bounds a decompressed directory: a corrupt or hostile
// upstream must not make a few bytes inflate into gigabytes.
const maxDirectory = 64 << 20

func decompress(b []byte, compression uint8) ([]byte, error) {
	switch compression {
	case compressionNone:
		return b, nil
	case compressionGzip:
		r, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		out, err := io.ReadAll(io.LimitReader(r, maxDirectory+1))
		if len(out) > maxDirectory {
			return nil, errors.New("directory too large")
		}
		return out, err
	}
	return nil, fmt.Errorf("unsupported compression %d", compression)
}
