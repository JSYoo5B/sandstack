package compute

import "time"

type ConsoleConnection struct {
	InstanceID         string
	Host               string
	Port               int
	InternalAccessPath string
	ExpiresAt          time.Time
}
