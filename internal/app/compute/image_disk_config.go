package compute

import (
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func autoDiskConfigDisabled(properties map[string]string) bool {
	return imageDiskConfigKeyword(properties["auto_disk_config"]) == "disabled"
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
