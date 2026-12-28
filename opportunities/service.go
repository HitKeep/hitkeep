package opportunities

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	hitai "hitkeep/ai"
	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
)

const detectorVersion = "opportunities-detectors-v1"

type Service struct {
	Shared  *database.Store
	AI      hitai.Client
	Catalog DetectorCatalog
}

type GenerateInput struct {
	TeamID                uuid.UUID
	Site                  api.Site
	Store                 *database.Store
	Audit                 *database.AuditEntryParams
	From                  time.Time
	To                    time.Time
	ActorID               uuid.UUID
	ActorType             string
	APIClientAuth         *database.APIClientAuth
	EffectiveUserID       uuid.UUID
	EffectiveInstanceRole auth.InstanceRole
	EffectiveSiteRole     auth.SiteRole
	SchedulerScope        SchedulerScope
}

type SchedulerScope struct {
	TeamID uuid.UUID
	SiteID uuid.UUID
}

func (s Service) Generate(ctx context.Context, input GenerateInput) ([]api.Opportunity, *uuid.UUID, string, error) {
	if s.Shared == nil {
		return nil, nil, "unavailable", fmt.Errorf("shared store is required")
	}
	if input.Store == nil {
		return nil, nil, "unavailable", fmt.Errorf("analytics store is required")
	}
	if actorType(input.ActorType) == "ai_scheduler" {
		if err := input.SchedulerScope.authorize(input.TeamID, input.Site.ID); err != nil {
			return nil, nil, "access_denied", err
		}
	}
	input = normalizeGenerateWindow(input)
	catalog := s.detectorCatalog()

	signals, err := loadOpportunitySignals(ctx, s.Shared, input, catalog.DetectionSignals())
	if err != nil {
		return nil, nil, "detector_failed", err
	}
	candidates, ranDetector, err := detectOpportunityCandidates(catalog, input, signals)
	if err != nil {
		return nil, nil, "detector_failed", err
	}
	existing, err := s.Shared.ListOpportunities(ctx, input.Site.ID)
	if err != nil {
		return nil, nil, "unavailable", fmt.Errorf("load opportunities for refresh: %w", err)
	}
	alerts, refreshes := planOpportunityRefresh(input, catalog, signals, candidates, existing)
	alerts = rankOpportunityInputs(alerts)
	runID, aiStatus := s.decorateCandidatesWithAI(ctx, input, catalog, alerts)
	if len(signals.failed) > 0 && input.Audit != nil {
		input.Audit.Outcome = "degraded"
		input.Audit.Details = appendAuditDetail(input.Audit.Details, "signals=incomplete")
	}
	// Keep incomplete observations visible. Without one, a failed read must
	// be distinguishable from a detector that ran and found nothing.
	unavailable := !ranDetector && len(refreshes) == 0 && slices.ContainsFunc(catalog.RequiredSignals(), func(signal OpportunitySignal) bool {
		return signals.failed[signal]
	})
	if unavailable {
		aiStatus = "detector_failed"
	}
	stored, err := s.saveGeneratedOpportunities(ctx, append(alerts, refreshes...), input.Audit, aiStatus)
	if err != nil {
		return nil, runID, aiStatus, err
	}
	if unavailable {
		return nil, nil, aiStatus, fmt.Errorf("required opportunity signals unavailable")
	}
	stored = slices.DeleteFunc(stored, func(item api.Opportunity) bool {
		return slices.ContainsFunc(refreshes, func(refresh database.OpportunityInput) bool { return refresh.ID == item.ID })
	})
	return RankOpportunities(stored), runID, aiStatus, nil
}

type opportunitySignals struct {
	failed        map[OpportunitySignal]bool
	Stats         *api.SiteStats
	Ecommerce     *api.EcommerceSummary
	AIVisibility  *api.AIFetchOverview
	SearchConsole *api.SearchConsoleOverview
	EventNames    []string
	SetupEvidence *SetupEvidenceSnapshot
	WebVitals     *WebVitalsEvidenceSnapshot
}

func normalizeGenerateWindow(input GenerateInput) GenerateInput {
	if input.To.IsZero() {
		input.To = time.Now().UTC()
	}
	if input.From.IsZero() {
		input.From = input.To.AddDate(0, 0, -30)
	}
	return input
}

