package analyticstools

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
)

const (
	ToolDataForSEOCitations = "hitkeep_get_dataforseo_citations"
	ToolAIActivity          = "hitkeep_get_ai_activity"
	ToolTrackingStatus      = "hitkeep_get_tracking_status"
	ToolExcludedCrawlers    = "hitkeep_get_excluded_crawlers"
	ToolVisibleTime         = "hitkeep_get_visible_time"
	ToolGA4Views            = "hitkeep_get_ga4_views"
)

var (
	DataForSEOCitations = Define(ToolDataForSEOCitations, "Saved DataForSEO AI visibility",
		"Read local source-only AI visibility snapshots, cited AI prompts, and saved AI keyword search volumes. No provider call or charge. Use up to 90 days of capture times [from,to). Compare matching markets and platforms. Never sum snapshots. If truncated, narrow the date range or market. no_data means no matching row, and an empty list means no saved evidence. Mentions and estimated AI search volume are not visits.", dataForSEOCitations)
	AIActivity = Define(ToolAIActivity, "AI activity",
		"Separate tracked AI hits, server-log fetches and AI referral sessions. Requests combine hits and fetches. Never sum referral sessions across buckets or infer citations. Only path and AI filters can narrow log requests. Network metrics cover log requests only.", aiActivity)
	TrackingStatus = Define(ToolTrackingStatus, "Tracking status",
		"Read the current site-wide tracking state, activity timestamps and reported tracker source and version. No historical range. These are observations, not proof of script freshness or full coverage.", trackingStatus)
	ExcludedCrawlers = Define(ToolExcludedCrawlers, "Excluded crawler requests",
		"Read observed browser requests excluded before visitor counting by product and UTC date, up to 90 days. These are requests, not visits, verified identities or log fetches. Missing dates and periods before collection are unknown.", excludedCrawlers)
	VisibleTime = Define(ToolVisibleTime, "Visible time",
		"Read the site, effective period, median visible milliseconds across measured views and the ten busiest tracked paths with sample counts. Null means unmeasured. Check measured_views against tracked_views before comparing pages.", visibleTime)
	GA4Views = Define(ToolGA4Views, "Imported GA4 views",
		"Read retained daily views from completed GA4 imports with import management permission. Use property date labels and report time zones. Counts are exact decimal strings. Missing days are unknown. Keep imported views separate from native sessions and totals.", ga4Views)
)

// Keep authorization failures and store diagnostics out of both assistant transports.
func checkedReport[T any](ctx context.Context, call Call, result T, err error) (T, error) {
	var empty T
	if err != nil {
		return empty, InvalidInput("report unavailable")
	}
	if call.Recheck == nil || call.Recheck(ctx) != nil {
		return empty, InvalidInput("site access unavailable")
	}
	return result, nil
}

type dataForSEOInput struct {
	Target
	Platform     string `json:"platform,omitempty" jsonschema:"google or chat_gpt. Omit to read both."`
	LocationCode int    `json:"location_code,omitempty" jsonschema:"Optional positive DataForSEO market code."`
	LanguageCode string `json:"language_code,omitempty" jsonschema:"Optional language code, for example en or de."`
	Limit        int    `json:"limit,omitempty" jsonschema:"Most recent snapshots, 1 to 100. Defaults to 30."`
}

type dataForSEOReport struct {
	database.DataForSEOCitationReport
	Prompts        []database.DataForSEOCitedPromptRow   `json:"prompts,omitempty"`
	KeywordVolumes []database.DataForSEOKeywordVolumeRow `json:"keyword_volumes,omitempty"`
}

