package services

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	"bike-map/apiHandlers"
	"bike-map/entities"
	"bike-map/utils"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/router"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

// HookManagerService manages all PocketBase event hooks with proper decoupling
type HookManagerService struct {
	authService          *AuthService
	orchestrationService *OrchestrationService
	elevations           ElevationSource // nil: GPX elevations are kept as uploaded
}

// NewHookManagerService creates a new hook manager service
func NewHookManagerService(
	authService *AuthService,
	orchestrationService *OrchestrationService,
	elevations ElevationSource,
) *HookManagerService {
	return &HookManagerService{
		authService:          authService,
		orchestrationService: orchestrationService,
		elevations:           elevations,
	}
}

// SetupAllHooks configures all PocketBase event hooks
func (h *HookManagerService) SetupAllHooks(app core.App) {
	h.setupMetricHooks(app) // first: they wrap the other hooks
	h.setupUserHooks(app)
	h.setupTrailHooks(app)
	h.setupEngagementHooks(app)
	h.setupFileDownloadHooks(app)
}

// setupUserHooks configures user-related hooks
func (h *HookManagerService) setupUserHooks(app core.App) {
	// User creation hook - set default role
	app.OnRecordCreateRequest().BindFunc(func(e *core.RecordRequestEvent) error {
		if e.Collection.Name == "users" {
			// Set default role to "Viewer" for new users
			e.Record.Set("role", h.authService.GetDefaultRole())
		}
		return e.Next()
	})

	// User update hook - prevent role changes by non-admins
	app.OnRecordUpdateRequest().BindFunc(func(e *core.RecordRequestEvent) error {
		if e.Collection.Name == "users" {
			// Ignore for superusers
			if e.HasSuperuserAuth() {
				return e.Next()
			}

			reqInfo, err := e.RequestInfo()
			if err != nil {
				return err
			}

			// Get the current record from the DB
			origRecord := e.Record.Original()

			// Check if the "role" field is being changed
			oldRole := origRecord.GetString("role")
			newRole := e.Record.GetString("role")

			if oldRole != newRole {
				// Check if the current user is an admin
				if !h.authService.CanManageUsers(reqInfo.Auth) {
					return apis.NewForbiddenError("You are not allowed to change your own role.", nil)
				}
			}
			return e.Next()
		}
		return e.Next()
	})
}

// setupTrailHooks configures trail-related hooks
func (h *HookManagerService) setupTrailHooks(app core.App) {
	// Trail creation request validation
	app.OnRecordCreateRequest().BindFunc(func(e *core.RecordRequestEvent) error {
		if e.Collection.Name == "trails" {
			if err := validateUploadedGPX(e.Request.Context(), e.Record); err != nil {
				return err
			}
			if h.elevations != nil {
				setUploadedDEMElevations(e.Request.Context(), h.elevations, e.Record)
			}

			// Ignore for superusers
			if e.HasSuperuserAuth() {
				return e.Next()
			}

			reqInfo, _ := e.RequestInfo()

			// Check if authenticated user exists
			if reqInfo.Auth == nil {
				return apis.NewForbiddenError("Authentication required", nil)
			}

			// Check if user has permission to create trails
			if !h.authService.CanCreateTrails(reqInfo.Auth) {
				return apis.NewForbiddenError("Only users with Editor or Admin role can create trails", nil)
			}
		}
		return e.Next()
	})

	// Trail update request: validate a replacement GPX and set its elevations,
	// and hand the trail to whoever confirms it. An unridden trail is a
	// proposal any editor may edit; the user who marks it ridden vouches for
	// it and becomes its owner.
	app.OnRecordUpdateRequest().BindFunc(func(e *core.RecordRequestEvent) error {
		if e.Collection.Name == "trails" {
			if err := validateUploadedGPX(e.Request.Context(), e.Record); err != nil {
				return err
			}
			if h.elevations != nil {
				setUploadedDEMElevations(e.Request.Context(), h.elevations, e.Record)
			}

			confirmed := !e.Record.Original().GetBool("ridden") && e.Record.GetBool("ridden")
			if confirmed && !e.HasSuperuserAuth() {
				reqInfo, err := e.RequestInfo()
				if err != nil {
					return err
				}
				if reqInfo.Auth != nil {
					e.Record.Set("owner", reqInfo.Auth.Id)
				}
			}
		}
		return e.Next()
	})

	// Trail lifecycle hooks
	if h.orchestrationService != nil {
		// After trail creation
		app.OnRecordAfterCreateSuccess().BindFunc(func(e *core.RecordEvent) error {
			if e.Record.Collection().Name == "trails" {
				h.handleTrailCreated(app, e.Record)
			}
			return e.Next()
		})

		// After trail update
		app.OnRecordAfterUpdateSuccess().BindFunc(func(e *core.RecordEvent) error {
			if e.Record.Collection().Name == "trails" {
				h.handleTrailUpdated(app, e.Record)
			}
			return e.Next()
		})

		// After trail deletion
		app.OnRecordAfterDeleteSuccess().BindFunc(func(e *core.RecordEvent) error {
			if e.Record.Collection().Name == "trails" {
				h.handleTrailDeleted(e.Record)
			}
			return e.Next()
		})
	}
}