func loadOpportunitySignals(ctx context.Context, shared *database.Store, input GenerateInput, required []OpportunitySignal) (opportunitySignals, error) {
	signals := opportunitySignals{failed: make(map[OpportunitySignal]bool)}
	for _, signal := range required {
		var err error
		switch signal {
		case OpportunitySignalSiteStats:
			signals.Stats, err = input.Store.GetSiteStats(ctx, api.AnalyticsParams{SiteID: input.Site.ID, Start: input.From, End: input.To})
		case OpportunitySignalEcommerce:
			signals.Ecommerce, err = input.Store.GetEcommerceSummary(ctx, api.EcommerceParams{SiteID: input.Site.ID, Start: input.From, End: input.To})
		case OpportunitySignalAIVisibility:
			signals.AIVisibility, err = input.Store.GetAIFetchOverview(ctx, api.AIFetchQueryParams{SiteID: input.Site.ID, Start: input.From, End: input.To})
		case OpportunitySignalSearchConsole:
			signals.SearchConsole, err = loadSearchConsoleSignal(ctx, shared, input)
		case OpportunitySignalEvents:
			signals.EventNames, err = input.Store.GetEventNames(ctx, api.EventNamesParams{SiteID: input.Site.ID, Start: input.From, End: input.To})
		case OpportunitySignalSetupEvidence:
			signals.SetupEvidence, err = buildSetupEvidenceSnapshot(ctx, setupEvidenceSnapshotInput{
				SharedStore:    shared,
				AnalyticsStore: input.Store,
				SiteID:         input.Site.ID,
				From:           input.From,
				To:             input.To,
			})
		case OpportunitySignalWebVitals:
			signals.WebVitals, err = buildWebVitalsEvidenceSnapshot(ctx, input.Store, input.Site.ID, input.From, input.To)
		default:
			return opportunitySignals{}, fmt.Errorf("unknown opportunity signal %q", signal)
		}
		if err != nil {
			if ctx.Err() != nil {
				return opportunitySignals{}, ctx.Err()
			}
			signals.failed[signal] = true
		}
	}
	return signals, nil
}

func (s opportunitySignals) incomplete(contract DetectorContract) bool {
	for _, signal := range contract.RequiredSignals {
		if s.failed[signal] || (signal == OpportunitySignalSearchConsole && s.SearchConsole == nil) {
			return true
		}
	}
	return false
}

func loadSearchConsoleSignal(ctx context.Context, shared *database.Store, input GenerateInput) (*api.SearchConsoleOverview, error) {
	mapping, err := shared.GetGoogleSearchConsoleSiteMappingForTeam(ctx, input.Site.ID, input.TeamID)
	if err != nil {
		return nil, fmt.Errorf("load search console mapping: %w", err)
	}
	if mapping == nil || strings.TrimSpace(mapping.PropertyURI) == "" {
		return nil, nil
	}
	overview, err := input.Store.GetSearchConsoleOverview(ctx, api.SearchConsoleReportParams{
		SiteID:          input.Site.ID,
		PropertyURI:     mapping.PropertyURI,
		MappingRevision: mapping.Revision,
		Start:           input.From,
		End:             input.To,
	})
	if err != nil {
		return nil, fmt.Errorf("load search console overview: %w", err)
	}
	return &overview, nil
}

func detectOpportunityCandidates(catalog DetectorCatalog, input GenerateInput, signals opportunitySignals) ([]database.OpportunityInput, bool, error) {
	var ready DetectorCatalog
	for _, detector := range catalog.detectors {
		if !signals.incomplete(detector.Contract()) {
			ready.detectors = append(ready.detectors, detector)
		}
	}
	candidates, err := ready.Detect(DetectorInput{
		TeamID:        input.TeamID,
		SiteID:        input.Site.ID,
		Stats:         signals.Stats,
		Ecommerce:     signals.Ecommerce,
		AIVisibility:  signals.AIVisibility,
		SearchConsole: signals.SearchConsole,
		EventNames:    append([]string(nil), signals.EventNames...),
		SetupEvidence: signals.SetupEvidence,
		WebVitals:     signals.WebVitals,
		GeneratedAt:   time.Now().UTC(),
	})
	return candidates, len(ready.detectors) > 0, err
}

