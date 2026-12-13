package compute

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	versionHeader       = "OpenStack-API-Version"
	legacyVersionHeader = "X-OpenStack-Nova-API-Version"
	versionService      = "compute"
	latestVersion       = "latest"
)

var microversionPattern = regexp.MustCompile(`^([1-9][0-9]*)\.([1-9][0-9]*|0)$`)

type microversion struct {
	major, minor int
}

var (
	baselineMicroversion  = microversion{2, 1}
	maxMicroversion       = microversion{2, 50}
	flavorMaxMicroversion = microversion{2, 55}
)

func (v microversion) atLeast(minor int) bool {
	return v.major > 2 || (v.major == 2 && v.minor >= minor)
}

func (v microversion) after(other microversion) bool {
	return v.major > other.major || (v.major == other.major && v.minor > other.minor)
}

func (v microversion) String() string {
	return fmt.Sprintf("%d.%d", v.major, v.minor)
}

func acceptVersion(w http.ResponseWriter, r *http.Request, maximum microversion) (microversion, bool) {
	requested, present := requestedVersion(r.Header)
	if !present {
		setVersionHeaders(w, baselineMicroversion)
		return baselineMicroversion, true
	}
	if requested == latestVersion {
		setVersionHeaders(w, maxMicroversion)
		return maxMicroversion, true
	}
	parts := microversionPattern.FindStringSubmatch(requested)
	if parts == nil {
		writeFault(w, http.StatusBadRequest, "badRequest", fmt.Sprintf(
			"API Version String %s is of invalid format. Must be of format MajorNum.MinorNum.", requested))
		return microversion{}, false
	}
	major, majorErr := strconv.Atoi(parts[1])
	minor, minorErr := strconv.Atoi(parts[2])
	version := microversion{major, minor}
	setVersionHeaders(w, version)
	if majorErr != nil || minorErr != nil || baselineMicroversion.after(version) || version.after(maximum) {
		writeFault(w, http.StatusNotAcceptable, "computeFault", fmt.Sprintf(
			"Version %s is not supported by the API. Minimum is %s and maximum is %s.",
			version, baselineMicroversion, maxMicroversion))
		return microversion{}, false
	}
	return version, true
}

func setVersionHeaders(w http.ResponseWriter, version microversion) {
	w.Header().Set(versionHeader, versionService+" "+version.String())
	w.Header().Set(legacyVersionHeader, version.String())
	w.Header().Add("Vary", versionHeader)
	w.Header().Add("Vary", legacyVersionHeader)
}

func requestedVersion(headers http.Header) (string, bool) {
	if values := headers.Values(versionHeader); len(values) > 0 {
		entries := strings.Split(strings.Join(values, ","), ",")
		for i := len(entries) - 1; i >= 0; i-- {
			service, version, found := cutWhitespace(strings.TrimSpace(entries[i]))
			if found && strings.EqualFold(service, versionService) && strings.TrimSpace(version) != "" {
				return strings.TrimSpace(version), true
			}
		}
	}
	if values := headers.Values(legacyVersionHeader); len(values) > 0 {
		entries := strings.Split(strings.Join(values, ","), ",")
		return strings.TrimSpace(entries[len(entries)-1]), true
	}
	return "", false
}

func cutWhitespace(entry string) (string, string, bool) {
	index := strings.IndexFunc(entry, unicode.IsSpace)
	if index < 0 {
		return entry, "", false
	}
	return entry[:index], entry[index+1:], true
}
