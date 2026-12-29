package consolecmd

import (
	"net/http"

	"github.com/quailyquaily/mistermorph/internal/channelruntime/pluginchannel"
)

// pluginWebhookPath is where a channel plugin's webhook is served, before the Console's base path.
const pluginWebhookPath = pluginchannel.WebhookPathPrefix

// handlePluginWebhook serves /webhooks/channel/<id> and the paths below it: the request goes to
// the onWebhook function of the running channel plugin with that id. A channel that is not
// running, does not declare the "webhook" capability or exports no onWebhook is answered 404.
// The route takes no Console session. The sender is a messaging service, and the plugin verifies
// its signature.
func (s *server) handlePluginWebhook(w http.ResponseWriter, r *http.Request) {
	pluginchannel.WebhookHTTPHandler().ServeHTTP(w, r)
}
