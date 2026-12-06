package services

import (
	"context"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"path/filepath"

	"bike-map/apiHandlers"
	"bike-map/config"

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
	mbtilesBackup        *MVTBackupMBTiles   // MVTBackup

	// Handlers
	mvtHandler      *apiHandlers.MVTHandler
	authHandler     *apiHandlers.AuthHandler
	metaHandler     *apiHandlers.MetaHandler
	mbtilesHandler  *apiHandlers.MBTilesHandler
	frontendHandler *apiHandlers.FrontendHandler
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
	a.tileGenerator, err = NewMVTGeneratorSQLite(filepath.Join(os.TempDir(), tileDB))
	if err != nil {
		// Without it there are no tiles and the map is empty: fail so the
		// process exits and Docker restarts it, rather than run on silently.
		return fmt.Errorf("the tile database is required to render tiles: %w", err)
	}

	// Initialize MVT service (MVTCache - memory cache)
	a.mvtService = NewMVTService()

	// Initialize MBTiles backup
	a.mbtilesBackup, err = NewMVTBackupMBTiles(a.config.MBTiles.Path)
	if err != nil {
		log.Printf("Failed to initialize MBTiles backup: %v", err)
		log.Printf("Tile backup will not be available")
	}

	// Initialize MBTiles download handler
	a.mbtilesHandler = apiHandlers.NewMBTilesHandler(a.config.MBTiles.Path)

	// Initialize engagement service
	a.engagementService = NewEngagementService(a.app)

	// Initialize OrchestrationService if the MVTGenerator is available
	if a.tileGenerator != nil {
		// Build snapshot config
		snapshotCfg := SnapshotConfig{
			stableSeconds: a.config.MBTiles.SnapshotStableSeconds,
			snapshotDir:   a.config.MBTiles.Path,
		}

		a.orchestrationService = NewOrchestrationService(
			a.tileGenerator,
			a.engagementService,
			a.mvtService,
			a.mbtilesBackup,
			snapshotCfg,
		)
		// Wire TileRequester into MVTService (breaks circular dependency)
		a.mvtService.SetTileRequester(a.orchestrationService)
	}

	// Initialize hook manager service
	a.hookManagerService = NewHookManagerService(
		a.authService,
		a.orchestrationService,
	)

	// Initialize handlers
	if a.mvtService != nil && a.orchestrationService != nil {
		a.mvtHandler = apiHandlers.NewMVTHandler(a.mvtService)
	}
	a.authHandler = apiHandlers.NewAuthHandler(a.authService)
	a.metaHandler = apiHandlers.NewMetaHandler(a.app)
	a.frontendHandler = apiHandlers.NewFrontendHandler(a.config.Server.FrontendDir)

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
	if a.metaHandler != nil {
		a.metaHandler.SetupRoutes(e)
	}

	if a.mvtHandler != nil {
		a.mvtHandler.SetupRoutes(e)
	}

	if a.authHandler != nil {
		a.authHandler.SetupRoutes(e, a.app)
	}

	if a.mbtilesHandler != nil {
		a.mbtilesHandler.SetupRoutes(e)
	}

	a.frontendHandler.SetupRoutes(e)

	// Add custom CORS handling
	e.Router.GET("/*", func(re *core.RequestEvent) error {
		re.Response.Header().Set("Access-Control-Allow-Origin", "*")
		re.Response.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		re.Response.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		return re.Next()
	})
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

	if a.mbtilesBackup != nil {
		if err := a.mbtilesBackup.Close(); err != nil {
			log.Printf("Error closing MBTiles backup: %v", err)
		}
	}

	return nil
}
