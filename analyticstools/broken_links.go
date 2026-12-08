package analyticstools

import (
	"context"

	"hitkeep/api"
)

type brokenLinksInput struct {
	Target
	FilterSet
	CompareFrom string `json:"compare_from,omitempty" jsonschema:"RFC3339 comparison start."`
	CompareTo   string `json:"compare_to,omitempty" jsonschema:"RFC3339 comparison end."`
	api.BrokenLinkFilters
	Limit int `json:"limit,omitempty" jsonschema:"Maximum targets (default 10, maximum 50)."`
}

var BrokenLinks = Define(ToolBrokenLinks, "Get HitKeep Broken Links",
	"Rank 4xx and 5xx pageviews by count for each path and HTTP status. Use path and status_code for referring-page detail. Origin-only referrers do not identify a specific page.",
	func(ctx context.Context, call Call, in brokenLinksInput) (api.BrokenLinksReport, error) {
		if !in.BrokenLinkFilters.Valid() {
			return api.BrokenLinksReport{}, InvalidInput("invalid error report filters")
		}
		params := api.AnalyticsParams{SiteID: call.ID, UserID: call.UserID, Start: call.From, End: call.To, Filters: call.Filters}
		if !call.RangeLocked && (in.CompareFrom != "" || in.CompareTo != "") {
			var err error
			params.CompareStart, params.CompareEnd, err = parseExplicitRange(in.CompareFrom, in.CompareTo, call.MaxRangeDays)
			if err != nil {
				return api.BrokenLinksReport{}, err
			}
		}
		return call.Analytics.GetBrokenLinks(ctx, params, in.BrokenLinkFilters, normalizeLimit(in.Limit), 0)
	})
