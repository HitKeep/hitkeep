package server

import (
	"cmp"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"hitkeep/appurl"
)

const agentSetupMarkdown = `# Set up HitKeep

## Connect an analytics client

Use the Streamable HTTP endpoint %s when MCP is enabled. Replace URL in the command
for your client with that endpoint.

Claude Code:

    claude mcp add --transport http hitkeep URL

Codex:

    codex mcp add hitkeep --url URL

In Grok or another client that supports remote MCP, add the endpoint as a Streamable
HTTP server. Follow its OAuth discovery challenge, sign in, and approve only the intended
sites and read scopes (sites:read and analytics:read). Alternatively, configure a scoped
API-client token as an Authorization: Bearer header in the client's secret settings.
List the sites available to the connection to verify access.

## Install the official analytics skills

From the intended project, run the following command and select your client:

    npx skills add HitKeep/skills

## Install and verify tracking

For %s, check the existing integration first. For a browser installation, add this
snippet once in the shared page head, including error pages:

    <script async src="%s" referrerpolicy="no-referrer"></script>

For a custom tracking domain, npm, WordPress, or server-side tracking, use the site's
selected installation method and options in Settings → Tracking.

Visit a page and confirm its first hit in the tracking verifier. Visit a known error page
and check Broken links for its path and 4xx or 5xx status. Modern browsers report the
navigation responseStatus automatically. For SPA errors or browsers without that field,
set data-hk-status on the html element before tracking the pageview.

If contact-click tracking is wanted, enable data-enable-tel-clicks="true" and/or
data-enable-mailto-clicks="true" on the script. Click a test link and verify tel_click
or mailto_click in Events. Keep phone numbers and email addresses out of event data.
`

const cloudflareWorkerSetupMarkdown = `# Install HitKeep on Cloudflare

In the Worker or Pages project for %s, install the package.

    npm install @hitkeep/cloudflare-worker@0.1.0-beta.6
    node node_modules/@hitkeep/cloudflare-worker/dist/cli.js --help

%s

For Pages, init creates functions/_middleware.ts only if neither that file nor
functions/_middleware.js exists. If you already have middleware, add HitKeep to
its request chain. Use the createHitKeepMiddleware example in Site settings →
Tracking. Pass the Pages context directly in onRequest and require HITKEEP_TOKEN.
For Workers, wrap the existing fetch handler with withHitKeep. Configure the endpoint
as %s, use the selected site ID, read the token from env.HITKEEP_TOKEN, and set
mode to 'hybrid'. Keep any existing application middleware in the request chain.

Update the existing script URL in place. Keep the tracker options and proxy prefix.
Use this tag for a new installation.

    <script defer src="/hk/hk.js?v=20261211"></script>

When upgrading from before beta.5, use a fresh, stable v value once and refresh
cached HTML. Old immutable scripts can remain in browser and edge caches.
Preserve the original User-Agent when forwarding browser requests.

After deploying, check the versioned script in the browser’s Network panel.
Confirm one new pageview in Site settings → Tracking. Match the path and time
in Live. A script response or HTTP 202 alone cannot verify collection.
With visible time enabled, switch tabs after a few seconds and check for POST
/hk/ingest/visible-time. Confirm measurements in HitKeep before marking a gap resolved.
When retiring the Worker, revoke its credential in Settings → API Clients.
`

var setupCommandURL = regexp.MustCompile(`^[a-zA-Z0-9:/%._-]+$`)
var setupHostname = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validSetupHostname(host string) bool {
	return len(host) <= 253 && setupHostname.MatchString(host)
}

func (s *Server) agentSetupPrompt(w http.ResponseWriter, r *http.Request) {
	base := s.discoveryBase()
	if base == nil {
		if strings.TrimSpace(s.conf.PublicURL) != "" {
			http.Error(w, "Invalid instance public URL", http.StatusServiceUnavailable)
			return
		}
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		u, err := url.Parse(scheme + "://" + r.Host)
		if err != nil || u.Host != r.Host || u.User != nil || u.Host == "" {
			http.Error(w, "Invalid request host", http.StatusBadRequest)
			return
		}
		host := strings.ToLower(u.Hostname())
		_, ipErr := netip.ParseAddr(host)
		if !validSetupHostname(host) && ipErr != nil {
			http.Error(w, "Invalid request host", http.StatusBadRequest)
			return
		}
		if port := u.Port(); port != "" {
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				http.Error(w, "Invalid request port", http.StatusBadRequest)
				return
			}
		}
		base = u
	}

	target := "the site selected in HitKeep"
	if site := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("site"))); site != "" {
		if !validSetupHostname(site) {
			http.Error(w, "Expected a site hostname", http.StatusBadRequest)
			return
		}
		target = "`" + site + "`"
	}
	if r.URL.Query().Get("integration") == "cloudflare-worker" {
		origin := strings.TrimRight(base.String(), "/")
		setup := "OAuth setup is unavailable. Have the owner store the site credential as the HITKEEP_TOKEN Wrangler secret using the manual guide at https://hitkeep.com/guides/integrations/cloudflare-worker/."
		if base.Scheme == "https" && s.ctx != nil && s.ctx.OAuthProvider != nil && !strings.Contains(origin, "%") {
			argument := s.ctx.OAuthProvider.Issuer()
			if !setupCommandURL.MatchString(argument) {
				argument = "'" + strings.ReplaceAll(argument, "'", `'"'"'`) + "'"
			}
			setup = `Use the manual guide at https://hitkeep.com/guides/integrations/cloudflare-worker/
if discovery is unavailable through your proxy. Otherwise, sign in to Wrangler.
Append --worker or --pages --project YOUR_PROJECT for
the intended target. Have the owner approve this site. Even --dry-run creates
a real token after approval. Normal setup stores it in the HITKEEP_TOKEN secret.

    node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url ` + argument
		}
		text := fmt.Sprintf(cloudflareWorkerSetupMarkdown, target, setup, origin)
		s.writeDiscovery(w, r, "text/markdown; charset=utf-8", []byte(text))
		return
	}
	endpoint := appurl.Path(base.String(), cmp.Or(s.conf.MCPPath, "/mcp"))
	tracker := appurl.Path(base.String(), "/hk.js")
	text := fmt.Sprintf(agentSetupMarkdown, endpoint, target, tracker)
	s.writeDiscovery(w, r, "text/markdown; charset=utf-8", []byte(text))
}