// setupEngagementHooks configures engagement-related hooks (ratings and comments)
func (h *HookManagerService) setupEngagementHooks(app core.App) {
	if h.orchestrationService == nil {
		return
	}

	// Rating hooks
	app.OnRecordAfterCreateSuccess().BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Collection().Name == "trail_ratings" {
			h.handleRatingCreated(app, e.Record)
		}
		return e.Next()
	})

	app.OnRecordAfterUpdateSuccess().BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Collection().Name == "trail_ratings" {
			h.handleRatingUpdated(app, e.Record)
		}
		return e.Next()
	})

	app.OnRecordAfterDeleteSuccess().BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Collection().Name == "trail_ratings" {
			h.handleRatingDeleted(app, e.Record)
		}
		return e.Next()
	})

	// Comment hooks
	app.OnRecordAfterCreateSuccess().BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Collection().Name == "trail_comments" {
			h.handleCommentCreated(app, e.Record)
		}
		return e.Next()
	})

	app.OnRecordAfterDeleteSuccess().BindFunc(func(e *core.RecordEvent) error {
		if e.Record.Collection().Name == "trail_comments" {
			h.handleCommentDeleted(app, e.Record)
		}
		return e.Next()
	})
}

// setupFileDownloadHooks configures file download hooks
func (h *HookManagerService) setupFileDownloadHooks(app core.App) {
	app.OnFileDownloadRequest().BindFunc(func(e *core.FileDownloadRequestEvent) error {
		// Only process GPX files from trails collection
		if e.Collection.Name != "trails" {
			return e.Next()
		}

		// Get trail name for the filename
		trailName := e.Record.GetString("name")
		if trailName == "" {
			trailName = "trail"
		}

		// Sanitize filename (replace invalid characters)
		sanitizedName := sanitizeFilename(trailName)

		// Read the original GPX file
		fsys, err := app.NewFilesystem()
		if err != nil {
			log.Printf("Failed to create filesystem: %v", err)
			return e.Next()
		}
		defer fsys.Close()

		// Read file content
		fileReader, err := fsys.GetReader(e.ServedPath)
		if err != nil {
			log.Printf("Failed to read GPX file: %v", err)
			return e.Next()
		}
		defer fileReader.Close()

		// Parse GPX
		var gpx entities.GPX
		if err := xml.NewDecoder(fileReader).Decode(&gpx); err != nil {
			log.Printf("Failed to parse GPX file: %v", err)
			return e.Next()
		}

		// Update GPX metadata with trail name
		for i := range gpx.Tracks {
			gpx.Tracks[i].Name = trailName
		}

		// Marshal back to XML
		xmlData, err := xml.MarshalIndent(gpx, "", " ")
		if err != nil {
			log.Printf("Failed to marshal GPX: %v", err)
			return e.Next()
		}

		// Add XML header
		xmlContent := []byte(xml.Header + string(xmlData))

		// Set custom filename in Content-Disposition header
		filename := sanitizedName + ".gpx"
		e.Response.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		e.Response.Header().Set("Content-Type", "application/gpx+xml")

		// Write modified content
		e.Response.WriteHeader(200)
		if _, err := e.Response.Write(xmlContent); err != nil {
			log.Printf("Failed to write GPX response: %v", err)
		}

		return nil
	})
}

