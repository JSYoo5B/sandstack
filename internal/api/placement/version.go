package placement

import (
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// version is the minor part of a microversion. The major part is always 1.
type version int

const (
	unknownVersion version = -1
	maxVersion     version = 39

	versionHeader = "OpenStack-API-Version"
	// variedHeader is the spelling that microversion-parse puts in Vary.
	//
	// https://github.com/openstack/microversion-parse/blob/e2229deb70ea52746ab9faf70ffd1f71417d7368/microversion_parse/middleware.py#L110-L122
	variedHeader = "openstack-api-version"
	serviceType  = "placement"
)

func (v version) String() string { return fmt.Sprintf("1.%d", int(v)) }

// negotiate reads the microversion of a request.
//
// https://github.com/openstack/microversion-parse/blob/e2229deb70ea52746ab9faf70ffd1f71417d7368/microversion_parse/__init__.py
func negotiate(header http.Header) (version, error) {
	requested := "1.0"
	values := strings.Split(strings.Join(header.Values(versionHeader), ","), ",")
	for i := len(values) - 1; i >= 0; i-- {
		fields := strings.Fields(values[i])
		if len(fields) < 2 || !strings.EqualFold(fields[0], serviceType) {
			continue
		}
		requested = strings.TrimSpace(strings.TrimSpace(values[i])[len(fields[0]):])
		break
	}
	if requested == "latest" {
		return maxVersion, nil
	}
	malformed := func(reason string) error {
		return badRequest("Invalid microversion: invalid version string: %s; %s", requested, reason)
	}
	parts := strings.SplitN(requested, ".", 2)
	numbers := make([]*big.Int, len(parts))
	for i, part := range parts {
		canonical, ok := integers.Parse(part)
		if !ok {
			return unknownVersion, malformed("invalid literal for int() with base 10: " + pythontext.Repr(part))
		}
		numbers[i], _ = new(big.Int).SetString(canonical, 10)
	}
	if len(numbers) < 2 {
		return unknownVersion, malformed("Version.__new__() missing 1 required positional argument: 'minor'")
	}
	major, minor := numbers[0], numbers[1]
	if major.Cmp(big.NewInt(1)) != 0 || minor.Sign() < 0 || minor.Cmp(big.NewInt(int64(maxVersion))) > 0 {
		return unknownVersion, notAcceptable("Invalid microversion: Unacceptable version header: " + requested)
	}
	return version(minor.Int64()), nil
}