func dataForSEOCitations(ctx context.Context, call Call, in dataForSEOInput) (dataForSEOReport, error) {
	citations, err := call.Control.GetDataForSEOCitations(ctx, database.DataForSEOCitationQuery{
		SiteID: call.ID, From: call.From, To: call.To, Platform: in.Platform, LocationCode: in.LocationCode, LanguageCode: in.LanguageCode, Limit: in.Limit,
	})
	if errors.Is(err, database.ErrInvalidDataForSEOCitationQuery) {
		return dataForSEOReport{}, InvalidInput("check the market, platform, limit and 90-day range")
	}
	if err != nil {
		return checkedReport(ctx, call, dataForSEOReport{}, err)
	}
	const promptLimit, keywordLimit = 50, 100
	promptsReport, err := call.Control.GetDataForSEOCitedPrompts(ctx, database.DataForSEOPromptsQuery{
		SiteID: call.ID, From: call.From, To: call.To, Platform: in.Platform, LocationCode: in.LocationCode, LanguageCode: in.LanguageCode, Limit: promptLimit + 1,
	})
	if err != nil {
		return checkedReport(ctx, call, dataForSEOReport{}, err)
	}
	kwReport, err := call.Control.GetDataForSEOKeywordVolumes(ctx, database.DataForSEOKeywordVolumeQuery{
		SiteID: call.ID, From: call.From, To: call.To, LocationCode: in.LocationCode, LanguageCode: in.LanguageCode, Limit: keywordLimit + 1,
	})
	if err != nil {
		return checkedReport(ctx, call, dataForSEOReport{}, err)
	}
	if len(promptsReport.Prompts) > promptLimit {
		citations.Truncated = true
		promptsReport.Prompts = promptsReport.Prompts[:promptLimit]
	}
	if len(kwReport.Items) > keywordLimit {
		citations.Truncated = true
		kwReport.Items = kwReport.Items[:keywordLimit]
	}
	return checkedReport(ctx, call, dataForSEOReport{
		DataForSEOCitationReport: citations,
		Prompts:                  promptsReport.Prompts,
		KeywordVolumes:           kwReport.Items,
	}, nil)
}

type trackingSummary struct {
	Status               api.TrackingStatus `json:"status"`
	FirstHitAt           string             `json:"first_hit_at,omitempty"`
	LastHitAt            string             `json:"last_hit_at,omitempty"`
	LastEventAt          string             `json:"last_event_at,omitempty"`
	LastAutomaticEventAt string             `json:"last_automatic_event_at,omitempty"`
	TrackerSource        string             `json:"tracker_source,omitempty"`
	TrackerVersion       string             `json:"tracker_version,omitempty"`
}

func trackingStatus(ctx context.Context, call Call, _ SiteInput) (trackingSummary, error) {
	status, err := call.Analytics.GetSiteTrackingStatus(ctx, call.ID, time.Now().UTC())
	if err != nil || status == nil {
		return trackingSummary{}, InvalidInput("tracking status unavailable")
	}
	return checkedReport(ctx, call, trackingSummary{
		Status: status.Status, FirstHitAt: formatOptional(status.FirstHitAt, formatTime), LastHitAt: formatOptional(status.LastHitAt, formatTime),
		LastEventAt: formatOptional(status.LastEventAt, formatTime), LastAutomaticEventAt: formatOptional(status.LastAutomaticEventAt, formatTime),
		TrackerSource: status.TrackerSource, TrackerVersion: status.TrackerVersion,
	}, nil)
}

type reportDates struct {
	SiteID string `json:"site_id" jsonschema:"Site UUID."`
	From   string `json:"from" jsonschema:"First inclusive date YYYY-MM-DD."`
	To     string `json:"to" jsonschema:"Last inclusive date YYYY-MM-DD. Up to 90 dates."`
}

func (in reportDates) target() Target {
	return Target{SiteID: in.SiteID, From: in.From + "T00:00:00Z", To: in.To + "T23:59:59Z"}
}

func (in reportDates) dates(call Call) (time.Time, time.Time, error) {
	start, end := call.From.UTC().Truncate(24*time.Hour), call.To.UTC().Truncate(24*time.Hour)
	if call.RangeLocked || formatDate(start) != in.From || formatDate(end) != in.To || end.Before(start) ||
		!end.Before(start.AddDate(0, 0, 90)) {
		return time.Time{}, time.Time{}, InvalidInput("use 1 to 90 inclusive dates in YYYY-MM-DD format")
	}
	return start, end, nil
}

