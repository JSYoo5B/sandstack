package compute

import (
	"strings"
	"unicode/utf8"
)

const (
	MaxServerTags   = 50
	MaxServerTagLen = 60
)

// ValidTag reports whether the tag is a nonempty string of at most
// MaxServerTagLen characters without '/' or ','.
func ValidTag(tag string) bool {
	return tag != "" && utf8.RuneCountInString(tag) <= MaxServerTagLen && !strings.ContainsAny(tag, "/,")
}
