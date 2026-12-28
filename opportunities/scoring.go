package opportunities

import (
	"math"

	"hitkeep/api"
)

const minCheckoutScoringSample = 30
const minSearchVisibilityImpressions = 1000
const searchScenarioCTR = 0.05
const minTrafficSourceHits = 50
const minTrafficSourceShare = 0.10
const minWebVitalsSamples = 30
const minSetupGoalEventCount = 3
const minSetupFunnelStartPageviews = 30

type opportunityScoreBreakdown struct {
	Sample        int
	Impact        int
	Confidence    string
	Urgency       int
	Effort        int
	Actionability int
	EvidenceFit   int
	Freshness     int
	Total         int
}

type searchVisibilityScoringInput struct {
	Impressions     int
	Clicks          int
	CTR             float64
	AveragePosition float64
}

type aiVisibilityScoringInput struct {
	Requests         int64
	UniquePaths      int64
	AIReferrals      int
	TopPathPageviews int
}

type webVitalsScoringInput struct {
	Samples                 int64
	PoorSamples             int64
	NeedsImprovementSamples int64
	Rating                  api.WebVitalRating
	HasPageEvidence         bool
}

func scoreWebVitalsOpportunity(input webVitalsScoringInput) (opportunityScoreBreakdown, bool) {
	if !webVitalsScoringEligible(input) {
		return opportunityScoreBreakdown{}, false
	}

	sample := clampScore(int(minInt64(input.Samples, 100)))
	poorShare := webVitalSampleShare(input.PoorSamples, input.Samples)
	needsShare := webVitalSampleShare(input.NeedsImprovementSamples, input.Samples)
	urgency := webVitalsUrgency(input.Rating, poorShare, needsShare)
	actionability, evidenceFit := webVitalsActionabilityEvidenceFit(input.HasPageEvidence)
	total := clampScore((sample * 25 / 100) + (urgency * 30 / 100) + (actionability * 25 / 100) + (evidenceFit * 20 / 100))
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        clampScore(poorShare + needsShare/2 + 35),
		Confidence:    confidence(input.Samples >= 75 && input.HasPageEvidence),
		Urgency:       urgency,
		Effort:        62,
		Actionability: actionability,
		EvidenceFit:   evidenceFit,
		Freshness:     72,
		Total:         total,
	}, true
}

func webVitalsScoringEligible(input webVitalsScoringInput) bool {
	return input.Samples >= minWebVitalsSamples && input.Rating != "" && input.Rating != api.WebVitalRatingGood
}

func webVitalSampleShare(part, total int64) int {
	if total <= 0 {
		return 0
	}
	return int((part * 100) / total)
}

func webVitalsUrgency(rating api.WebVitalRating, poorShare, needsShare int) int {
	bonus := 0
	if rating == api.WebVitalRatingPoor {
		bonus = 20
	}
	return clampScore(55 + poorShare + needsShare/2 + bonus)
}

func webVitalsActionabilityEvidenceFit(hasPageEvidence bool) (int, int) {
	if hasPageEvidence {
		return 86, 97
	}
	return 78, 92
}

func scoreAIVisibilityOpportunity(input aiVisibilityScoringInput) opportunityScoreBreakdown {
	sample := clampScore(int(minInt64(input.Requests, 100)))
	impact := clampScore(int(input.UniquePaths*8) + input.TopPathPageviews/20 + input.AIReferrals)
	evidenceFit := 92
	actionability := 78
	if input.TopPathPageviews > 0 {
		evidenceFit += 4
		actionability += 4
	}
	if input.AIReferrals > 0 {
		evidenceFit += 3
		actionability += 3
	}
	evidenceFit = clampScore(evidenceFit)
	actionability = clampScore(actionability)
	supportBonus := 0
	if input.TopPathPageviews > 0 {
		supportBonus += 4
	}
	if input.AIReferrals > 0 {
		supportBonus += 3
	}
	total := clampScore((sample * 30 / 100) + (impact * 25 / 100) + (actionability * 25 / 100) + (evidenceFit * 20 / 100) + supportBonus)
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        impact,
		Confidence:    confidence(input.Requests >= 20 && (input.TopPathPageviews > 0 || input.AIReferrals > 0)),
		Urgency:       68,
		Effort:        70,
		Actionability: actionability,
		EvidenceFit:   evidenceFit,
		Freshness:     70,
		Total:         total,
	}
}

