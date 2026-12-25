// Package dns models Designate zones, record sets, and zone transfers.
package dns

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Status string

const (
	StatusActive   Status = "ACTIVE"
	StatusPending  Status = "PENDING"
	StatusError    Status = "ERROR"
	StatusComplete Status = "COMPLETE"
)

type Action string

const (
	ActionNone   Action = "NONE"
	ActionCreate Action = "CREATE"
	ActionUpdate Action = "UPDATE"
	ActionDelete Action = "DELETE"
)

type ZoneType string

const (
	ZonePrimary   ZoneType = "PRIMARY"
	ZoneSecondary ZoneType = "SECONDARY"
	// ZoneCatalog is only known to be refused.
	ZoneCatalog ZoneType = "CATALOG"
)

// DefaultPort is the port Designate leaves out of a zone's masters.
const DefaultPort = 53

type Master struct {
	Host string
	Port int64
}

func (m Master) String() string {
	if m.Port == DefaultPort {
		return m.Host
	}
	return m.Host + ":" + strconv.FormatInt(m.Port, 10)
}

type NameServer struct {
	Hostname string
	Priority int
}

type Zone struct {
	ID            string
	ParentID      string
	PoolID        string
	ProjectID     string
	Name          string
	Email         string
	Description   *string
	Type          ZoneType
	Masters       []Master
	Attributes    map[string]string
	TTL           int64
	Serial        int64
	Refresh       int64
	Retry         int64
	Expire        int64
	Minimum       int64
	Status        Status
	Action        Action
	Version       int
	CreatedAt     time.Time
	UpdatedAt     *time.Time
	TransferredAt *time.Time
	// Shared reports that the zone has shares.
	Shared bool

	// SerialPending marks a change that moves the serial once it is applied.
	SerialPending bool
}

func (z Zone) Clone() Zone {
	z.Masters = slices.Clone(z.Masters)
	z.Attributes = maps.Clone(z.Attributes)
	return z
}

func (z Zone) Deleting() bool { return z.Action == ActionDelete }

// Contains reports whether the zone is a proper ancestor of name.
func (z Zone) Contains(name string) bool { return HasSuffixLabel(name, z.Name) }

// HasSuffixLabel reports whether name lies below parent, ignoring case as
// Designate's storage does.
func HasSuffixLabel(name, parent string) bool {
	return len(name) > len(parent)+1 &&
		strings.EqualFold(name[len(name)-len(parent)-1:], "."+parent)
}

func (z *Zone) Touch(now time.Time) {
	z.Version++
	z.UpdatedAt = &now
}

// Begin records a change the name servers have not applied yet.
func (z *Zone) Begin(action Action, moveSerial bool) {
	z.Action = action
	z.Status = StatusPending
	z.SerialPending = z.SerialPending || moveSerial
}

// Finish applies the outcome of a create or an update. A failed change keeps
// its action, so a later success still finishes it.
func (z *Zone) Finish(succeeded bool) {
	z.Status, z.Action = finish(z.Status, z.Action, succeeded)
}

// SOA is the data of the zone's start of authority record.
func (z Zone) SOA(servers []NameServer) string {
	primary := slices.MinFunc(servers, func(a, b NameServer) int { return a.Priority - b.Priority })
	local, domain, _ := strings.Cut(z.Email, "@")
	fields := []string{primary.Hostname, strings.ReplaceAll(local, ".", `\.`) + "." + domain + "."}
	for _, number := range []int64{z.Serial, z.Refresh, z.Retry, z.Expire, z.Minimum} {
		fields = append(fields, strconv.FormatInt(number, 10))
	}
	return strings.Join(fields, " ")
}

func finish(status Status, action Action, succeeded bool) (Status, Action) {
	switch {
	case succeeded && (status == StatusPending || status == StatusError):
		return StatusActive, ActionNone
	case !succeeded && status == StatusPending:
		return StatusError, action
	default:
		return status, action
	}
}
