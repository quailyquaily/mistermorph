package daemonruntime

import (
	"net/http"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
)

// registerRuntimePluginRoutes serves the Console's Plugins page: the plugins installed in this
// runtime's state folder.
func registerRuntimePluginRoutes(mux *http.ServeMux, authToken string, paths runtimepaths.Paths) {
	handler := plugins.NewHTTPHandler(plugins.HTTPHandlerOptions{
		StateDir: paths.StateDir,
		Active:   func() bool { return paths.PluginsDir != "" },
	})
	for path, serve := range handler.Routes() {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if !checkAuth(r, authToken) {
				writeRuntimeAuthError(w)
				return
			}
			serve(w, r)
		})
	}
}
