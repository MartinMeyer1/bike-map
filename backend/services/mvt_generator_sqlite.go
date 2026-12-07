package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"bike-map/entities"
	"bike-map/interfaces"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/clip"
	"github.com/paulmach/orb/encoding/mvt"
	"github.com/paulmach/orb/encoding/wkb"
	"github.com/paulmach/orb/encoding/wkt"
	"github.com/paulmach/orb/geo"
	"github.com/paulmach/orb/geojson"
	"github.com/paulmach/orb/maptile"
	"github.com/paulmach/orb/maptile/tilecover"
	"github.com/paulmach/orb/simplify"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	_ "modernc.org/sqlite"
)

// MVTGeneratorSQLite renders the trail tiles from a SQLite file. It holds the
// trails as derived data (rebuilt from PocketBase by SyncAllTrails), so only
// the tile being rendered is ever in memory.
//
// Zooms: 6 to 12. From z12 the line is drawn at full detail, so a deeper tile
// would only cut the z12 one in pieces: the frontend source stops at z12
// (SOURCE_MAX_ZOOM in TrailsLayer.tsx) and MapLibre overzooms it.
//
// Tile index: every trail stores the quadkeys of the z12 tiles its line
// crosses. A tile at any zoom covers one contiguous range of z12 quadkeys
// (children of quadkey q are 4q..4q+3), so "which trails cross this tile" is
// one range scan of the primary key, and a trail's tiles at lower zooms are
// its z12 quadkeys shifted right by 2 bits per zoom level.
//
// Simplification: each trail is stored once per tolerance of
// simplificationTolerance, so a low-zoom tile reads a few points per trail
// instead of simplifying every full GPX line on each render.
type MVTGeneratorSQLite struct {
	db      *sql.DB
	minZoom int
	maxZoom int
}

const (
	indexZoom = 12   // max zoom served, and zoom of the quadkeys in trail_tiles
	extent    = 4096 // tile units, as ST_AsMVTGeom's default
)

// geomColumns maps each simplification tolerance (degrees, as in
// get_simplification_tolerance of the former init.sql) to its column.
var geomColumns = map[float64]string{
	0:      "geom",
	0.0005: "geom_s0005",
	0.001:  "geom_s001",
	0.01:   "geom_s01",
}

// simplificationTolerance returns the Douglas-Peucker tolerance, in degrees,
// a trail is drawn with at zoom z: higher zoom, less simplification.
func simplificationTolerance(z int) float64 {
	switch {
	case z >= 12:
		return 0
	case z >= 9:
		return 0.0005
	case z >= 7:
		return 0.001
	default:
		return 0.01
	}
}

const schema = `
DROP TABLE IF EXISTS trail_tiles;
DROP TABLE IF EXISTS trails;

CREATE TABLE trails (
	id         TEXT PRIMARY KEY,
	props      BLOB NOT NULL, -- trailProps as JSON
	geom       BLOB NOT NULL, -- WKB, as in the GPX
	geom_s0005 BLOB NOT NULL,
	geom_s001  BLOB NOT NULL,
	geom_s01   BLOB NOT NULL
);

CREATE TABLE trail_tiles (
	qk       INTEGER NOT NULL, -- quadkey of a z12 tile the trail crosses
	trail_id TEXT NOT NULL,
	PRIMARY KEY (qk, trail_id)
) WITHOUT ROWID;

CREATE INDEX trail_tiles_trail ON trail_tiles (trail_id);
`

// NewMVTGeneratorSQLite opens (or creates) the SQLite file at path and resets
// its schema: the content is derived data, rebuilt at startup.
func NewMVTGeneratorSQLite(path string) (*MVTGeneratorSQLite, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("failed to open tile database: %w", err)
	}
	// One connection: SQLite has a single writer anyway, and the pragmas
	// below are per connection.
	db.SetMaxOpenConns(1)

	for _, stmt := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA busy_timeout = 5000",
		schema,
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to initialise tile database: %w", err)
		}
	}

	return &MVTGeneratorSQLite{db: db, minZoom: 6, maxZoom: indexZoom}, nil
}

// GetMinZoom returns the minimum zoom level for MVT tiles
func (g *MVTGeneratorSQLite) GetMinZoom() int { return g.minZoom }

// GetMaxZoom returns the maximum zoom level for MVT tiles
func (g *MVTGeneratorSQLite) GetMaxZoom() int { return g.maxZoom }

