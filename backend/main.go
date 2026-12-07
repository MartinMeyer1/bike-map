package main

import (
	"context"
	"log"
	"os"
	"time"

	"bike-map/config"
	"bike-map/services"
	"bike-map/telemetry"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func main() {
	// Telemetry first, so that everything below is traced and logged by it.
	// No-op unless OTEL_EXPORTER_OTLP_ENDPOINT (or a per-signal one) is set.
	shutdownTelemetry, err := telemetry.Setup(context.Background(), os.Stdout)
	if err != nil {
		log.Fatalf("Invalid telemetry configuration: %v", err)
	}

	// Load configuration
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("Invalid configuration: %v", err)
	}

	// Initialize PocketBase app
	app := pocketbase.New()

	// Initialize application service with all dependencies
	appService, err := services.NewAppService(cfg, app)
	if err != nil {
		log.Fatalf("Failed to initialize application service: %v", err)
	}

	// Setup PocketBase hooks
	appService.SetupHooks()

	// OnServe runs after database is ready
	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		// Setup collections (requires DB)
		if err := appService.SetupCollections(); err != nil {
			return err
		}

		// Setup HTTP routes
		appService.SetupRoutes(e)

		// Perform initial trail sync
		appService.SyncAllTrailsAtStartup()

		// In the background: the map is served meanwhile, with the elevations
		// as uploaded until each trail is done.
		go appService.SetDEMElevationsAtStartup()

		return e.Next()
	})

	// Start the application. It returns once PocketBase has stopped serving
	// (SIGTERM included): then the last spans, metrics and logs are flushed.
	log.Printf("Starting BikeMap backend server")
	err = app.Start()
	appService.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := shutdownTelemetry(ctx); err != nil {
		log.Printf("Telemetry shutdown: %v", err)
	}
	if err != nil {
		log.Fatal(err)
	}
}
