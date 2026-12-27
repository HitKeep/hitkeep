package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"hitkeep/analyticstools"
)

const (
	helpMCPURI     = "hitkeep://help/mcp"
	helpMetricsURI = "hitkeep://help/metrics"
	docsLLMSURI    = "hitkeep://docs/llms"
)

func (s *service) registerResources(server *mcp.Server) {
	server.AddResource(&mcp.Resource{
		URI:         helpMCPURI,
		Name:        "hitkeep-mcp-help",
		Title:       "HitKeep MCP Help",
		Description: "Usage guidance for the official HitKeep MCP server.",
		MIMEType:    "text/markdown",
	}, s.readResource)
	server.AddResource(&mcp.Resource{
		URI:         helpMetricsURI,
		Name:        "hitkeep-metric-definitions",
		Title:       "HitKeep Metric Definitions",
		Description: "Definitions for core HitKeep analytics metrics returned by MCP tools.",
		MIMEType:    "text/markdown",
	}, s.readResource)
	if s.docs != nil {
		server.AddResource(&mcp.Resource{
			URI:         docsLLMSURI,
			Name:        "hitkeep-docs-llms",
			Title:       "HitKeep LLM Docs Catalog",
			Description: "The official HitKeep llms.txt catalog.",
			MIMEType:    "text/markdown",
		}, s.readResource)
		server.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "hitkeep://docs/{+path}",
			Name:        "hitkeep-docs-page",
			Title:       "HitKeep Docs Page",
			Description: "Official HitKeep documentation page returned as markdown.",
			MIMEType:    "text/markdown",
		}, s.readResource)
	}
}

func (s *service) readResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	if req == nil || req.Params == nil {
		return nil, errors.New("resource URI is required")
	}
	uri := req.Params.URI
	var text string
	switch uri {
	case helpMCPURI:
		text = s.mcpHelpMarkdown(ctx)
	case helpMetricsURI:
		text = metricDefinitionsMarkdown()
	default:
		if s.docs == nil {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		page, err := s.docs.GetMarkdown(ctx, uri)
		if errors.Is(err, analyticstools.ErrDocNotFound) {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		if err != nil {
			return nil, err
		}
		text = page.Markdown
	}

	return markdownResource(uri, text), nil
}

func markdownResource(uri, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      uri,
			MIMEType: "text/markdown",
			Text:     text,
		}},
	}
}

func metricDefinitionsMarkdown() string {
	return `# HitKeep Metric Definitions

- **Total pageviews**: Count of tracked pageview hits in the selected range.
- **Unique sessions**: Count of distinct cookieless sessions observed in the selected range.
- **Bounce rate**: Share of sessions with only one pageview.
- **Average session duration**: Mean session duration in seconds, triangulating browser foreground visible time (` + "`page_visible_time`" + `) with automatic next-hit timestamp fallback.
- **Pages per session**: Average pageviews per session.
- **Live visitors**: Distinct sessions seen in the last five minutes.
- **Top pages**: Highest pageview paths in the selected range.
- **Top referrers**: Highest referrer groups after HitKeep's referrer normalization.
- **Entry journeys**: Sessions grouped by first-touch source and landing page, reporting next page (or exit), share or goal conversion rate, and triangulated median landing dwell (` + "`median_duration_seconds`" + `).
- **Goal conversions**: Count of goal matches in the selected range.
- **Funnel step timing**: Wall-clock median elapsed seconds between matched steps (` + "`median_seconds_from_previous`" + `), overall first-to-last step median (` + "`overall_median_seconds`" + `), and triangulated median page dwell (` + "`median_dwell_seconds`" + `) on path steps. Omitted means insufficient timing evidence, not zero.
- **Funnel breakdowns**: First-touch session grouping across supported dimensions (top N named segments ranked by step-1 entries; remaining sessions aggregate into ` + "`Other`" + `).
- **Ecommerce revenue**: Purchase revenue less recorded refunds in the selected range. Mixed currencies require separate reports.
- **Checkout**: checkout_conversion_rate compares order events with checkout start events and can exceed 100%. checkout_completion_rate measures distinct checkout sessions with a strictly later purchase. order_linkage_rate measures orders with an earlier start in the same session. Both steps must match the report range and filters. Unlinked orders cannot establish abandonment.
- **AI fetches**: Server-side crawler fetch records from known AI assistants.
- **AI-referred visits**: Human visits with AI assistant referrers.
`
}
