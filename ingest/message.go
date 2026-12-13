package ingest

import (
	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// Keep the original top-level fields for queued messages and older consumers.
// Only these queue wrappers expose the private tracker fields on hits and events.
type hitMessage struct {
	*api.Hit
	Source  string `json:"tracker_source,omitempty"`
	Version string `json:"tracker_version,omitempty"`
}

type eventMessage struct {
	*api.Event
	Source  string `json:"tracker_source,omitempty"`
	Version string `json:"tracker_version,omitempty"`
}

func NewHitMessage(hit *api.Hit) hitMessage {
	return hitMessage{Hit: hit, Source: api.TrimTrackerField(hit.TrackerSource), Version: api.TrimTrackerField(hit.TrackerVersion)}
}

func NewEventMessage(event *api.Event) eventMessage {
	return eventMessage{Event: event, Source: api.TrimTrackerField(event.TrackerSource), Version: api.TrimTrackerField(event.TrackerVersion)}
}

func decodeMessage(body []byte, dst any) error {
	switch v := dst.(type) {
	case *api.Hit:
		msg := hitMessage{Hit: v}
		if err := json.Unmarshal(body, &msg); err != nil {
			return err
		}
		v.TrackerSource, v.TrackerVersion = api.TrimTrackerField(msg.Source), api.TrimTrackerField(msg.Version)
	case *api.Event:
		msg := eventMessage{Event: v}
		if err := json.Unmarshal(body, &msg); err != nil {
			return err
		}
		v.TrackerSource, v.TrackerVersion = api.TrimTrackerField(msg.Source), api.TrimTrackerField(msg.Version)
	default:
		return json.Unmarshal(body, dst)
	}
	return nil
}