func excludedCrawlers(ctx context.Context, call Call, in reportDates) (database.ExcludedCrawlerReport, error) {
	from, to, err := in.dates(call)
	if err != nil {
		return database.ExcludedCrawlerReport{}, err
	}
	report, err := call.Control.GetExcludedCrawlers(ctx, call.ID, from, to)
	return checkedReport(ctx, call, report, err)
}

type nativeReportInput struct {
	Target
	FilterSet
	GoalID   string `json:"goal_id,omitempty" jsonschema:"Optional goal UUID selecting native sessions only."`
	FunnelID string `json:"funnel_id,omitempty" jsonschema:"Optional funnel UUID selecting native sessions only."`
}

func (in nativeReportInput) params(call Call) (api.AnalyticsParams, error) {
	params := api.AnalyticsParams{SiteID: call.ID, UserID: call.UserID, Start: call.From, End: call.To, Filters: call.Filters}
	if in.GoalID != "" {
		id, err := uuid.Parse(in.GoalID)
		if err != nil || id == uuid.Nil {
			return params, InvalidInput("invalid goal_id")
		}
		params.GoalIDs = []uuid.UUID{id}
	}
	if in.FunnelID != "" {
		id, err := uuid.Parse(in.FunnelID)
		if err != nil || id == uuid.Nil {
			return params, InvalidInput("invalid funnel_id")
		}
		params.FunnelIDs = []uuid.UUID{id}
	}
	return params, nil
}

type visibleTimeSummary struct {
	SiteID          string                `json:"site_id"`
	From            string                `json:"from"`
	To              string                `json:"to"`
	MedianVisibleMS *float64              `json:"median_visible_ms"`
	Pages           []api.VisibleTimePage `json:"pages"`
}

func visibleTime(ctx context.Context, call Call, in nativeReportInput) (visibleTimeSummary, error) {
	params, err := in.params(call)
	if err != nil {
		return visibleTimeSummary{}, err
	}
	pages, median, err := call.Analytics.VisibleTimeCoverage(ctx, params)
	return checkedReport(ctx, call, visibleTimeSummary{
		SiteID: call.ID.String(), From: formatTime(call.From), To: formatTime(call.To),
		MedianVisibleMS: median, Pages: pages,
	}, err)
}

type aiActivityInput struct {
	nativeReportInput
	CompareFrom string `json:"compare_from,omitempty" jsonschema:"RFC3339 comparison start."`
	CompareTo   string `json:"compare_to,omitempty" jsonschema:"RFC3339 comparison end."`
}

func aiActivity(ctx context.Context, call Call, in aiActivityInput) (api.AIActivityReport, error) {
	params, err := in.params(call)
	if err != nil {
		return api.AIActivityReport{}, err
	}
	if !call.RangeLocked && (in.CompareFrom != "" || in.CompareTo != "") {
		params.CompareStart, params.CompareEnd, err = parseExplicitRange(in.CompareFrom, in.CompareTo, call.MaxRangeDays)
		if err != nil {
			return api.AIActivityReport{}, err
		}
	}
	report, err := call.Analytics.GetAIActivity(ctx, params)
	if err != nil || report == nil {
		return api.AIActivityReport{}, InvalidInput("AI activity unavailable")
	}
	return checkedReport(ctx, call, *report, nil)
}

func ga4Views(ctx context.Context, call Call, in reportDates) (database.GA4History, error) {
	if call.CheckImports == nil || call.CheckImports(ctx) != nil {
		return database.GA4History{}, InvalidInput("import management permission required")
	}
	from, to, err := in.dates(call)
	if err != nil {
		return database.GA4History{}, err
	}
	history, err := call.Control.ReadGA4History(ctx, call.Analytics, call.ID, from, to)
	if call.CheckImports(ctx) != nil {
		return database.GA4History{}, InvalidInput("import management permission required")
	}
	return checkedReport(ctx, call, history, err)
}
