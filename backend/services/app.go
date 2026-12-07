package services

import (
	"cmp"
	"context"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"path/filepath"

	"bike-map/apiHandlers"
	"bike-map/config"
	"bike-map/dem"
	"bike-map/telemetry"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// AppService coordinates all application services with proper dependency injection
type AppService struct {
	// Configuration
	config *config.Config

	// PocketBase app reference
	app core.App

	// Core Services
	authService          *AuthService
	collectionService    *CollectionService
	engagementService    *EngagementService
	orchestrationService *OrchestrationService
	hookManagerService   *HookManagerService
	tileGenerator        *MVTGeneratorSQLite // MVTGenerator
	mvtService           *MVTMemoryStorage   // MVTCache
	trailArchive         *TrailArchive       // TrailArchive
	elevations           dem.Source          // ground elevations of GPX track points

	// Handlers
	mvtHandler          *apiHandlers.MVTHandler
	metaHandler         *apiHandlers.MetaHandler
	trailArchiveHandler *apiHandlers.TrailArchiveHandler
	frontendHandler     *apiHandlers.FrontendHandler
	offlineHandler      *apiHandlers.OfflineHandler
	healthHandler       *apiHandlers.HealthHandler
}

// NewAppService creates a new application service with all dependencies properly wired
func NewAppService(cfg *config.Config, app core.App) (*AppService, error) {
	a := &AppService{
		config: cfg,
		app:    app,
	}

	if err := a.initializeServices(); err != nil {
		return nil, err
	}

	return a, nil
}

// initializeServices creates and wires all services
func (a *AppService) initializeServices() error {
	// Initialize auth service
	a.authService = NewAuthService(a.config)

	// Initialize collection service
	a.collectionService = NewCollectionService(a.config, a.authService)

	// Initialize the tile generator (MVTGenerator). Its SQLite file is derived
	// data, rebuilt at every startup, so it lives in the temp dir: out of
	// PocketBase's backups. Named after the data dir so that two instances on
	// one machine do not share it.
	var err error
	dataDir, _ := filepath.Abs(a.app.DataDir())
	tileDB := fmt.Sprintf("bikemap-trails-%08x.db", crc32.ChecksumIEEE([]byte(dataDir)))
	tileIndex := filepath.Join(os.TempDir(), tileDB)
	a.tileGenerator, err = NewMVTGeneratorSQLite(tileIndex)
	if err != nil {
		// Without it there are no tiles and the map is empty: fail so the
		// process exits and Docker restarts it, rather than run on silently.
		return fmt.Errorf("the tile database is required to render tiles: %w", err)
	}

	// Initialize MVT service (MVTCache - memory cache)
	a.mvtService = NewMVTService()

	// The offline file of every trail tile, rebuilt once generation settles
	a.trailArchive = NewTrailArchive(a.tileGenerator)
	a.trailArchiveHandler = apiHandlers.NewTrailArchiveHandler(a.trailArchive)

	// Initialize engagement service
	a.engagementService = NewEngagementService(a.app)

	// Initialize OrchestrationService if the MVTGenerator is available
	if a.tileGenerator != nil {
		// Build snapshot config
		snapshotCfg := SnapshotConfig{stableSeconds: 30}

		a.orchestrationService = NewOrchestrationService(
			a.tileGenerator,
			a.engagementService,
			a.mvtService,
			a.trailArchive,
			snapshotCfg,
		)
		// Wire TileRequester into MVTService (breaks circular dependency)
		a.mvtService.SetTileRequester(a.orchestrationService)
	}

	// Elevations of uploaded GPX come from the same terrain as offline maps.
	a.elevations = dem.Source{Client: telemetry.HTTPClient(), URL: cmp.Or(a.config.Offline.DEMURL, mapterhornPlanet)}

	// Initialize hook manager service
	a.hookManagerService = NewHookManagerService(
		a.authService,
		a.orchestrationService,
		a.elevations,
	)

	// Initialize handlers
	if a.mvtService != nil && a.orchestrationService != nil {
		a.mvtHandler = apiHandlers.NewMVTHandler(a.mvtService)
	}
	a.metaHandler = apiHandlers.NewMetaHandler(a.app, a.config.Server.PublicURL)
	a.frontendHandler = apiHandlers.NewFrontendHandler(a.config.Server.FrontendDir)
	a.offlineHandler = apiHandlers.NewOfflineHandler(offlineSources(telemetry.HTTPClient(), a.config.Offline), offlineLimits)
	a.healthHandler = apiHandlers.NewHealthHandler(healthChecks(a.app, a.tileGenerator))

	if _, err := RegisterGauges(a.app, a.mvtService, tileIndex); err != nil {
		return fmt.Errorf("gauges: %w", err)
	}

	return nil
}

// SetupCollections initializes all required collections
func (a *AppService) SetupCollections() error {
	if err := a.collectionService.EnsureTrailsCollection(a.app); err != nil {
		return err
	}

	if err := a.collectionService.EnsureTrailRatingsCollection(a.app); err != nil {
		return err
	}

	if err := a.collectionService.EnsureTrailCommentsCollection(a.app); err != nil {
		return err
	}

	if err := a.collectionService.EnsureRatingAverageCollection(a.app); err != nil {
		return err
	}

	if err := a.collectionService.ConfigureUsersCollection(a.app); err != nil {
		return err
	}

	if err := a.collectionService.ConfigureGoogleOAuth(a.app); err != nil {
		return err
	}

	if err := a.collectionService.EnsureAdminAccount(a.app); err != nil {
		return err
	}

	return nil
}

// SetupHooks configures all PocketBase event hooks
func (a *AppService) SetupHooks() {
	if a.hookManagerService != nil {
		a.hookManagerService.SetupAllHooks(a.app)
	}
}

// SetupRoutes configures all HTTP routes
func (a *AppService) SetupRoutes(e *core.ServeEvent) {
	apiHandlers.ObserveRequests(e)
	CountUploads(e)
	a.healthHandler.SetupRoutes(e)

	if a.metaHandler != nil {
		a.metaHandler.SetupRoutes(e)
	}

	if a.mvtHandler != nil {
		a.mvtHandler.SetupRoutes(e)
	}

	a.trailArchiveHandler.SetupRoutes(e)

	a.offlineHandler.SetupRoutes(e)
	a.frontendHandler.SetupRoutes(e)
	apiHandlers.CompressGPXDownloads(e)
}

// SyncAllTrailsAtStartup performs initial sync of all trails to generator and generates tiles
func (a *AppService) SyncAllTrailsAtStartup() {
	if a.orchestrationService == nil {
		return
	}

	log.Println("Starting initial sync of all trails...")
	if err := a.orchestrationService.SyncAllTrails(context.Background(), a.app); err != nil {
		log.Printf("Failed to sync trails at startup: %v", err)
	} else {
		log.Println("Successfully synced all trails and generated tiles at startup")
	}
}

// SetDEMElevationsAtStartup gives the stored GPX that predate the elevation
// model, or whose upload could not reach it, their elevations from it.
func (a *AppService) SetDEMElevationsAtStartup() {
	SetDEMElevationsOfStoredTrails(context.Background(), a.app, a.elevations)
}

// Close cleans up all service resources
func (a *AppService) Close() error {
	// Stop the tile worker
	if a.orchestrationService != nil {
		a.orchestrationService.Stop()
	}

	if a.tileGenerator != nil {
		if err := a.tileGenerator.Close(); err != nil {
			log.Printf("Error closing tile generator: %v", err)
		}
	}

	return nil
}

// healthChecks are what the backend cannot serve without: PocketBase's
// database, and the tile index (no tiles, an empty map).
func healthChecks(app core.App, tiles *MVTGeneratorSQLite) map[string]apiHandlers.HealthCheck {
	return map[string]apiHandlers.HealthCheck{
		"database": func(ctx context.Context) error {
			_, err := app.DB().NewQuery("SELECT 1").WithContext(ctx).Execute()
			return err
		},
		"tile_index": tiles.Ping,
	}
}
