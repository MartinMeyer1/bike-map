package pmtiles

import (
	"bytes"
	"errors"
	"slices"
)

// Build writes an archive holding tiles (keyed by TileID), in memory.
// Empty tiles are left out: readers treat a missing tile as empty.
func Build(tiles map[uint64][]byte, minZoom, maxZoom uint8) ([]byte, error) {
	ids := make([]uint64, 0, len(tiles))
	for id, content := range tiles {
		if len(content) > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)

	var data bytes.Buffer
	offsets := map[string]uint64{} // identical contents are stored once
	var entries []entry
	for _, id := range ids {
		content := tiles[id]
		off, seen := offsets[string(content)]
		if !seen {
			off = uint64(data.Len())
			offsets[string(content)] = off
			data.Write(content)
		}
		if n := len(entries); n > 0 && entries[n-1].TileID+uint64(entries[n-1].RunLength) == id && entries[n-1].Offset == off {
			entries[n-1].RunLength++
			continue
		}
		entries = append(entries, entry{TileID: id, Offset: off, Length: uint32(len(content)), RunLength: 1})
	}

	root, leaves, err := buildDirectories(entries, compressionGzip)
	if err != nil {
		return nil, err
	}
	metadata, err := compress([]byte(`{}`), compressionGzip)
	if err != nil {
		return nil, err
	}
	h := Header{
		RootOffset: headerLen, RootLength: uint64(len(root)),
		MetadataOffset: headerLen + uint64(len(root)), MetadataLength: uint64(len(metadata)),
		LeafOffset: headerLen + uint64(len(root)+len(metadata)), LeafLength: uint64(len(leaves)),
		DataOffset:          headerLen + uint64(len(root)+len(metadata)+len(leaves)),
		DataLength:          uint64(data.Len()),
		AddressedTiles:      uint64(len(ids)),
		TileEntries:         uint64(len(entries)),
		TileContents:        uint64(len(offsets)),
		Clustered:           true,
		InternalCompression: compressionGzip,
		TileCompression:     compressionNone,
		TileType:            tileTypeMVT,
		MinZoom:             minZoom, MaxZoom: maxZoom,
		MinLonE7: -180e7, MinLatE7: -85e7, MaxLonE7: 180e7, MaxLatE7: 85e7,
	}
	out := append(h.bytes(), root...)
	out = append(out, metadata...)
	out = append(out, leaves...)
	return append(out, data.Bytes()...), nil
}

var errCorrupt = errors.New("corrupt archive")

// Read decodes every tile of an archive held in memory.
func Read(b []byte) (Header, map[uint64][]byte, error) {
	h, err := parseHeader(b)
	if err != nil {
		return Header{}, nil, err
	}
	section := func(offset, length uint64) ([]byte, error) {
		if offset > uint64(len(b)) || length > uint64(len(b))-offset {
			return nil, errCorrupt
		}
		return b[offset : offset+length], nil
	}
	tiles := map[uint64][]byte{}
	var walk func(dir []byte, depth int) error
	walk = func(dir []byte, depth int) error {
		if depth > 1 {
			return errors.New("nested leaf directories are not supported")
		}
		entries, err := parseDirectory(dir, h.InternalCompression)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.RunLength == 0 {
				leaf, err := section(h.LeafOffset+e.Offset, uint64(e.Length))
				if err != nil {
					return err
				}
				if err := walk(leaf, depth+1); err != nil {
					return err
				}
				continue
			}
			content, err := section(h.DataOffset+e.Offset, uint64(e.Length))
			if err != nil {
				return err
			}
			if uint64(len(tiles))+uint64(e.RunLength) > uint64(len(b)) { // one tile costs at least a directory byte
				return errCorrupt
			}
			for i := range uint64(e.RunLength) {
				tiles[e.TileID+i] = content
			}
		}
		return nil
	}
	root, err := section(h.RootOffset, h.RootLength)
	if err != nil {
		return Header{}, nil, err
	}
	if err := walk(root, 0); err != nil {
		return Header{}, nil, err
	}
	return h, tiles, nil
}
