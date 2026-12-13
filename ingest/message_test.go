package ingest

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func TestTrackerMetadataStaysOnQueue(t *testing.T) {
	site, session := uuid.New(), uuid.New()
	at := time.Now().UTC()
	source := "  " + strings.Repeat("s", 63) + "é"
	version := strings.Repeat("v", 65)
	hit := api.Hit{ID: uuid.New(), SiteID: site, SessionID: session, Timestamp: at, Path: "/test", TrackerSource: source, TrackerVersion: version}
	event := api.Event{ID: uuid.New(), SiteID: site, SessionID: session, Timestamp: at, Name: "test", TrackerSource: source, TrackerVersion: version}

	encode := func(v any) []byte {
		t.Helper()
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	check := func(public, wire []byte, old, current any, gotSource, gotVersion *string) {
		t.Helper()
		if bytes.Contains(public, []byte("tracker_")) || bytes.Contains(public, []byte("ssss")) || bytes.Contains(public, []byte("vvvv")) {
			t.Fatal("ordinary JSON exposed tracker metadata")
		}
		// Old consumers decode the same flat record and ignore both additions.
		if err := json.Unmarshal(wire, old); err != nil || !bytes.Equal(encode(old), public) {
			t.Fatalf("incompatible message for legacy consumer: %v", err)
		}
		var fields struct {
			Source  string `json:"tracker_source"`
			Version string `json:"tracker_version"`
		}
		if err := json.Unmarshal(wire, &fields); err != nil || fields.Source != strings.Repeat("s", 63) || fields.Version != strings.Repeat("v", 64) {
			t.Fatalf("unbounded or invalid queue metadata: %+v err=%v", fields, err)
		}
		if err := decodeMessage(wire, current); err != nil || *gotSource != fields.Source || *gotVersion != fields.Version || !bytes.Equal(encode(current), public) {
			t.Fatalf("queue round trip changed record or lost metadata: %v", err)
		}
		// Also enforce the limit when a producer has not applied it.
		unbounded := encode(map[string]string{"tracker_source": source, "tracker_version": version})
		if err := decodeMessage(unbounded, current); err != nil || *gotSource != fields.Source || *gotVersion != fields.Version {
			t.Fatalf("unbounded metadata accepted by consumer: %v", err)
		}
		if err := decodeMessage(public, current); err != nil || *gotSource != "" || *gotVersion != "" {
			t.Fatalf("legacy message acquired tracker metadata: %v", err)
		}
	}
	var h api.Hit
	var e api.Event
	check(encode(hit), encode(NewHitMessage(&hit)), &api.Hit{}, &h, &h.TrackerSource, &h.TrackerVersion)
	check(encode(event), encode(NewEventMessage(&event)), &api.Event{}, &e, &e.TrackerSource, &e.TrackerVersion)
	if !bytes.Equal(encode(h), encode(NewHitMessage(&h))) || !bytes.Equal(encode(e), encode(NewEventMessage(&e))) {
		t.Fatal("unknown tracker fields should be absent from the wire")
	}
}
