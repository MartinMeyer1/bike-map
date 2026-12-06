package apiHandlers

import (
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// CompressGPXDownloads gzips the trails' GPX files PocketBase serves: the
// elevation profile downloads one for every trail opened, and GPX shrinks
// several times. Only them: offline archives are streamed with their
// length and served by range.
func CompressGPXDownloads(e *core.ServeEvent) {
	gzip := apis.Gzip()
	e.Router.BindFunc(func(re *core.RequestEvent) error {
		path := re.Request.URL.Path
		if strings.HasPrefix(path, "/api/files/") && strings.HasSuffix(path, ".gpx") {
			return gzip.Func(re)
		}
		return re.Next()
	})
}
