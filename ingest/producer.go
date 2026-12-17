package ingest

import (
	"errors"
	"time"

	"github.com/nsqio/go-nsq"
	"github.com/nsqio/nsq/nsqd"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

// EmbeddedProducer publishes to the leader's own nsqd. Consumers still use
// NSQ's delivery, acknowledgement and redelivery protocol.
type EmbeddedProducer struct {
	Broker     *nsqd.NSQD
	MaxMsgSize int64
}

func (p *EmbeddedProducer) Ping() error {
	if err := p.Broker.Context().Err(); err != nil {
		return err
	}
	if !p.Broker.IsHealthy() {
		return errors.New("embedded NSQ is unhealthy")
	}
	return nil
}

// Publish takes ownership of body. Keep the TCP PUB checks and wait for the
// broker to accept the message, without copying the encoded payload over TCP.
func (p *EmbeddedProducer) Publish(name string, body []byte) error {
	if !nsq.IsValidTopicName(name) {
		return errors.New("invalid NSQ topic")
	}
	if len(body) == 0 || int64(len(body)) > p.MaxMsgSize {
		return errors.New("invalid NSQ message size")
	}
	if err := p.Broker.Context().Err(); err != nil {
		return err
	}
	topic := p.Broker.GetTopic(name)
	return topic.PutMessage(nsqd.NewMessage(topic.GenerateID(), body))
}

// deferTransfer uses the same channel and deferred queue as a delayed REQ.
// A new broker ID prevents a collision with the still in-flight original.
// Preserve its row ID (including an ID derived from the original NSQ ID),
// tracker metadata, timestamp and retry budget before acknowledging it.
func (p *EmbeddedProducer) deferTransfer(name string, original *nsq.Message, row any) error {
	if err := p.Ping(); err != nil {
		return err
	}
	topic, err := p.Broker.GetExistingTopic(name)
	if err != nil {
		return err
	}
	channel, err := topic.GetExistingChannel("db-writer")
	if err != nil {
		return err
	}
	if channel.Exiting() {
		return errors.New("ingest channel is closing")
	}
	switch v := row.(type) {
	case *api.Hit:
		row = NewHitMessage(v)
	case *api.Event:
		row = NewEventMessage(v)
	}
	body, err := json.Marshal(row)
	if err != nil {
		return err
	}
	msg := nsqd.NewMessage(topic.GenerateID(), body)
	msg.Timestamp = original.Timestamp
	if original.Attempts > 0 {
		msg.Attempts = original.Attempts - 1 // nsqd increments on delivery.
	}
	return channel.StartDeferredTimeout(msg, time.Second)
}
