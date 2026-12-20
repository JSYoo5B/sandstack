package volume

import "time"

const (
	QoSConsumerBackEnd  = "back-end"
	QoSConsumerFrontEnd = "front-end"
	QoSConsumerBoth     = "both"
)

type QoSSpecs struct {
	ID        string
	Name      string
	Consumer  string
	Specs     map[string]NullableText
	CreatedAt time.Time
}
