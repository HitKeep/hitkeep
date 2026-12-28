package opportunities

import (
	"strconv"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
)

func planOpportunityRefresh(input GenerateInput, catalog DetectorCatalog, signals opportunitySignals, candidates []database.OpportunityInput, existing []api.Opportunity) (alerts, refreshes []database.OpportunityInput) {
	remaining := make(map[uuid.UUID]api.Opportunity, len(existing))
	for _, item := range existing {
		if item.TeamID == input.TeamID && item.SiteID == input.Site.ID {
			remaining[item.ID] = item
		}
	}
	for _, candidate := range candidates {
		candidate.Observation = &api.OpportunityObservation{State: api.OpportunityObserved, From: input.From, To: input.To}
		prior, found := remaining[candidate.ID]
		if !found {
			alerts = append(alerts, candidate)
			continue
		}
		contract, known := catalog.ContractFor(candidate.TypeKey)
		// Built-in checkout and search findings cover the entire site. Their
		// measured rates can change without identifying a different subject.
		siteWide := known && catalog.builtIn && len(contract.IdentityEvidenceIDs) == 0
		same := prior.TypeKey == candidate.TypeKey && sameOpportunityRoute(prior.RouteParams, candidate.RouteParams) &&
			(siteWide || sameOpportunityEvidenceIdentity(prior.Evidence, candidate.Evidence, contract.IdentityEvidenceIDs))
		if !same && !opportunityStatusActionable(prior.Status) {
			// A different subject must not replace a completed or dismissed action.
			continue
		}
		delete(remaining, candidate.ID)
		if !same {
			alerts = append(alerts, candidate)
			continue
		}
		candidate.Observation.Previous = previousTrafficObservation(prior, candidate)
		if prior.AIRunID != nil {
			candidate.AIRunID = *prior.AIRunID
		}
		refreshes = append(refreshes, candidate)
	}
	for _, prior := range remaining {
		contract, active := catalog.ContractFor(prior.TypeKey)
		if !active {
			continue
		}
		check := &api.OpportunityObservation{State: api.OpportunityNoSignal, From: input.From, To: input.To}
		if signals.incomplete(contract) {
			check.State = api.OpportunityIncomplete
		}
		if last := prior.Observation; last != nil {
			check.LastObserved = last.LastObserved
			if last.State == api.OpportunityObserved {
				check.LastObserved = &api.OpportunityWindow{From: last.From, To: last.To}
			}
		}
		refreshes = append(refreshes, database.OpportunityInput{
			ID: prior.ID, TeamID: prior.TeamID, SiteID: prior.SiteID, TypeKey: prior.TypeKey, Observation: check, GeneratedAt: prior.GeneratedAt,
		})
	}
	return alerts, refreshes
}

func previousTrafficObservation(prior api.Opportunity, candidate database.OpportunityInput) *api.OpportunityComparison {
	last, current := prior.Observation, candidate.Observation
	if candidate.Kind != "traffic" || prior.Kind != candidate.Kind || prior.ImpactLabelKey != candidate.ImpactLabelKey ||
		prior.DetectorVersion != candidate.DetectorVersion || last == nil || last.State != api.OpportunityObserved ||
		last.To.After(prior.GeneratedAt) || current.To.After(candidate.GeneratedAt) {
		return nil
	}
	if current.From.Equal(last.From) && current.To.Equal(last.To) {
		return last.Previous
	}
	if !current.Follows(last.From, last.To) {
		return nil
	}
	count, err := strconv.ParseInt(prior.ImpactValue, 10, 64)
	if err != nil || count < 0 {
		return nil
	}
	return &api.OpportunityComparison{From: last.From, To: last.To, ImpactValue: count}
}
