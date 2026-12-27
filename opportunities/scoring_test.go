package opportunities

import (
	"testing"

	"hitkeep/api"
)

func TestScoreCheckoutOpportunitySuppressesTinySamples(t *testing.T) {
	score, ok := scoreCheckoutOpportunity(&api.EcommerceSummary{
		CheckoutStarts:            120,
		CheckoutSessions:          12,
		CompletedCheckoutSessions: 2,
		CheckoutCompletionRate:    new(16.7),
		LinkedOrders:              2,
		OrderLinkageRate:          new(100.0),
		Orders:                    2,
		CheckoutConversionRate:    16.7,
		AverageOrderValue:         95,
	})

	if ok {
		t.Fatalf("expected tiny checkout sample to be suppressed, got %+v", score)
	}
}

func TestScoreCheckoutOpportunityRejectsUnknownLinkageAndDuplicateStartInflation(t *testing.T) {
	in := &api.EcommerceSummary{CheckoutStarts: 120, CheckoutSessions: 40, Orders: 30, CheckoutConversionRate: 25}
	if _, ok := scoreCheckoutOpportunity(in); ok {
		t.Fatal("legacy totals alone cannot establish completion")
	}
	in.CompletedCheckoutSessions, in.LinkedOrders = 12, 12
	in.CheckoutCompletionRate, in.OrderLinkageRate = new(30.0), new(40.0)
	if _, ok := scoreCheckoutOpportunity(in); ok {
		t.Fatal("unlinked orders must suppress checkout recommendations")
	}
	in.CompletedCheckoutSessions, in.LinkedOrders = 30, 30
	in.CheckoutCompletionRate, in.OrderLinkageRate = new(75.0), new(100.0)
	if _, ok := scoreCheckoutOpportunity(in); ok {
		t.Fatal("duplicate checkout starts cannot lower session completion")
	}
}

func TestScoreCheckoutOpportunityProducesDeterministicBreakdown(t *testing.T) {
	score, ok := scoreCheckoutOpportunity(&api.EcommerceSummary{
		CheckoutStarts:            120,
		CheckoutSessions:          120,
		CompletedCheckoutSessions: 28,
		CheckoutCompletionRate:    new(23.3),
		LinkedOrders:              28,
		OrderLinkageRate:          new(100.0),
		Orders:                    28,
		CheckoutConversionRate:    23.3,
		AverageOrderValue:         95,
	})
	if !ok {
		t.Fatal("expected checkout opportunity to be scored")
	}

	if score.Sample != 99 || score.Impact != 92 || score.Urgency != 63 || score.Confidence != "high" || score.EvidenceFit != 99 || score.Total != 81 {
		t.Fatalf("unexpected score breakdown: %+v", score)
	}
}

func TestScoreSearchVisibilityOpportunitySuppressesTinySamples(t *testing.T) {
	score, estimatedClicks, ok := scoreSearchVisibilityOpportunity(searchVisibilityScoringInput{
		Impressions:     420,
		Clicks:          6,
		CTR:             0.014,
		AveragePosition: 9.4,
	})

	if ok {
		t.Fatalf("expected tiny search sample to be suppressed, got score=%+v estimatedClicks=%d", score, estimatedClicks)
	}
}

func TestScoreSearchVisibilityOpportunityAllowsZeroCTRWithStrongImpressions(t *testing.T) {
	score, estimatedClicks, ok := scoreSearchVisibilityOpportunity(searchVisibilityScoringInput{
		Impressions:     4200,
		Clicks:          0,
		CTR:             0,
		AveragePosition: 8.4,
	})
	if !ok {
		t.Fatal("expected zero-CTR search opportunity to be scored when impressions are strong")
	}
	if estimatedClicks != 210 {
		t.Fatalf("expected 210 estimated clicks, got %d", estimatedClicks)
	}
	if score.Total < 85 || score.Confidence != "high" {
		t.Fatalf("expected strong zero-CTR opportunity, got %+v", score)
	}
}

func TestScoreSearchVisibilityOpportunityProducesDeterministicBreakdown(t *testing.T) {
	score, estimatedClicks, ok := scoreSearchVisibilityOpportunity(searchVisibilityScoringInput{
		Impressions:     4200,
		Clicks:          54,
		CTR:             0.0129,
		AveragePosition: 8.4,
	})
	if !ok {
		t.Fatal("expected low-CTR search opportunity to be scored")
	}

	if estimatedClicks != 156 {
		t.Fatalf("expected 156 estimated clicks, got %d", estimatedClicks)
	}
	if score.Sample != 84 || score.Impact != 78 || score.Urgency != 74 || score.Confidence != "high" || score.EvidenceFit != 96 || score.Total != 78 {
		t.Fatalf("unexpected score breakdown: %+v", score)
	}
}

func TestScoreWebVitalsOpportunitySuppressesHealthyAndTinySamples(t *testing.T) {
	score, ok := scoreWebVitalsOpportunity(webVitalsScoringInput{
		Samples: 12,
		Rating:  api.WebVitalRatingPoor,
	})
	if ok {
		t.Fatalf("expected tiny web vitals sample to be suppressed, got %+v", score)
	}

	score, ok = scoreWebVitalsOpportunity(webVitalsScoringInput{
		Samples: 100,
		Rating:  api.WebVitalRatingGood,
	})
	if ok {
		t.Fatalf("expected healthy web vitals to be suppressed, got %+v", score)
	}
}

func TestScoreWebVitalsOpportunityProducesEvidenceBackedBreakdown(t *testing.T) {
	score, ok := scoreWebVitalsOpportunity(webVitalsScoringInput{
		Samples:                 92,
		PoorSamples:             37,
		NeedsImprovementSamples: 35,
		Rating:                  api.WebVitalRatingPoor,
		HasPageEvidence:         true,
	})
	if !ok {
		t.Fatal("expected poor web vitals opportunity to be scored")
	}
	if score.Sample != 92 || score.Urgency != 99 || score.Actionability != 86 || score.EvidenceFit != 97 || score.Total != 92 || score.Confidence != "high" {
		t.Fatalf("unexpected score breakdown: %+v", score)
	}
}
