package webhooks

import (
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

// Snapshots are allowlists. Changes to the account or analytics API must not
// silently expose more fields to external receivers.
type Reference struct {
	ID uuid.UUID `json:"id"`
}

func Actor(id uuid.UUID) *Reference {
	if id == uuid.Nil {
		return nil
	}
	return &Reference{ID: id}
}

type Change[T comparable] struct {
	From T `json:"from"`
	To   T `json:"to"`
}

func Changed[T comparable](from, to T) *Change[T] {
	if from == to {
		return nil
	}
	return &Change[T]{From: from, To: to}
}

type Site struct {
	ID                uuid.UUID `json:"id"`
	TeamID            uuid.UUID `json:"team_id"`
	Domain            string    `json:"domain"`
	DataRetentionDays int       `json:"data_retention_days"`
	CreatedAt         time.Time `json:"created_at"`
}

func SiteSnapshot(site api.Site, teamID uuid.UUID) Site {
	return Site{site.ID, teamID, site.Domain, site.DataRetentionDays, site.CreatedAt}
}

type SiteChanges struct {
	Domain            *Change[string] `json:"domain,omitempty"`
	DataRetentionDays *Change[int]    `json:"data_retention_days,omitempty"`
}

type SiteData struct {
	Site    Site         `json:"site"`
	Changes *SiteChanges `json:"changes,omitempty"`
	Actor   *Reference   `json:"actor"`
}

type Goal struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Value     string    `json:"value"`
	CreatedAt time.Time `json:"created_at"`
}

func GoalSnapshot(goal api.Goal) Goal {
	return Goal{goal.ID, goal.Name, goal.Type, goal.Value, goal.CreatedAt}
}

type GoalChanges struct {
	Name  *Change[string] `json:"name,omitempty"`
	Type  *Change[string] `json:"type,omitempty"`
	Value *Change[string] `json:"value,omitempty"`
}

type GoalData struct {
	Site    Reference    `json:"site"`
	Goal    Goal         `json:"goal"`
	Changes *GoalChanges `json:"changes,omitempty"`
	Actor   *Reference   `json:"actor"`
}

type EventSource struct {
	Type       string         `json:"type"`
	ID         uuid.UUID      `json:"id"`
	SessionID  uuid.UUID      `json:"session_id"`
	OccurredAt time.Time      `json:"occurred_at"`
	Name       string         `json:"name"`
	Properties map[string]any `json:"properties"`
}

type PageviewSource struct {
	Type        string    `json:"type"`
	ID          uuid.UUID `json:"id"`
	SessionID   uuid.UUID `json:"session_id"`
	OccurredAt  time.Time `json:"occurred_at"`
	Path        string    `json:"path"`
	Hostname    *string   `json:"hostname,omitempty"`
	Referrer    *string   `json:"referrer,omitempty"`
	UTMSource   *string   `json:"utm_source,omitempty"`
	UTMMedium   *string   `json:"utm_medium,omitempty"`
	UTMCampaign *string   `json:"utm_campaign,omitempty"`
	UTMTerm     *string   `json:"utm_term,omitempty"`
	UTMContent  *string   `json:"utm_content,omitempty"`
}

type ConversionData struct {
	Site   Reference  `json:"site"`
	Goal   Goal       `json:"goal"`
	Source any        `json:"source"`
	Actor  *Reference `json:"actor"`
}

