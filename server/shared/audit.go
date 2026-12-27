package shared

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

type AuditEvent struct {
	ActorID       uuid.UUID
	ActorEmail    string
	ActorRole     string
	TeamID        uuid.UUID
	TargetUserID  uuid.UUID
	Action        string
	TargetType    string
	TargetID      string
	TargetLabel   string
	Outcome       string
	IPAddress     string
	IPCountryCode string
	UserAgent     string
	RequestID     string
	Details       string
	MetadataJSON  string
}

// A disconnect must not erase an already determined outcome. Retain request
// values and any earlier deadline. Background jobs keep their own cancellation.
func bestEffortAuditContext(ctx context.Context, r *http.Request) (context.Context, context.CancelFunc) {
	if r == nil {
		return ctx, func() {}
	}
	if ctx == nil {
		ctx = r.Context()
	}
	deadline := time.Now().Add(5 * time.Second)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		deadline = earlier
	}
	return context.WithDeadline(context.WithoutCancel(ctx), deadline)
}

func (c *Context) AppendAuditEvent(ctx context.Context, r *http.Request, event AuditEvent) {
	ctx, cancel := bestEffortAuditContext(ctx, r)
	defer cancel()
	c.appendAuditEvent(ctx, r, event)
}

func (c *Context) appendAuditEvent(ctx context.Context, r *http.Request, event AuditEvent) {
	if err := c.AppendAuditEventChecked(ctx, r, event); err != nil {
		LoggerFromContext(ctx).Error("Failed to append audit entry", "error", err, "action", event.Action)
	}
}

func (c *Context) AppendAuditEventChecked(ctx context.Context, r *http.Request, event AuditEvent) error {
	params, err := c.BuildAuditEntryParams(ctx, r, event)
	if err != nil {
		return err
	}
	return c.Store.AppendAuditEntry(ctx, params)
}

func (c *Context) AppendAuditEventForUserTeams(ctx context.Context, r *http.Request, userID uuid.UUID, event AuditEvent) {
	if c == nil || c.Store == nil {
		return
	}
	// One budget covers team discovery, actor snapshots and every insert.
	ctx, cancel := bestEffortAuditContext(ctx, r)
	defer cancel()
	if userID == uuid.Nil {
		c.appendAuditEvent(ctx, r, event)
		return
	}

	teams, _, err := c.Store.ListUserTeams(ctx, userID)
	if err != nil {
		LoggerFromContext(ctx).Error("Failed to list user teams for audit", "error", err, "user_id", userID, "action", event.Action)
		c.appendAuditEvent(ctx, r, event)
		return
	}
	if len(teams) == 0 {
		c.appendAuditEvent(ctx, r, event)
		return
	}

	for _, team := range teams {
		if err := ctx.Err(); err != nil {
			LoggerFromContext(ctx).Error("Failed to finish team audit", "error", err, "action", event.Action)
			return
		}
		teamEvent := event
		if teamEvent.TargetUserID == uuid.Nil {
			teamEvent.TargetUserID = userID
		}
		teamEvent.TeamID = team.ID
		if strings.TrimSpace(teamEvent.ActorRole) == "" {
			teamEvent.ActorRole = team.Role
		}
		c.appendAuditEvent(ctx, r, teamEvent)
	}
}

func (c *Context) BuildAuditEntryParams(ctx context.Context, r *http.Request, event AuditEvent) (database.AuditEntryParams, error) {
	if c == nil || c.Store == nil {
		return database.AuditEntryParams{}, fmt.Errorf("audit store is not configured")
	}
	if ctx == nil {
		if r != nil {
			ctx = r.Context()
		} else {
			ctx = context.Background()
		}
	}

	if event.ActorID == uuid.Nil && r != nil {
		event.ActorID = GetUserIDFromContext(r)
	}

	if r != nil {
		event = c.withAuditRequestMetadata(r, event)
	}
	event = c.withAuditActorSnapshot(ctx, r, event)

	return database.AuditEntryParams{
		ActorID:       event.ActorID,
		ActorEmail:    event.ActorEmail,
		ActorRole:     event.ActorRole,
		TeamID:        event.TeamID,
		TargetUserID:  event.TargetUserID,
		Action:        event.Action,
		TargetType:    event.TargetType,
		TargetID:      event.TargetID,
		TargetLabel:   event.TargetLabel,
		Outcome:       event.Outcome,
		IPAddress:     event.IPAddress,
		IPCountryCode: event.IPCountryCode,
		UserAgent:     event.UserAgent,
		RequestID:     event.RequestID,
		Details:       event.Details,
		MetadataJSON:  event.MetadataJSON,
	}, nil
}

func (c *Context) withAuditRequestMetadata(r *http.Request, event AuditEvent) AuditEvent {
	if addr, ok := ClientIP(r, c.Config.GetTrustedProxyNetworks()); ok {
		if strings.TrimSpace(event.IPAddress) == "" {
			event.IPAddress = addr.String()
		}
		if strings.TrimSpace(event.IPCountryCode) == "" {
			event.IPCountryCode = CountryCodeFromAddr(addr)
		}
	}
	if strings.TrimSpace(event.UserAgent) == "" {
		event.UserAgent = r.UserAgent()
	}
	if strings.TrimSpace(event.RequestID) == "" {
		event.RequestID = r.Header.Get("X-Request-ID")
	}
	return event
}

func (c *Context) withAuditActorSnapshot(ctx context.Context, r *http.Request, event AuditEvent) AuditEvent {
	if event.ActorID == uuid.Nil {
		return event
	}

	if strings.TrimSpace(event.ActorEmail) == "" {
		if user, err := c.Store.GetUserByID(ctx, event.ActorID); err == nil && user != nil {
			event.ActorEmail = user.Email
		}
	}

	if strings.TrimSpace(event.ActorRole) == "" && event.TeamID != uuid.Nil {
		if role, err := c.Store.GetTenantRole(ctx, event.TeamID, event.ActorID); err == nil {
			event.ActorRole = role
		}
	}
	if strings.TrimSpace(event.ActorRole) == "" && r != nil {
		if permCtx, ok := r.Context().Value(PermissionKey).(PermissionContext); ok {
			event.ActorRole = string(permCtx.InstanceRole)
		}
	}
	if strings.TrimSpace(event.ActorRole) == "" {
		if role, err := c.Store.GetInstanceRole(ctx, event.ActorID); err == nil {
			event.ActorRole = string(role)
		}
	}

	return event
}
