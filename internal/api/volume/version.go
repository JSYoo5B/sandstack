package volume

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Version is a Block Storage API microversion.
type Version struct {
	Major int
	Minor int
}

var minVersion = Version{Major: 3, Minor: 0}

// MaxVersion is the highest Block Storage microversion SandStack implements
// and advertises.
var MaxVersion = Version{Major: 3, Minor: 44}

const (
	versionHeader  = "OpenStack-API-Version"
	versionService = "volume"
	latestVersion  = "latest"
)

const (
	malformedRequestMessage = "The server could not comply with the request since\r\n" +
		"it is either malformed or otherwise incorrect.\r\n"
	internalErrorMessage = "The server has either erred or is incapable of performing\r\n" +
		"the requested operation.\r\n"
)

var versionPattern = regexp.MustCompile(`^([1-9][0-9]*)\.([1-9][0-9]*|0)$`)

type versionContextKey struct{}

func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor)
}

// AtLeast reports whether v is major.minor or later.
func (v Version) AtLeast(major, minor int) bool {
	return v.Major > major || (v.Major == major && v.Minor >= minor)
}

func (v Version) within(low, high Version) bool {
	return v.AtLeast(low.Major, low.Minor) && high.AtLeast(v.Major, v.Minor)
}

func volumeVersion(r *http.Request) Version {
	if version, ok := r.Context().Value(versionContextKey{}).(Version); ok {
		return version
	}
	return minVersion
}

type versionError struct {
	status  int
	kind    string
	message string
	echo    string
}

func negotiateVersion(values []string, maximum Version) (Version, *versionError) {
	if len(values) == 0 {
		return minVersion, nil
	}
	requested := ""
	for _, entry := range strings.Split(strings.Join(values, ","), ",") {
		if !strings.Contains(entry, versionService) {
			continue
		}
		fields := strings.Fields(entry)
		if len(fields) != 2 {
			return Version{}, &versionError{
				status: http.StatusInternalServerError, kind: "computeFault", message: internalErrorMessage,
			}
		}
		requested = fields[1]
		break
	}
	if requested == "" {
		return Version{}, &versionError{
			status: http.StatusBadRequest, kind: "badRequest", message: malformedRequestMessage,
		}
	}
	if requested == latestVersion {
		return maximum, nil
	}
	match := versionPattern.FindStringSubmatch(requested)
	if match == nil {
		return Version{}, &versionError{
			status: http.StatusBadRequest, kind: "badRequest",
			message: fmt.Sprintf(
				"API Version String %s is of invalid format. Must be of format MajorNum.MinorNum.", requested,
			),
		}
	}
	major, majorErr := strconv.Atoi(match[1])
	minor, minorErr := strconv.Atoi(match[2])
	version := Version{Major: major, Minor: minor}
	if majorErr != nil || minorErr != nil || !version.within(minVersion, maximum) {
		return Version{}, &versionError{
			status: http.StatusNotAcceptable, kind: "computeFault",
			message: fmt.Sprintf(
				"Version %s is not supported by the API. Minimum is %s and maximum is %s.",
				requested, minVersion, maximum,
			),
			echo: requested,
		}
	}
	return version, nil
}

func acceptVersion(w http.ResponseWriter, r *http.Request, maximum Version) (*http.Request, bool) {
	version, err := negotiateVersion(r.Header.Values(versionHeader), maximum)
	if err != nil {
		if err.echo != "" {
			setVersionHeaders(w, err.echo)
		}
		writeFault(w, err.status, err.kind, err.message)
		return nil, false
	}
	setVersionHeaders(w, version.String())
	return r.WithContext(context.WithValue(r.Context(), versionContextKey{}, version)), true
}

func setVersionHeaders(w http.ResponseWriter, version string) {
	if strings.Contains(version, "1.0") || strings.Contains(version, "2.0") {
		return
	}
	w.Header().Set(versionHeader, versionService+" "+version)
	w.Header().Set("Vary", versionHeader)
}