// Ping fails if the tile index cannot be read.
func (g *MVTGeneratorSQLite) Ping(ctx context.Context) error {
	var n int
	err := g.db.QueryRowContext(ctx, "SELECT 1 FROM trail_tiles LIMIT 1").Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // no trail yet
	}
	return err
}

// Close closes the database
func (g *MVTGeneratorSQLite) Close() error { return g.db.Close() }

// trailProps are the properties of a trail in the "trails" layer, computed
// once when the trail is stored. They are the frontend contract
// (MVTTrailProperties in frontend/src/types). Pointers are optional
// properties, left out of the tile when nil.
type trailProps struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Level         string   `json:"level"`
	Tags          *string  `json:"tags"`
	OwnerID       string   `json:"owner_id"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
	GPXFile       string   `json:"gpx_file"`
	BBoxWest      float64  `json:"bbox_west"`
	BBoxSouth     float64  `json:"bbox_south"`
	BBoxEast      float64  `json:"bbox_east"`
	BBoxNorth     float64  `json:"bbox_north"`
	StartLng      float64  `json:"start_lng"`
	StartLat      float64  `json:"start_lat"`
	EndLng        float64  `json:"end_lng"`
	EndLat        float64  `json:"end_lat"`
	DistanceM     float32  `json:"distance_m"`
	ElevationGain float32  `json:"elevation_gain_meters"`
	ElevationLoss float32  `json:"elevation_loss_meters"`
	MinElevation  *float32 `json:"min_elevation_meters"`
	MaxElevation  *float32 `json:"max_elevation_meters"`
	StartElev     *float32 `json:"elevation_start_meters"`
	EndElev       *float32 `json:"elevation_end_meters"`
	RatingAverage float32  `json:"rating_average"`
	RatingCount   int      `json:"rating_count"`
	CommentCount  int      `json:"comment_count"`
	Ridden        bool     `json:"ridden"`
}

func (p *trailProps) properties() geojson.Properties {
	props := geojson.Properties{
		"id": p.ID, "name": p.Name, "description": p.Description, "level": p.Level,
		"owner_id": p.OwnerID, "created_at": p.CreatedAt, "updated_at": p.UpdatedAt,
		"gpx_file":  p.GPXFile,
		"bbox_west": p.BBoxWest, "bbox_south": p.BBoxSouth, "bbox_east": p.BBoxEast, "bbox_north": p.BBoxNorth,
		"start_lng": p.StartLng, "start_lat": p.StartLat, "end_lng": p.EndLng, "end_lat": p.EndLat,
		"distance_m":            p.DistanceM,
		"elevation_gain_meters": p.ElevationGain,
		"elevation_loss_meters": p.ElevationLoss,
		"rating_average":        p.RatingAverage,
		"rating_count":          p.RatingCount,
		"comment_count":         p.CommentCount,
		"ridden":                p.Ridden,
	}
	optional := map[string]any{"tags": p.Tags, "min_elevation_meters": p.MinElevation,
		"max_elevation_meters": p.MaxElevation, "elevation_start_meters": p.StartElev,
		"elevation_end_meters": p.EndElev}
	for k, v := range optional {
		switch v := v.(type) {
		case *string:
			if v != nil {
				props[k] = *v
			}
		case *float32:
			if v != nil {
				props[k] = *v
			}
		}
	}
	return props
}

// CreateTrail stores a new trail
func (g *MVTGeneratorSQLite) CreateTrail(ctx context.Context, trail entities.Trail) error {
	return g.UpdateTrail(ctx, trail)
}

// UpdateTrail stores a trail, replacing any previous version and its tiles
func (g *MVTGeneratorSQLite) UpdateTrail(ctx context.Context, trail entities.Trail) error {
	line, err := wkt.UnmarshalLineString(trail.LineStringWKT)
	if err != nil {
		return fmt.Errorf("invalid trail geometry: %w", err)
	}
	if len(line) < 2 {
		return errors.New("invalid trail geometry: a line needs at least two points")
	}

	props, err := json.Marshal(newTrailProps(trail, line))
	if err != nil {
		return err
	}
	geoms := map[string][]byte{}
	for tolerance, column := range geomColumns {
		simplified := line
		if tolerance > 0 {
			simplified = simplify.DouglasPeucker(tolerance).LineString(line.Clone())
		}
		if geoms[column], err = wkb.Marshal(simplified); err != nil {
			return err
		}
	}

	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM trail_tiles WHERE trail_id = ?`, trail.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO trails (id, props, geom, geom_s0005, geom_s001, geom_s01)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			props = excluded.props, geom = excluded.geom, geom_s0005 = excluded.geom_s0005,
			geom_s001 = excluded.geom_s001, geom_s01 = excluded.geom_s01`,
		trail.ID, props, geoms["geom"], geoms["geom_s0005"], geoms["geom_s001"], geoms["geom_s01"]); err != nil {
		return fmt.Errorf("failed to store trail: %w", err)
	}

	insert, err := tx.PrepareContext(ctx, `INSERT INTO trail_tiles (qk, trail_id) VALUES (?, ?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for tile := range tilecover.LineString(line, indexZoom) {
		if _, err := insert.ExecContext(ctx, int64(tile.Quadkey()), trail.ID); err != nil {
			return fmt.Errorf("failed to index trail tiles: %w", err)
		}
	}

	return tx.Commit()
}

