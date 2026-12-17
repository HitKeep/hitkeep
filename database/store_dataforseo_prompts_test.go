package database

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"hitkeep/dataforseo"
)

func TestDataForSEOCitedPromptsAndKeywordVolumesLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, scope := dataForSEOCitationFixture(t)

	promptReqID := uuid.New()
	promptRes, err := s.ReserveDataForSEOPrompts(ctx, scope, promptReqID)
	if err != nil {
		t.Fatalf("ReserveDataForSEOPrompts: %v", err)
	}
	if _, err := s.ReserveDataForSEOPrompts(ctx, scope, promptReqID); !errors.Is(err, ErrDataForSEODuplicate) {
		t.Fatalf("expected ErrDataForSEODuplicate, got %v", err)
	}
	if err := s.SaveDataForSEOCitedPrompts(ctx, promptRes, []dataforseo.CitedPrompt{
		{Question: "Best cookieless analytics?", AISearchVolume: 2400, CitedURL: "https://example.com/docs", SourceTitle: "Docs"},
		{Question: "Self-hosted GA4 alternative", AISearchVolume: 1800, CitedURL: "https://example.com/", SourceTitle: "Home"},
	}); err != nil {
		t.Fatalf("SaveDataForSEOCitedPrompts: %v", err)
	}
	promptsReport, err := s.GetDataForSEOCitedPrompts(ctx, DataForSEOPromptsQuery{SiteID: scope.SiteID, Platform: "google", LocationCode: scope.LocationCode, LanguageCode: scope.LanguageCode, Limit: 10})
	if err != nil {
		t.Fatalf("GetDataForSEOCitedPrompts: %v", err)
	}
	if len(promptsReport.Prompts) != 2 || promptsReport.Prompts[0].Question != "Best cookieless analytics?" {
		t.Fatalf("unexpected prompts report: %+v", promptsReport)
	}

	kwRes, err := s.ReserveDataForSEOKeywordVolume(ctx, scope, uuid.New())
	if err != nil {
		t.Fatalf("ReserveDataForSEOKeywordVolume: %v", err)
	}
	if err := s.SaveDataForSEOKeywordVolumes(ctx, kwRes, 2276, "de", []dataforseo.KeywordVolumeItem{
		{
			Keyword:        "webanalyse ohne cookies",
			AISearchVolume: 820,
			Monthly: []dataforseo.MonthlyAISearchVolume{
				{Year: 2026, Month: 11, AISearchVolume: 820},
				{Year: 2026, Month: 10, AISearchVolume: 700},
			},
		},
	}); err != nil {
		t.Fatalf("SaveDataForSEOKeywordVolumes: %v", err)
	}
	kwReport, err := s.GetDataForSEOKeywordVolumes(ctx, DataForSEOKeywordVolumeQuery{SiteID: scope.SiteID, LocationCode: 2276, LanguageCode: "de", Limit: 50})
	if err != nil {
		t.Fatalf("GetDataForSEOKeywordVolumes: %v", err)
	}
	if len(kwReport.Items) != 1 || kwReport.Items[0].AISearchVolume != 820 || len(kwReport.Items[0].Monthly) != 2 {
		t.Fatalf("unexpected keyword volume report: %+v", kwReport)
	}

	// Disconnecting the team credentials clears both tables.
	if err := s.UpdateDataForSEOConnection(ctx, scope.TeamID, scope.ActorID, scope.Connection, DataForSEOConnection{Revision: uuid.New()}); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}
	assertTableCount(t, ctx, s, "dataforseo_cited_prompts", "site_id", scope.SiteID, 0)
	assertTableCount(t, ctx, s, "dataforseo_keyword_volumes", "site_id", scope.SiteID, 0)
}