// validateUploadedGPX refuses a GPX file, newly uploaded to a trail, that the
// tile pipeline cannot turn into a line: the trail would exist in PocketBase
// but never appear on the map.
func validateUploadedGPX(ctx context.Context, record *core.Record) error {
	files := record.GetUnsavedFiles("file")
	if len(files) == 0 {
		return nil
	}
	_, span := tracer.Start(ctx, "gpx.validate")
	defer span.End()
	for _, file := range files {
		reader, err := file.Reader.Open()
		if err != nil {
			return invalidGPXError{apis.NewBadRequestError("Could not read the GPX file.", nil)}
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			return invalidGPXError{apis.NewBadRequestError("Could not read the GPX file.", nil)}
		}
		if _, err := utils.ParseGPXFile(data); err != nil {
			span.SetStatus(codes.Error, err.Error())
			return invalidGPXError{apis.NewBadRequestError("The GPX file contains no usable track: "+err.Error(), nil)}
		}
	}
	return nil
}

// invalidGPXError is the 400 of an unusable GPX, told apart in the metrics.
type invalidGPXError struct{ *router.ApiError }

func (e invalidGPXError) Unwrap() error { return e.ApiError }

// CountUploads counts trail uploads by result. A route middleware, not a
// hook: PocketBase checks the create rule before the request hooks run.
func CountUploads(e *core.ServeEvent) {
	e.Router.BindFunc(func(re *core.RequestEvent) error {
		if re.Request.Pattern != "POST /api/collections/{collection}/records" || re.Request.PathValue("collection") != "trails" {
			return re.Next()
		}
		err := re.Next()
		var invalid invalidGPXError
		result := "success"
		switch status := apiHandlers.ResponseStatus(re, err); {
		case errors.As(err, &invalid):
			result = "invalid_gpx"
		case status >= 500:
			result = "error"
		case status >= 400:
			result = "refused"
		}
		trailUploads.Add(re.Request.Context(), 1, metric.WithAttributes(attribute.String("result", result)))
		return err
	})
}

// setupMetricHooks counts what users do through the API. Request hooks, not
// model ones: fixtures, the startup sync and the elevation pass do not
// count.
func (h *HookManagerService) setupMetricHooks(app core.App) {
	count := func(counter metric.Int64Counter, collection string) func(e *core.RecordRequestEvent) error {
		return func(e *core.RecordRequestEvent) error {
			err := e.Next()
			if err == nil && e.Collection.Name == collection {
				counter.Add(e.Request.Context(), 1)
			}
			return err
		}
	}
	app.OnRecordUpdateRequest().BindFunc(count(trailUpdates, "trails"))
	app.OnRecordDeleteRequest().BindFunc(count(trailDeletes, "trails"))
	app.OnRecordCreateRequest().BindFunc(count(ratingsCreated, "trail_ratings"))
	app.OnRecordCreateRequest().BindFunc(count(commentsCreated, "trail_comments"))

	// Production signs in with Google only (users are OAuth2-only): the
	// first sign-in creates the user. Password sign-ins are counted should
	// they be enabled (the e2e tests do).
	login := func(r *core.RequestEvent, provider string) {
		ctx := context.Background()
		if r.Request != nil {
			ctx = r.Request.Context()
		}
		authLogins.Add(ctx, 1, metric.WithAttributes(attribute.String("provider", provider)))
	}
	app.OnRecordAuthWithOAuth2Request().BindFunc(func(e *core.RecordAuthWithOAuth2RequestEvent) error {
		isNew := e.IsNewRecord // e.Next() sets the record
		err := e.Next()
		if err == nil && e.Collection.Name == "users" {
			login(e.RequestEvent, e.ProviderName)
			if isNew {
				userSignups.Add(context.Background(), 1)
			}
		}
		return err
	})
	app.OnRecordAuthWithPasswordRequest().BindFunc(func(e *core.RecordAuthWithPasswordRequestEvent) error {
		err := e.Next()
		if err == nil && e.Collection.Name == "users" {
			login(e.RequestEvent, "password")
		}
		return err
	})

	app.OnFileDownloadRequest().BindFunc(func(e *core.FileDownloadRequestEvent) error {
		if e.Collection.Name == "trails" {
			gpxDownloads.Add(e.Request.Context(), 1)
		}
		return e.Next()
	})
}

