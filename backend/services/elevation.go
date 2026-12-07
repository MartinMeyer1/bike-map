package services

import (
	"context"
	"io"
	"log"
	"time"

	"bike-map/utils"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"github.com/paulmach/orb"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// ElevationSource gives the ground elevation of points: dem.Source.
type ElevationSource interface {
	Elevations(ctx context.Context, points []orb.Point) ([]float64, error)
}

// elevationTimeout bounds the lookup of one GPX's elevations.
const elevationTimeout = 30 * time.Second

// withDEMElevations returns the GPX with the track elevations of src, the
// rest of the file unchanged.
func withDEMElevations(ctx context.Context, src ElevationSource, gpx []byte) ([]byte, error) {
	points, err := utils.TrackPoints(gpx)
	if err != nil {
		return nil, err
	}
	ctx, span := tracer.Start(ctx, "elevation.lookup", trace.WithAttributes(attribute.Int("gpx.points", len(points))))
	defer span.End()
	ctx, cancel := context.WithTimeout(ctx, elevationTimeout)
	defer cancel()
	start := time.Now()
	elevations, err := src.Elevations(ctx, points)
	result := "success"
	if err != nil {
		result = "error"
	}
	demRequestDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(attribute.String("result", result)))
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	return utils.SetTrackElevations(gpx, elevations)
}

// setUploadedDEMElevations replaces the GPX uploaded with a trail by the
// same file with the track elevations of src. If they cannot be had, the
// upload is kept as it is: SetDEMElevationsOfStoredTrails retries at the
// next startup.
func setUploadedDEMElevations(ctx context.Context, src ElevationSource, record *core.Record) {
	files := record.GetUnsavedFiles("file")
	if len(files) != 1 {
		return
	}
	upload := files[0]
	reader, err := upload.Reader.Open()
	if err != nil {
		log.Printf("Elevations of %s: %v", upload.OriginalName, err)
		return
	}
	data, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		log.Printf("Elevations of %s: %v", upload.OriginalName, err)
		return
	}
	corrected, err := withDEMElevations(ctx, src, data)
	if err != nil {
		log.Printf("Elevations of %s kept as uploaded: %v", upload.OriginalName, err)
		return
	}
	file, err := filesystem.NewFileFromBytes(corrected, upload.OriginalName)
	if err != nil {
		log.Printf("Elevations of %s: %v", upload.OriginalName, err)
		return
	}
	record.Set("file", file)
	demTrailsProcessed.Add(ctx, 1)
}

// SetDEMElevationsOfStoredTrails gives every stored GPX not marked yet the
// track elevations of src, one trail at a time. A trail it fails on is
// left as it is, for the next run. Saving a trail updates its tiles
// through the usual hooks.
func SetDEMElevationsOfStoredTrails(ctx context.Context, app core.App, src ElevationSource) {
	trails, err := app.FindAllRecords("trails")
	if err != nil {
		log.Printf("Elevations of stored trails: %v", err)
		return
	}
	updated := 0
	for _, trail := range trails {
		if ctx.Err() != nil {
			return
		}
		name := trail.GetString("file")
		data, err := readGPXFromPocketBase(app, trail, name)
		if err != nil {
			log.Printf("Elevations of trail %s: %v", trail.Id, err)
			continue
		}
		if utils.HasDEMMark(data) {
			continue
		}
		corrected, err := withDEMElevations(ctx, src, data)
		if err != nil {
			log.Printf("Elevations of trail %s left for later: %v", trail.Id, err)
			continue
		}
		file, err := filesystem.NewFileFromBytes(corrected, name)
		if err != nil {
			log.Printf("Elevations of trail %s: %v", trail.Id, err)
			continue
		}

		// Reloaded: the trail may have been edited during the lookup. If its
		// file was replaced, that upload got its own elevations.
		current, err := app.FindRecordById("trails", trail.Id)
		if err != nil || current.GetString("file") != name {
			continue
		}
		current.Set("file", file)
		if err := app.Save(current); err != nil {
			log.Printf("Elevations of trail %s: %v", trail.Id, err)
			continue
		}
		updated++
		demTrailsProcessed.Add(ctx, 1)
	}
	log.Printf("Elevations from the elevation model set for %d stored trails", updated)
}
