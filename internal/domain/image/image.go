package image

import (
	"slices"
	"time"
)

const (
	ContainerFormatBare = "bare"
	ContainerFormatLUKS = "luks"
	DiskFormatQCOW2     = "qcow2"
	DiskFormatRaw       = "raw"
)

var (
	containerFormats = []string{
		"ami", "ari", "aki", ContainerFormatBare, "ovf", "ova", "docker", "compressed", ContainerFormatLUKS,
	}
	diskFormats = []string{
		"ami", "ari", "aki", "vhd", "vhdx", "vmdk", DiskFormatRaw, DiskFormatQCOW2, "vdi", "iso", "ploop",
	}
)

// ContainerFormats returns the container formats Glance accepts by default, in its configuration order.
func ContainerFormats() []string {
	return slices.Clone(containerFormats)
}

// DiskFormats returns the disk formats Glance accepts by default, in its configuration order.
func DiskFormats() []string {
	return slices.Clone(diskFormats)
}

const (
	VisibilityPublic    = "public"
	VisibilityCommunity = "community"
	VisibilityShared    = "shared"
	VisibilityPrivate   = "private"
)

type Image struct {
	ID              string
	Name            string
	NameNull        bool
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
	Deleted         bool
	Staged          bool
	Importing       bool
	Protected       bool
	Hidden          bool
	ContainerFormat string
	DiskFormat      string
	MinDiskGiB      int
	MinRAMMiB       int
	Properties      map[string]string
	// NullProperties names the entries of Properties whose value is null.
	NullProperties map[string]bool
}

func (i Image) HasKnownSize() bool {
	return !i.Queued
}

func (i Image) Status() string {
	if i.Deleted {
		return "deleted"
	}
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
