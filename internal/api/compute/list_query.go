package compute

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

const maxServerListLimit = 1000

type serverListOptions struct {
	page  app.PageOptions
	query url.Values
	ip    *string
}

func parseServerListQuery(raw string) (serverListOptions, string) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return serverListOptions{}, "The server list query is malformed."
	}
	options := serverListOptions{page: app.PageOptions{Limit: maxServerListLimit}, query: query}
	for field, values := range query {
		if len(values) != 1 {
			return serverListOptions{}, "The server list accepts one value each for name, status, image, flavor, ip, changes-since, limit, and marker."
		}
		value := values[0]
		switch field {
		case "name":
			options.page.Filter.Name, err = regexp.Compile(value)
			if value == "" || !utf8.ValidString(value) || err != nil {
				return serverListOptions{}, "The name filter must be a nonempty regular expression."
			}
		case "status":
			status := domain.Status(strings.ToLower(value))
			options.page.Filter.Status = &status
		case "image":
			options.page.Filter.Image = &value
		case "flavor":
			if _, err := regexp.Compile(value); value == "" || !utf8.ValidString(value) || err != nil {
				return serverListOptions{}, fmt.Sprintf(
					"Invalid input for query parameters flavor. Value: %s. '%s' is not a 'regex'", value, value,
				)
			}
			options.page.Filter.Flavor = &value
		case "ip":
			if _, err := regexp.Compile(value); value == "" || !utf8.ValidString(value) || err != nil {
				return serverListOptions{}, fmt.Sprintf(
					"Invalid input for query parameters ip. Value: %s. '%s' is not a 'regex'", value, value,
				)
			}
			if strings.Contains(value, `\`) {
				return serverListOptions{}, "The IP filter does not support backslash escaping."
			}
			options.ip = &value
		case "changes-since":
			checkpoint, fault := parseServerChangesSince(value)
			if fault != "" {
				return serverListOptions{}, fault
			}
			options.page.Filter.ChangesSince = &checkpoint
		case "marker":
			options.page.Marker = value
		case "limit":
			limit, fault := parseServerListLimit(value)
			if fault != "" {
				return serverListOptions{}, fault
			}
			options.page.Limit = limit
		default:
			return serverListOptions{}, "The server list accepts only name, status, image, flavor, ip, changes-since, limit, and marker."
		}
	}
	return options, ""
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L200-L241
func parseServerListLimit(value string) (int, string) {
	canonical, valid := integers.Parse(value)
	if !valid {
		return 0, "Invalid input received: limit must be an integer"
	}
	if strings.HasPrefix(canonical, "-") {
		return 0, "Invalid input received: limit must be >= 0"
	}
	maximum := strconv.Itoa(maxServerListLimit)
	if len(canonical) > len(maximum) || (len(canonical) == len(maximum) && canonical > maximum) {
		return maxServerListLimit, ""
	}
	limit, err := strconv.Atoi(canonical)
	if err != nil {
		return 0, "Invalid input received: limit must be an integer"
	}
	return limit, ""
}
