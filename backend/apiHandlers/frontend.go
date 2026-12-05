package apiHandlers

import (
	"os"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// FrontendHandler serves the built React app (Vite's dist/).
type FrontendHandler struct {
	dir string
}

func NewFrontendHandler(dir string) *FrontendHandler {
	return &FrontendHandler{dir: dir}
}

func (h *FrontendHandler) SetupRoutes(e *core.ServeEvent) {
	fsys := os.DirFS(h.dir)
	// Unknown paths get index.html so client-side routes survive a reload.
	app := apis.Static(fsys, true)
	// Vite puts a content hash in asset names: a missing one is a stale
	// build reference and must 404, not receive index.html cached for a year.
	assets := apis.Static(fsys, false)

	e.Router.GET("/{"+apis.StaticWildcardParam+"...}", func(re *core.RequestEvent) error {
		path := re.Request.PathValue(apis.StaticWildcardParam)
		if path == "api" || strings.HasPrefix(path, "api/") {
			return re.NotFoundError("", nil)
		}

		header := re.Response.Header()
		if strings.HasPrefix(path, "assets/") {
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
			err := assets(re)
			if err != nil {
				header.Del("Cache-Control")
			}
			return err
		}
		// index.html names the current assets: always revalidate it.
		header.Set("Cache-Control", "no-cache")
		return app(re)
	}).Bind(apis.Gzip())
}
