package ingest

import (
	"errors"

	"github.com/nsqio/go-nsq"
	"github.com/nsqio/nsq/nsqd"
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