func (s Service) decorateCandidatesWithAI(ctx context.Context, input GenerateInput, catalog DetectorCatalog, candidates []database.OpportunityInput) (*uuid.UUID, string) {
	aiStatus := "disabled"
	if s.AI == nil || !s.AI.Enabled() {
		return nil, aiStatus
	}
	aiStatus = "not_configured"
	if !s.AI.Configured() {
		return nil, aiStatus
	}
	if len(candidates) == 0 {
		return nil, "no_opportunities"
	}

	aiStatus = "success"
	var runID *uuid.UUID
	bridge := NewToolBridge(newOpportunityToolBridgeConfig(s.Shared, input))
	for i, candidate := range candidates {
		// Built-in copy and actions are fixed. Only uncited facts can add information.
		if catalog.builtIn && input.ActorType != "ai_smoke_gate" && len(citedEvidence(candidate.Evidence, candidate.CitedEvidenceIDs)) == len(candidate.Evidence) {
			continue
		}
		result, err := s.generateCandidateProposal(ctx, input, catalog, bridge, candidate)
		if err != nil {
			aiStatus = hitai.ClassifyError(err)
			continue
		}
		if runID == nil {
			id := result.RunID
			runID = &id
		}
		applyProposal(&candidates[i], result.Proposal, result.RunID, catalog.builtIn)
	}
	if runID == nil && aiStatus == "success" {
		return nil, "deterministic"
	}
	return runID, aiStatus
}

func (s Service) generateCandidateProposal(ctx context.Context, input GenerateInput, catalog DetectorCatalog, bridge ToolBridge, candidate database.OpportunityInput) (hitai.OpportunityProposalResult, error) {
	copyContract, err := opportunityAICopyContract(input, candidate, catalog)
	if err != nil {
		return hitai.OpportunityProposalResult{}, err
	}
	result, err := s.AI.GenerateOpportunityProposal(ctx, hitai.OpportunityRequest{
		TeamID:           input.TeamID,
		SiteID:           input.Site.ID,
		ActorID:          input.ActorID,
		ActorType:        actorType(input.ActorType),
		DetectorInput:    copyContract,
		EvidenceSnapshot: opportunityEvidenceSnapshot(input, candidate),
		Tools:            bridge.Tools(),
	})
	if err != nil {
		return hitai.OpportunityProposalResult{}, err
	}
	if err := hitai.ValidateOpportunityCandidateProposal(result.Proposal, copyContract); err != nil {
		return hitai.OpportunityProposalResult{}, err
	}
	return result, nil
}

func newOpportunityToolBridgeConfig(shared *database.Store, input GenerateInput) ToolBridgeConfig {
	return ToolBridgeConfig{
		Shared:                shared,
		Analytics:             input.Store,
		TeamID:                input.TeamID,
		SiteID:                input.Site.ID,
		ActorID:               input.ActorID,
		ActorType:             actorType(input.ActorType),
		APIClientAuth:         input.APIClientAuth,
		EffectiveUserID:       input.EffectiveUserID,
		EffectiveInstanceRole: input.EffectiveInstanceRole,
		EffectiveSiteRole:     input.EffectiveSiteRole,
		SchedulerTeamID:       input.SchedulerScope.TeamID,
		SchedulerSiteID:       input.SchedulerScope.SiteID,
		From:                  input.From,
		To:                    input.To,
	}
}

func (s Service) saveGeneratedOpportunities(ctx context.Context, candidates []database.OpportunityInput, audit *database.AuditEntryParams, aiStatus string) ([]api.Opportunity, error) {
	upserts := append([]database.OpportunityInput(nil), candidates...)
	if audit == nil {
		return s.Shared.UpsertOpportunities(ctx, upserts)
	}
	annotateOpportunityAudit(audit, aiStatus)
	return s.Shared.UpsertOpportunitiesWithAudit(ctx, upserts, *audit)
}

func (s SchedulerScope) authorize(teamID, siteID uuid.UUID) error {
	if s.TeamID == uuid.Nil || s.SiteID == uuid.Nil {
		return fmt.Errorf("access denied")
	}
	if s.TeamID != teamID || s.SiteID != siteID {
		return fmt.Errorf("access denied")
	}
	return nil
}

func annotateOpportunityAudit(audit *database.AuditEntryParams, aiStatus string) {
	if audit == nil {
		return
	}
	aiStatus = strings.TrimSpace(aiStatus)
	if aiStatus == "" {
		aiStatus = "unknown"
	}
	audit.Details = appendAuditDetail(audit.Details, "ai_status="+aiStatus)
	if aiStatus != "success" && aiStatus != "deterministic" && aiStatus != "disabled" && aiStatus != "not_configured" && aiStatus != "no_opportunities" {
		audit.Outcome = "degraded"
	}
}

