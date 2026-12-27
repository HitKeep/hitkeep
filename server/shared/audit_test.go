package shared

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestBestEffortAuditAfterDisconnect(t *testing.T) {
	store := newSharedTestStore(t)
	defer store.Close()
	app := &Context{Store: store}
	const email = "audit@example.test"
	user, err := store.CreateUser(t.Context(), email, "hash")
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.GetActiveTenantID(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateTenant(t.Context(), user, "Second", "")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), UserIDKey, user))
	r := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/", nil)
	r.Header.Set("X-Request-ID", "audit-request")
	cancel()

	t.Run("single event keeps actor and request", func(t *testing.T) {
		event := AuditEvent{TeamID: first, Action: "site.deleted", TargetType: "site"}
		if err := app.AppendAuditEventChecked(ctx, r, event); !errors.Is(err, context.Canceled) {
			t.Fatalf("checked audit must honor cancellation, got %v", err)
		}
		app.AppendAuditEvent(ctx, r, event)
		rows, total, err := store.ListTeamAuditEntries(t.Context(), first, event.Action, 10, 0)
		if err != nil || total != 1 || len(rows) != 1 {
			t.Fatalf("expected one team event, got %d, %v", total, err)
		}
		got := rows[0]
		if got.ActorUserID == nil || *got.ActorUserID != user || got.ActorEmailSnapshot != email || got.ActorRoleSnapshot != database.TenantRoleOwner || got.RequestID != "audit-request" {
			t.Fatalf("lost audit context: %+v", got)
		}
	})

	t.Run("all teams remain scoped", func(t *testing.T) {
		event := AuditEvent{ActorID: user, Action: "auth.logout", TargetType: "user"}
		app.AppendAuditEventForUserTeams(ctx, r, user, event)
		for _, team := range []uuid.UUID{first, second.ID} {
			rows, total, err := store.ListTeamAuditEntries(t.Context(), team, event.Action, 10, 0)
			if err != nil || total != 1 || len(rows) != 1 || rows[0].TargetUserID == nil || *rows[0].TargetUserID != user {
				t.Fatalf("team %s: expected one targeted logout, got %+v, %v", team, rows, err)
			}
		}
	})

	t.Run("job cancellation and explicit deadlines stay effective", func(t *testing.T) {
		event := AuditEvent{TeamID: first, ActorID: user, Action: "import.completed"}
		app.AppendAuditEvent(ctx, nil, event)
		expired, stop := context.WithDeadline(t.Context(), time.Time{})
		defer stop()
		app.AppendAuditEvent(expired, r, event)
		_, total, err := store.ListInstanceAuditEntries(t.Context(), database.InstanceAuditFilter{Action: event.Action})
		if err != nil || total != 0 {
			t.Fatalf("unexpected writes beyond caller budget: %d, %v", total, err)
		}
	})
}