// newTrailProps computes what the tile shows of a trail, from the same inputs
// the former PostGIS trigger and generate_mvt_tile() used, except the length
// (measured on the ground, not in Web Mercator).
func newTrailProps(trail entities.Trail, line orb.LineString) trailProps {
	bound := line.Bound()
	start, end := line[0], line[len(line)-1]
	p := trailProps{
		ID: trail.ID, Name: trail.Name, Description: trail.Description, Level: trail.Level,
		Tags: joinTags(trail.Tags), OwnerID: trail.OwnerID, GPXFile: trail.GPXFile,
		CreatedAt: formatTime(trail.CreatedAt), UpdatedAt: formatTime(trail.UpdatedAt),
		BBoxWest: bound.Min.Lon(), BBoxSouth: bound.Min.Lat(), BBoxEast: bound.Max.Lon(), BBoxNorth: bound.Max.Lat(),
		StartLng: start.Lon(), StartLat: start.Lat(), EndLng: end.Lon(), EndLat: end.Lat(),
		DistanceM:     float32(geo.LengthHaversine(line)),
		RatingAverage: float32(trail.RatingAvg), RatingCount: trail.RatingCount,
		CommentCount: trail.CommentCount, Ridden: trail.Ridden,
	}

	var elevation entities.ElevationData
	if err := json.Unmarshal([]byte(trail.ElevationJSON), &elevation); err == nil {
		p.ElevationGain, p.ElevationLoss = float32(elevation.Gain), float32(elevation.Loss)
		if profile := elevation.Profile; len(profile) > 0 {
			lo, hi := profile[0].Elevation, profile[0].Elevation
			for _, e := range profile {
				lo, hi = math.Min(lo, e.Elevation), math.Max(hi, e.Elevation)
			}
			f := func(v float64) *float32 { r := float32(v); return &r }
			p.MinElevation, p.MaxElevation = f(lo), f(hi)
			p.StartElev, p.EndElev = f(profile[0].Elevation), f(profile[len(profile)-1].Elevation)
		}
	}
	return p
}

// joinTags turns the tags JSON into "a,b,c". Anything but an array, such as
// the JSON null PocketBase stores for an empty field, gives no tags property.
func joinTags(tagsJSON string) *string {
	var tags []any
	if !strings.HasPrefix(strings.TrimSpace(tagsJSON), "[") || json.Unmarshal([]byte(tagsJSON), &tags) != nil {
		return nil
	}
	parts := make([]string, 0, len(tags))
	for _, tag := range tags {
		switch tag := tag.(type) {
		case nil:
		case string:
			parts = append(parts, tag)
		default:
			b, _ := json.Marshal(tag)
			parts = append(parts, string(b))
		}
	}
	joined := strings.Join(parts, ",")
	return &joined
}

func formatTime(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

// DeleteTrail removes a trail and its tiles
func (g *MVTGeneratorSQLite) DeleteTrail(ctx context.Context, trailID string) error {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trail_tiles WHERE trail_id = ?`, trailID); err != nil {
		return fmt.Errorf("failed to delete trail tiles: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM trails WHERE id = ?`, trailID); err != nil {
		return fmt.Errorf("failed to delete trail: %w", err)
	}
	return tx.Commit()
}

