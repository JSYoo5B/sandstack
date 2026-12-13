package compute

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const (
	versionHeader       = "OpenStack-API-Version"
	legacyVersionHeader = "X-OpenStack-Nova-API-Version"
)

var microversionPattern = regexp.MustCompile(`^([1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

type microversion struct {
	major, minor int
}

var (
	baselineMicroversion  = microversion{2, 1}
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
	requested, valid := requestedVersion(r.Header)
	w.Header().Add("Vary", versionHeader)
	w.Header().Add("Vary", legacyVersionHeader)
	if !valid || (requested != "" && requested != "latest" && !microversionPattern.MatchString(requested)) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid Compute API microversion.")
		return microversion{}, false
	}
	version := baselineMicroversion
	switch requested {
	case "":
	case "latest":
		version = maximum
	default:
		parts := microversionPattern.FindStringSubmatch(requested)
		major, majorErr := strconv.Atoi(parts[1])
		minor, minorErr := strconv.Atoi(parts[2])
		version = microversion{major, minor}
		if majorErr != nil || minorErr != nil || baselineMicroversion.after(version) || version.after(maximum) {
			message := "This endpoint supports Compute API version 2.1."
			if maximum != baselineMicroversion {
				message = "This endpoint supports Compute API versions 2.1 to " + maximum.String() + "."
			}
			writeFault(w, http.StatusNotAcceptable, "computeFault", message)
			return microversion{}, false
		}
	}
	w.Header().Set(versionHeader, "compute "+version.String())
	w.Header().Set(legacyVersionHeader, version.String())
	return version, true
}

func requestedVersion(headers http.Header) (string, bool) {
	for _, value := range headers.Values(versionHeader) {
		for _, entry := range strings.Split(value, ",") {
			fields := strings.Fields(entry)
			if len(fields) == 0 || fields[0] != "compute" {
				continue
			}
			if len(fields) != 2 {
				return "", false
			}
			return fields[1], true
		}
	}
	return strings.TrimSpace(headers.Get(legacyVersionHeader)), true
}
