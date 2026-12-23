package volume

import (
	"slices"
	"time"
)

type AttachStatus string

const (
	AttachStatusReserved  AttachStatus = "reserved"
	AttachStatusAttaching AttachStatus = "attaching"
	AttachStatusAttached  AttachStatus = "attached"

	AttachStatusErrorAttaching AttachStatus = "error_attaching"
)

type Attachment struct {
	ID             string
	MappingID      string
	VolumeID       string
	ServerID       string
	HostName       string
	Device         string
	Mode           string
	Legacy         bool
	Managed        bool
	Rewritten      bool
	Unconnected    bool
	GuestDevice    string
	Status         AttachStatus
	ConnectionInfo map[string]any
	CreatedAt      time.Time
	UpdatedAt      time.Time
	AttachedAt     time.Time
}

func (a Attachment) Compute() bool {
	return !a.Legacy && !a.Managed
}

func (a Attachment) Stored() bool {
	return a.Managed || a.Rewritten
}

func (v Volume) Attached() bool {
	return len(v.Attachments) > 0
}

func (v Volume) FindAttachment(id string) (Attachment, bool) {
	index := slices.IndexFunc(v.Attachments, func(a Attachment) bool { return a.ID == id })
	if index < 0 {
		return Attachment{}, false
	}
	return v.Attachments[index], true
}

func (v Volume) ServerAttachment(serverID string) (Attachment, bool) {
	index := slices.IndexFunc(v.Attachments, func(a Attachment) bool {
		return a.Compute() && a.ServerID == serverID
	})
	if index < 0 {
		return Attachment{}, false
	}
	return v.Attachments[index], true
}

func (v *Volume) PutAttachment(attachment Attachment) {
	attachments := slices.Clone(v.Attachments)
	index := slices.IndexFunc(attachments, func(a Attachment) bool { return a.ID == attachment.ID })
	if index < 0 {
		attachments = append(attachments, attachment)
	} else {
		attachments[index] = attachment
	}
	v.Attachments = attachments
}

func (v *Volume) RemoveAttachment(id string) {
	v.Attachments = slices.DeleteFunc(slices.Clone(v.Attachments), func(a Attachment) bool { return a.ID == id })
}