// ClearAllTrails removes all trails
func (g *MVTGeneratorSQLite) ClearAllTrails(ctx context.Context) error {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM trail_tiles`); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM trails`)
	if err != nil {
		return fmt.Errorf("failed to clear trails: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	log.Printf("Cleared %d trails from the tile database\n", n)
	return nil
}

// GetTrailTiles returns every tile, from min to max zoom, that the trail
// crosses, sorted by z, x, y.
func (g *MVTGeneratorSQLite) GetTrailTiles(ctx context.Context, trailID string) ([]entities.TileCoordinates, error) {
	return g.tilesOf(ctx, `SELECT qk FROM trail_tiles WHERE trail_id = ?`, trailID)
}

// AllTiles returns every tile, from min to max zoom, that some trail
// crosses, sorted by z, x, y.
func (g *MVTGeneratorSQLite) AllTiles(ctx context.Context) ([]entities.TileCoordinates, error) {
	return g.tilesOf(ctx, `SELECT DISTINCT qk FROM trail_tiles`)
}

// tilesOf expands the z12 quadkeys a query returns to their tiles at every
// served zoom.
func (g *MVTGeneratorSQLite) tilesOf(ctx context.Context, query string, args ...any) ([]entities.TileCoordinates, error) {
	rows, err := g.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get tiles for trail: %w", err)
	}
	defer rows.Close()

	seen := map[entities.TileCoordinates]bool{}
	var tiles []entities.TileCoordinates
	for rows.Next() {
		var qk int64
		if err := rows.Scan(&qk); err != nil {
			return nil, fmt.Errorf("failed to scan tile: %w", err)
		}
		for z := g.minZoom; z <= g.maxZoom; z++ {
			t := maptile.FromQuadkey(uint64(qk)>>(2*(indexZoom-z)), maptile.Zoom(z))
			c := entities.TileCoordinates{Z: z, X: int(t.X), Y: int(t.Y)}
			if !seen[c] {
				seen[c] = true
				tiles = append(tiles, c)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	slices.SortFunc(tiles, func(a, b entities.TileCoordinates) int {
		if a.Z != b.Z {
			return a.Z - b.Z
		}
		if a.X != b.X {
			return a.X - b.X
		}
		return a.Y - b.Y
	})
	return tiles, nil
}

// GetTile renders the tile at c: a "trails" layer with each trail line
// crossing it, and a "trail_endpoints" layer with the start and end markers
// that fall inside it. A tile without trails is empty (no bytes).
func (g *MVTGeneratorSQLite) GetTile(ctx context.Context, c entities.TileCoordinates) ([]byte, error) {
	start := time.Now()
	data, err := g.render(ctx, c)
	if err == nil {
		zoom := metric.WithAttributes(attribute.Int("zoom", c.Z))
		tileRenderDuration.Record(ctx, time.Since(start).Seconds(), zoom)
		if len(data) > 0 {
			tileSize.Record(ctx, int64(len(data)), zoom)
		}
	}
	return data, err
}

func (g *MVTGeneratorSQLite) render(ctx context.Context, c entities.TileCoordinates) ([]byte, error) {
	if c.Z < 0 || c.Z > 30 {
		return nil, fmt.Errorf("invalid zoom %d", c.Z)
	}
	tile := maptile.New(uint32(c.X), uint32(c.Y), maptile.Zoom(c.Z))
	if !tile.Valid() {
		return nil, fmt.Errorf("invalid tile %d/%d/%d", c.Z, c.X, c.Y)
	}

	// The z12 quadkeys under the tile (or the one above it, past z12).
	var lo, hi uint64
	if c.Z <= indexZoom {
		shift := 2 * uint(indexZoom-c.Z)
		lo = tile.Quadkey() << shift
		hi = ((tile.Quadkey() + 1) << shift) - 1
	} else {
		lo = tile.Quadkey() >> (2 * uint(c.Z-indexZoom))
		hi = lo
	}

	// Simplified geometry is clipped hard to the tile; full-detail geometry is
	// given a margin so joins across a tile seam stay continuous.
	tolerance := simplificationTolerance(c.Z)
	buffer := 0.0
	if tolerance == 0 {
		buffer = 64
	}

	rows, err := g.db.QueryContext(ctx, `
		SELECT props, `+geomColumns[tolerance]+` FROM trails
		WHERE id IN (SELECT trail_id FROM trail_tiles WHERE qk BETWEEN ? AND ?)
		ORDER BY id`, int64(lo), int64(hi))
	if err != nil {
		return nil, fmt.Errorf("failed to get tile: %w", err)
	}
	defer rows.Close()

	lines := geojson.NewFeatureCollection()
	endpoints := geojson.NewFeatureCollection()
	for rows.Next() {
		var propsJSON, geomWKB []byte
		if err := rows.Scan(&propsJSON, &geomWKB); err != nil {
			return nil, fmt.Errorf("failed to scan trail: %w", err)
		}
		var p trailProps
		if err := json.Unmarshal(propsJSON, &p); err != nil {
			return nil, fmt.Errorf("trail props: %w", err)
		}
		geom, err := wkb.Unmarshal(geomWKB)
		if err != nil {
			return nil, fmt.Errorf("trail geometry: %w", err)
		}
		line, ok := geom.(orb.LineString)
		if !ok {
			return nil, fmt.Errorf("trail geometry is %T", geom)
		}

		if clipped := lineInTile(line, tile, buffer); clipped != nil {
			f := geojson.NewFeature(clipped)
			f.Properties = p.properties()
			lines.Append(f)
		}

		// A point belongs to exactly one tile (maptile.At floors), so a marker
		// near a seam is never emitted twice. MapLibre draws a symbol across
		// the tile edge anyway.
		for _, e := range []struct {
			role  string
			point orb.Point
		}{{"start", orb.Point{p.StartLng, p.StartLat}}, {"end", orb.Point{p.EndLng, p.EndLat}}} {
			if maptile.At(e.point, tile.Z) != tile {
				continue
			}
			f := geojson.NewFeature(snapPoint(toTile(e.point, tile)))
			f.Properties = geojson.Properties{"trail_id": p.ID, "level": p.Level, "role": e.role}
			endpoints.Append(f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var layers mvt.Layers
	if len(lines.Features) > 0 {
		layers = append(layers, mvt.NewLayer("trails", lines))
	}
	if len(endpoints.Features) > 0 {
		layers = append(layers, mvt.NewLayer("trail_endpoints", endpoints))
	}
	if len(layers) == 0 {
		return []byte{}, nil
	}
	// orb's NewLayer says version 1, but writes geometry by spec v2.
	for _, l := range layers {
		l.Version = 2
	}
	return mvt.Marshal(layers)
}

// toTile projects a WGS84 point to the tile's coordinates (0..extent, y down),
// through Web Mercator like ST_Transform(…, 3857) + ST_AsMVTGeom.
func toTile(p orb.Point, tile maptile.Tile) orb.Point {
	n := math.Exp2(float64(tile.Z))
	lat := p.Lat() * math.Pi / 180
	x := (p.Lon() + 180) / 360 * n
	y := (1 - math.Log(math.Tan(lat)+1/math.Cos(lat))/math.Pi) / 2 * n
	return orb.Point{(x - float64(tile.X)) * extent, (y - float64(tile.Y)) * extent}
}

func snapPoint(p orb.Point) orb.Point {
	return orb.Point{math.RoundToEven(p[0]), math.RoundToEven(p[1])}
}

// lineInTile projects a line to the tile, clips it to the tile plus buffer
// and snaps it to the integer grid, dropping repeated points. Parts that
// collapse to a single point are dropped, and nil means nothing is left: what
// ST_AsMVTGeom does with clip_geom on.
func lineInTile(line orb.LineString, tile maptile.Tile, buffer float64) orb.Geometry {
	projected := make(orb.LineString, len(line))
	for i, p := range line {
		projected[i] = toTile(p, tile)
	}
	box := orb.Bound{Min: orb.Point{-buffer, -buffer}, Max: orb.Point{extent + buffer, extent + buffer}}

	var parts orb.MultiLineString
	for _, part := range clip.LineString(box, projected) {
		var snapped orb.LineString
		for _, p := range part {
			p = snapPoint(p)
			if len(snapped) == 0 || snapped[len(snapped)-1] != p {
				snapped = append(snapped, p)
			}
		}
		if len(snapped) >= 2 {
			parts = append(parts, snapped)
		}
	}

	switch len(parts) {
	case 0:
		return nil
	case 1:
		return parts[0]
	default:
		return parts
	}
}

// Compile-time check to ensure MVTGeneratorSQLite implements interfaces.MVTGenerator
var _ interfaces.MVTGenerator = (*MVTGeneratorSQLite)(nil)
