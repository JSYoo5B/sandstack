package compute

import (
	"cmp"
	"errors"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var ErrDiskConfigDisabled = errors.New("image disables automatic disk resize")

func autoDiskConfigDisabled(properties map[string]string) bool {
	return imageDiskConfigKeyword(properties["auto_disk_config"]) == "disabled"
}

// createDiskConfig returns the requested setting, or the boot image's when the
// request has none.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L683-L705
func createDiskConfig(spec ServerCreate, source bootSource, meta *domain.ImageMeta) (bool, error) {
	var properties map[string]string
	if meta != nil {
		properties = meta.Properties
	}
	if spec.AutoDiskConfig == nil {
		return boolFromString(properties["auto_disk_config"]), nil
	}
	if *spec.AutoDiskConfig && autoDiskConfigDisabled(properties) {
		// Nova names no image for a volume, which it prints as None.
		image := cmp.Or(source.imageID, source.metaImageID, "None")
		return false, createError(ErrDiskConfigDisabled,
			"Requested image %s has automatic disk resize disabled.", image)
	}
	return *spec.AutoDiskConfig, nil
}

func boolFromString(value string) bool {
	switch imageDiskConfigKeyword(value) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	default:
		return false
	}
}

func imageDiskConfigKeyword(value string) string {
	value = pythontext.TrimSpace(value)
	// All recognized keywords are ASCII. Go's simple Unicode case mapping can
	// turn dotted capital I into ASCII i, unlike Python's expanding lower().
	for _, character := range value {
		if character > 127 {
			return ""
		}
	}
	return strings.ToLower(value)
}