func appendAuditDetail(details, addition string) string {
	details = strings.TrimSpace(details)
	addition = strings.TrimSpace(addition)
	if details == "" {
		return addition
	}
	if addition == "" || strings.Contains(details, addition) {
		return details
	}
	return details + "; " + addition
}

func (s Service) detectorCatalog() DetectorCatalog {
	if len(s.Catalog.detectors) > 0 {
		return s.Catalog
	}
	return NewDefaultDetectorCatalog()
}

func opportunityAICopyContract(input GenerateInput, opportunity database.OpportunityInput, catalog DetectorCatalog) (hitai.OpportunityDetectorInput, error) {
	definition, ok := opportunityDefinitionFor(catalog, opportunity)
	if !ok {
		return hitai.OpportunityDetectorInput{}, fmt.Errorf("%w: unsupported opportunity type", hitai.ErrInvalidOutput)
	}
	return definition.AICopyContract(OpportunityCopyContext{
		SiteDomain: input.Site.Domain,
		From:       input.From,
		To:         input.To,
	}, opportunity), nil
}

func opportunityDefinitionFor(catalog DetectorCatalog, opportunity database.OpportunityInput) (OpportunityDefinition, bool) {
	if definition, ok := catalog.DefinitionFor(opportunity.TypeKey); ok {
		if definition.Kind == "" {
			definition.Kind = opportunity.Kind
		}
		if definition.RouteIcon == "" {
			definition.RouteIcon = opportunity.RouteIcon
		}
		return definition, true
	}
	return OpportunityDefinition{}, false
}

func opportunityEvidenceSnapshot(input GenerateInput, opportunity database.OpportunityInput) hitai.OpportunityEvidenceSnapshot {
	return hitai.OpportunityEvidenceSnapshot{
		SiteDomain: input.Site.Domain,
		From:       input.From,
		To:         input.To,
		Evidence:   aiEvidenceFromOpportunity(opportunity),
	}
}

func aiEvidenceFromOpportunity(opportunity database.OpportunityInput) []hitai.Evidence {
	evidence := make([]hitai.Evidence, 0, len(opportunity.Evidence))
	for _, item := range opportunity.Evidence {
		evidence = append(evidence, hitai.Evidence{
			ID:     item.ID,
			Label:  item.LabelKey,
			Value:  item.Value,
			Detail: item.DetailKey,
		})
	}
	return evidence
}

func sameOpportunityRoute(existing, candidate map[string]any) bool {
	existingJSON, existingErr := safeJSON(normalizeOpportunityRouteParams(existing))
	candidateJSON, candidateErr := safeJSON(normalizeOpportunityRouteParams(candidate))
	return existingErr == nil && candidateErr == nil && existingJSON == candidateJSON
}

func normalizeOpportunityRouteParams(params map[string]any) map[string]any {
	if len(params) == 0 {
		return map[string]any{}
	}
	return params
}

func sameOpportunityEvidenceIdentity(existing, candidate []api.OpportunityEvidence, identityIDs []string) bool {
	existingValues := opportunityEvidenceValues(existing)
	candidateValues := opportunityEvidenceValues(candidate)
	compared := false
	for _, id := range identityIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		compared = true
		existingValue, existingOK := existingValues[id]
		candidateValue, candidateOK := candidateValues[id]
		if !existingOK || !candidateOK || existingValue != candidateValue {
			return false
		}
	}
	return compared
}

func opportunityEvidenceValues(evidence []api.OpportunityEvidence) map[string]string {
	values := make(map[string]string, len(evidence))
	for _, item := range evidence {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		values[id] = strings.TrimSpace(item.Value)
	}
	return values
}

func applyProposal(opportunity *database.OpportunityInput, proposal hitai.OpportunityCandidateProposal, runID uuid.UUID, retainCitations bool) {
	opportunity.TitleKey = proposal.TitleKey
	opportunity.SummaryKey = proposal.SummaryKey
	opportunity.ActionKey = proposal.ActionKey
	opportunity.DigestKey = proposal.DigestKey
	cited := slices.Clone(proposal.CitedEvidenceIDs)
	for _, id := range opportunity.CitedEvidenceIDs {
		if (retainCitations || id == "search_scenario_ctr") && !slices.Contains(cited, id) {
			cited = append(cited, id)
		}
	}
	opportunity.CitedEvidenceIDs = cited
	opportunity.AIRunID = runID
}

func actorType(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "user"
	}
	return value
}