// sanitizeFilename removes or replaces invalid characters from filenames
func sanitizeFilename(name string) string {
	// Replace invalid filename characters with underscores
	invalid := []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"}
	sanitized := name
	for _, char := range invalid {
		sanitized = strings.ReplaceAll(sanitized, char, "_")
	}
	return sanitized
}

// Trail event handlers - delegate to OrchestrationService

func (h *HookManagerService) handleTrailCreated(app core.App, record *core.Record) {
	if err := h.orchestrationService.HandleTrailCreated(context.Background(), app, record.Id); err != nil {
		log.Printf("Failed to handle trail creation %s: %v", record.Id, err)
	}
}

func (h *HookManagerService) handleTrailUpdated(app core.App, record *core.Record) {
	if err := h.orchestrationService.HandleTrailUpdated(context.Background(), app, record.Id); err != nil {
		log.Printf("Failed to handle trail update %s: %v", record.Id, err)
	}
}

func (h *HookManagerService) handleTrailDeleted(record *core.Record) {
	if err := h.orchestrationService.HandleTrailDeleted(context.Background(), record.Id); err != nil {
		log.Printf("Failed to handle trail deletion %s: %v", record.Id, err)
	}
}

// Rating event handlers - delegate to OrchestrationService

func (h *HookManagerService) handleRatingCreated(app core.App, record *core.Record) {
	trailID := record.GetString("trail")
	if trailID == "" {
		log.Printf("Warning: Rating created without trail ID")
		return
	}
	if err := h.orchestrationService.HandleRatingCreated(context.Background(), app, trailID); err != nil {
		log.Printf("Failed to handle rating creation for trail %s: %v", trailID, err)
	}
}

func (h *HookManagerService) handleRatingUpdated(app core.App, record *core.Record) {
	trailID := record.GetString("trail")
	if trailID == "" {
		log.Printf("Warning: Rating updated without trail ID")
		return
	}
	if err := h.orchestrationService.HandleRatingUpdated(context.Background(), app, trailID); err != nil {
		log.Printf("Failed to handle rating update for trail %s: %v", trailID, err)
	}
}

func (h *HookManagerService) handleRatingDeleted(app core.App, record *core.Record) {
	trailID := record.GetString("trail")
	if trailID == "" {
		log.Printf("Warning: Rating deleted without trail ID")
		return
	}
	if err := h.orchestrationService.HandleRatingDeleted(context.Background(), app, trailID); err != nil {
		log.Printf("Failed to handle rating deletion for trail %s: %v", trailID, err)
	}
}

// Comment event handlers - delegate to OrchestrationService

func (h *HookManagerService) handleCommentCreated(app core.App, record *core.Record) {
	trailID := record.GetString("trail")
	if trailID == "" {
		log.Printf("Warning: Comment created without trail ID")
		return
	}
	if err := h.orchestrationService.HandleCommentCreated(context.Background(), app, trailID); err != nil {
		log.Printf("Failed to handle comment creation for trail %s: %v", trailID, err)
	}
}

func (h *HookManagerService) handleCommentDeleted(app core.App, record *core.Record) {
	trailID := record.GetString("trail")
	if trailID == "" {
		log.Printf("Warning: Comment deleted without trail ID")
		return
	}
	if err := h.orchestrationService.HandleCommentDeleted(context.Background(), app, trailID); err != nil {
		log.Printf("Failed to handle comment deletion for trail %s: %v", trailID, err)
	}
}