type Import struct {
	ID           uuid.UUID  `json:"id"`
	Provider     string     `json:"provider"`
	Status       string     `json:"status"`
	RowsImported int64      `json:"rows_imported"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	Error        string     `json:"error,omitempty"`
}

type ImportData struct {
	Site   Reference  `json:"site"`
	Import Import     `json:"import"`
	Actor  *Reference `json:"actor"`
}

type Webhook struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Scope string    `json:"scope"`
}

type TestData struct {
	Webhook Webhook    `json:"webhook"`
	Site    *Reference `json:"site"`
	Actor   *Reference `json:"actor"`
}

type UserChanges struct {
	InstanceRole Change[string] `json:"instance_role"`
}

type UserData struct {
	User    Reference    `json:"user"`
	Changes *UserChanges `json:"changes,omitempty"`
	Actor   *Reference   `json:"actor"`
}

type Team struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	LogoURL   string    `json:"logo_url"`
	CreatedAt time.Time `json:"created_at"`
}

func TeamSnapshot(team api.Team) Team {
	return Team{team.ID, team.Name, team.LogoURL, team.CreatedAt}
}

type TeamChanges struct {
	Name    *Change[string] `json:"name,omitempty"`
	LogoURL *Change[string] `json:"logo_url,omitempty"`
}

type TeamData struct {
	Team    Team         `json:"team"`
	Changes *TeamChanges `json:"changes,omitempty"`
	Actor   *Reference   `json:"actor"`
}

type MembershipData struct {
	Team   Reference  `json:"team"`
	Member Reference  `json:"member"`
	Cause  string     `json:"cause"`
	Actor  *Reference `json:"actor"`
}

type TrafficData struct {
	Site        Reference  `json:"site"`
	Observed    int64      `json:"observed"`
	Expected    float64    `json:"expected"`
	WindowStart time.Time  `json:"window_start"`
	WindowEnd   time.Time  `json:"window_end"`
	Actor       *Reference `json:"actor"`
}

// ValidData is checked only for new events. Retries always use the stored bytes.
func ValidData(event string, data any, siteID *uuid.UUID) bool {
	matches := func(id uuid.UUID) bool { return siteID != nil && *siteID == id && id != uuid.Nil }
	switch d := data.(type) {
	case SiteData:
		return matches(d.Site.ID) && d.Site.TeamID != uuid.Nil && ((event == EventSiteCreated || event == EventSiteDeleted) && d.Changes == nil || event == EventSiteUpdated && d.Changes != nil)
	case GoalData:
		return matches(d.Site.ID) && d.Goal.ID != uuid.Nil && ((event == EventGoalCreated || event == EventGoalDeleted) && d.Changes == nil || event == EventGoalUpdated && d.Changes != nil)
	case ConversionData:
		if !matches(d.Site.ID) || event != EventGoalConverted || d.Actor != nil || d.Goal.ID == uuid.Nil {
			return false
		}
		switch source := d.Source.(type) {
		case EventSource:
			return source.Type == "event" && source.Properties != nil && !source.OccurredAt.IsZero()
		case PageviewSource:
			return source.Type == "pageview" && !source.OccurredAt.IsZero()
		}
	case ImportData:
		return matches(d.Site.ID) && d.Actor == nil && d.Import.ID != uuid.Nil && (event == EventImportCompleted && d.Import.Status == "completed" && d.Import.Error == "" || event == EventImportFailed && d.Import.Status == "failed" && d.Import.Error != "")
	case TestData:
		return event == EventWebhookTest && d.Webhook.ID != uuid.Nil && (d.Webhook.Scope == string(ScopeInstance) && d.Site == nil && siteID == nil || d.Webhook.Scope == string(ScopeSite) && d.Site != nil && matches(d.Site.ID))
	case UserData:
		return d.User.ID != uuid.Nil && (event == EventSystemUserUpdated && d.Changes != nil || event == EventSystemUserDeleted && d.Changes == nil)
	case TeamData:
		return d.Team.ID != uuid.Nil && ((event == EventTeamCreated || event == EventTeamArchived) && d.Changes == nil || event == EventTeamUpdated && d.Changes != nil)
	case MembershipData:
		return d.Team.ID != uuid.Nil && d.Member.ID != uuid.Nil && (event == EventTeamMemberAdded && (d.Cause == "invite_accepted" || d.Cause == "sso_provisioned") || event == EventTeamMemberRemoved && (d.Cause == "removed" || d.Cause == "left"))
	case TrafficData:
		return matches(d.Site.ID) && d.Actor == nil && (event == EventTrafficSpike || event == EventTrafficDrop || event == EventTrackingOutage)
	}
	return false
}
