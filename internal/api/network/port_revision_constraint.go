package network

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

type portRevisionConstraintError struct{ reason string }

func (e portRevisionConstraintError) Error() string {
	return "Bad if-match request: " + e.reason + "."
}

// WebOb's ETag expression uses Python Unicode \s, and requires whitespace
// before every quoted tag except the first. Commas alone are not separators.
// https://github.com/Pylons/webob/blob/ebf7054032ae2fb93c51c5fd3fc0adb24cc29af3/src/webob/descriptors.py
var portRevisionETagPattern = regexp.MustCompile(`(?:^|[\x09-\x0d\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}])(W/)?"((?:\\"|.)*?)"`)

// parsePortRevisionConstraint implements WebOb's strong ETag selection before
// Neutron's revision constraint parser. Unknown tags and weak tags are ignored.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/api/api_common.py#L46-L61
func parsePortRevisionConstraint(header string) (*string, error) {
	if header == "" || header == "*" {
		return nil, nil
	}
	matches := portRevisionETagPattern.FindAllStringSubmatch(header, -1)
	tags := []string{header}
	if len(matches) > 0 {
		tags = nil
		for _, match := range matches {
			if match[1] == "" {
				tags = append(tags, match[2])
			}
		}
	}
	var revision *string
	for _, tag := range tags {
		if !strings.HasPrefix(tag, "revision_number=") {
			continue
		}
		if revision != nil {
			return nil, portRevisionConstraintError{reason: "Multiple revision_number etags are not supported."}
		}
		// Native split has no maxsplit and reads element1, intentionally
		// ignoring a second literal revision_number= within the same tag.
		value := strings.Split(tag, "revision_number=")[1]
		digits := strings.TrimSpace(value)
		digits = strings.TrimPrefix(strings.TrimPrefix(digits, "+"), "-")
		digits = strings.ReplaceAll(digits, "_", "")
		var canonical string
		var valid bool
		if utf8.RuneCountInString(digits) <= 4300 {
			canonical, valid = integers.Parse(value)
		}
		if !valid {
			return nil, portRevisionConstraintError{reason: "Revision number etag must be in the format of revision_number=<int>"}
		}
		revision = &canonical
	}
	return revision, nil
}
