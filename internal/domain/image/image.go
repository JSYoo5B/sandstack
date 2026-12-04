package image

import "time"

const (
	ContainerFormatBare = "bare"
	DiskFormatQCOW2     = "qcow2"
	DiskFormatRaw       = "raw"
)

const (
	VisibilityPublic    = "public"
	VisibilityCommunity = "community"
	VisibilityShared    = "shared"
	VisibilityPrivate   = "private"
)

type Image struct {
	ID              string
	Name            string
	Tags            []string
	ProjectID       string
	Visibility      string
	Size            int64
	VirtualSize     int64
	Checksum        string
	HashAlgo        string
	HashValue       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Deactivated     bool
	Queued          bool
	Staged          bool
	Importing       bool
	Protected       bool
	Hidden          bool
	ContainerFormat string
	DiskFormat      string
	MinDiskGiB      int
	MinRAMMiB       int
	Properties      map[string]string
}

func (i Image) HasKnownSize() bool {
	return !i.Queued
}

func (i Image) Status() string {
	if i.Staged {
		return "uploading"
	}
	if i.Importing {
		return "importing"
	}
	if i.Queued {
		return "queued"
	}
	if i.Deactivated {
		return "deactivated"
	}
	return "active"
}