func scoreCheckoutOpportunity(input *api.EcommerceSummary) (opportunityScoreBreakdown, bool) {
	// The event ratio can compare entirely unrelated sessions. Require
	// observed orders and complete order linkage before suggesting a review.
	if input == nil || input.CheckoutSessions < minCheckoutScoringSample || input.CheckoutCompletionRate == nil || *input.CheckoutCompletionRate >= 55 ||
		input.Orders <= 0 || input.LinkedOrders != input.Orders || input.OrderLinkageRate == nil || *input.OrderLinkageRate != 100 {
		return opportunityScoreBreakdown{}, false
	}
	sample := clampScore((input.CheckoutSessions * 100) / 120)
	// Rank by observed sessions without a later order in this window.
	// We cannot infer lost revenue or why a purchase was not observed.
	impact := clampScore(input.CheckoutSessions - input.CompletedCheckoutSessions)
	urgency := clampScore(int((55 - *input.CheckoutCompletionRate) * 2))
	total := clampScore((sample * 25 / 100) + (impact * 35 / 100) + (urgency * 40 / 100))
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        impact,
		Confidence:    confidence(sample >= 80),
		Urgency:       urgency,
		Effort:        70,
		Actionability: 85,
		EvidenceFit:   99,
		Freshness:     50,
		Total:         total,
	}, true
}

func scoreSearchVisibilityOpportunity(input searchVisibilityScoringInput) (opportunityScoreBreakdown, int, bool) {
	if input.Impressions < minSearchVisibilityImpressions || input.CTR < 0 || input.CTR >= searchScenarioCTR {
		return opportunityScoreBreakdown{}, 0, false
	}
	estimatedClicks := int(math.Round((searchScenarioCTR - input.CTR) * float64(input.Impressions)))
	if estimatedClicks < 10 {
		return opportunityScoreBreakdown{}, 0, false
	}
	sample := clampScore(input.Impressions / 50)
	// Halve the weight of hypothetical signals. Volume cannot establish query intent or achievable CTR.
	const evidenceFit = 50
	impact := clampScore(estimatedClicks/2) * evidenceFit / 100
	urgency := clampScore(int(math.Round((searchScenarioCTR-input.CTR)*2000))) * evidenceFit / 100
	total := clampScore((sample * 25 / 100) + (impact * 35 / 100) + (urgency * 30 / 100))
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        impact,
		Confidence:    "medium",
		Urgency:       urgency,
		Effort:        62,
		Actionability: 82,
		EvidenceFit:   evidenceFit,
		Freshness:     70,
		Total:         total,
	}, estimatedClicks, true
}

func scoreSetupGoalSuggestion(eventCount int) opportunityScoreBreakdown {
	sample := clampScore(eventCount * 10)
	impact := clampScore(55 + eventCount*2)
	total := clampScore((sample * 25 / 100) + (impact * 25 / 100) + 42)
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        impact,
		Confidence:    confidence(eventCount >= 10),
		Urgency:       72,
		Effort:        88,
		Actionability: 92,
		EvidenceFit:   98,
		Freshness:     70,
		Total:         total,
	}
}

func scoreSetupFunnelSuggestion(pageviews, eventCount int) opportunityScoreBreakdown {
	sample := clampScore((pageviews / 4) + eventCount*5)
	impact := clampScore(55 + pageviews/20 + eventCount)
	total := clampScore((sample * 25 / 100) + (impact * 25 / 100) + 43)
	return opportunityScoreBreakdown{
		Sample:        sample,
		Impact:        impact,
		Confidence:    confidence(pageviews >= 100 && eventCount >= 10),
		Urgency:       76,
		Effort:        82,
		Actionability: 90,
		EvidenceFit:   97,
		Freshness:     70,
		Total:         total,
	}
}
