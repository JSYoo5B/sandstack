package compute

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const maxServerListLimit = 1000

const serverListSubsetFault = "The server list accepts only name, status, image, flavor, ip, " +
	"changes-since, all_tenants, project_id, tenant_id, limit, and marker."

type serverListOptions struct {
	page          app.PageOptions
	query         url.Values
	ip            *string
	ip6           *string
	allTenants    *string
	project       *string
	limitFault    string
	unknownStatus bool
	status        string
	attributes    app.AttributeFilter
}

const nonAdminAttributeFiltersVersion = 83

var regexAttributeFilters = []string{
	"availability_zone", "config_drive", "key_name", "created_at", "launched_at", "terminated_at",
	"power_state", "progress",
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L114
var taskOnlyStatuses = []string{"reboot", "hard_reboot", "password", "rebuild", "migrating", "resize", "revert_resize"}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L140
var novaServerStatuses = map[string]bool{
	"active": true, "build": true, "confirming_resize": true, "deleted": true, "error": true,
	"hard_reboot": true, "migrating": true, "password": true, "paused": true, "reboot": true,
	"rebuild": true, "rescue": true, "resize": true, "revert_resize": true, "shelved": true,
	"shelved_offloaded": true, "shutoff": true, "soft_deleted": true, "suspended": true,
	"unknown": true, "verify_resize": true,
}

func parseServerListQuery(raw string) (serverListOptions, string) {
	return parseVersionedServerListQuery(raw, baselineMicroversion)
}

func parseVersionedServerListQuery(raw string, version microversion) (serverListOptions, string) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return serverListOptions{}, "The server list query is malformed."
	}
	options := serverListOptions{page: app.PageOptions{Limit: maxServerListLimit}, query: query}
	for field, values := range query {
		if len(values) != 1 {
			return serverListOptions{}, "The server list accepts one value each for name, status, image, flavor, ip, " +
				"changes-since, all_tenants, project_id, tenant_id, limit, and marker."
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
			options.unknownStatus = !novaServerStatuses[pythontext.Lower(value)]
			options.status = pythontext.Lower(value)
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
			if fault := checkIPFilter(field, value); fault != "" {
				return serverListOptions{}, fault
			}
			options.ip = &value
		case "ip6":
			if !version.atLeast(5) {
				return serverListOptions{}, "The server list accepts only name, status, image, flavor, ip, " +
					"changes-since, all_tenants, project_id, tenant_id, limit, and marker."
			}
			if fault := checkIPFilter(field, value); fault != "" {
				return serverListOptions{}, fault
			}
			options.ip6 = &value
		case "tags", "tags-any", "not-tags", "not-tags-any":
			if !version.atLeast(serverTagsMicroversion) {
				return serverListOptions{}, "The server list accepts only name, status, image, flavor, ip, " +
					"changes-since, all_tenants, project_id, tenant_id, limit, and marker."
			}
			if fault := checkRegexFilter(field, value); fault != "" {
				return serverListOptions{}, fault
			}
			setTagFilter(&options.page.Filter, field, strings.Split(value, ","))
		case "changes-since":
			checkpoint, fault := parseServerChangesSince(value)
			if fault != "" {
				return serverListOptions{}, fault
			}
			options.page.Filter.ChangesSince = &checkpoint
		case "changes-before":
			if !version.atLeast(changesBeforeMicroversion) {
				return serverListOptions{}, "The server list accepts only name, status, image, flavor, ip, " +
					"changes-since, all_tenants, project_id, tenant_id, limit, and marker."
			}
			checkpoint, fault := parseServerCheckpoint(field, value)
			if fault != "" {
				return serverListOptions{}, fault
			}
			options.page.Filter.ChangesBefore = &checkpoint
		case "locked", "sort_key", "sort_dir":
			if !version.atLeast(lockedReasonVersion) {
				return serverListOptions{}, serverListSubsetFault
			}
			if fault := parseLockedListField(&options, field, value); fault != "" {
				return serverListOptions{}, fault
			}
		case "availability_zone", "config_drive", "key_name", "created_at", "launched_at", "terminated_at",
			"power_state", "progress":
			if fault := checkRegexFilter(field, value); fault != "" {
				return serverListOptions{}, fault
			}
			if options.attributes.Patterns == nil {
				options.attributes.Patterns = map[string]*regexp.Regexp{}
			}
			options.attributes.Patterns[field] = regexp.MustCompile(value)
		case "user_id":
			options.attributes.UserID = &value
		case "vm_state":
			options.attributes.VMState = &value
		case "task_state":
			options.attributes.TaskState = &value
		case "all_tenants":
			options.allTenants = &value
		case "project_id", "tenant_id":
		case "marker":
			options.page.Marker = value
		case "limit":
			options.page.Limit, options.limitFault = parseServerListLimit(value)
		default:
			return serverListOptions{}, "The server list accepts only name, status, image, flavor, ip, " +
				"changes-since, all_tenants, project_id, tenant_id, limit, and marker."
		}
	}
	if _, sorted := query["sort_dir"]; sorted && options.page.Sort == nil {
		return serverListOptions{}, serverListSubsetFault
	}
	for _, parameter := range strings.Split(raw, "&") {
		key, _, _ := strings.Cut(parameter, "=")
		if key, err := url.QueryUnescape(key); err == nil && (key == "project_id" || key == "tenant_id") {
			project := query.Get(key)
			options.project = &project
		}
	}
	return options, ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L522-L534
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L614-L619
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/utils.py#L71-L110
func parseLockedListField(options *serverListOptions, field, value string) string {
	switch field {
	case "locked":
		locked, known := strictBoolean(value)
		if !known {
			return unrecognizedBooleanFault(value)
		}
		options.page.Filter.Locked = &locked
	case "sort_key":
		if strings.TrimSpace(value) != "locked" {
			return serverListSubsetFault
		}
		if options.page.Sort == nil {
			options.page.Sort = &app.LockedSort{Descending: true}
		}
	default:
		direction := strings.TrimSpace(value)
		if direction != "asc" && direction != "desc" {
			return "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'"
		}
		options.page.Sort = &app.LockedSort{Descending: direction == "desc"}
	}
	return ""
}

// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L226
func strictBoolean(value string) (bool, bool) {
	switch pythontext.Lower(pythontext.TrimSpace(value)) {
	case "1", "t", "true", "on", "y", "yes":
		return true, true
	case "0", "f", "false", "off", "n", "no":
		return false, true
	}
	return false, false
}

func unrecognizedBooleanFault(value string) string {
	return "Unrecognized value '" + value + "', acceptable values are: " +
		"'0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y', 'yes'"
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L504-L519
// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L226
func parseAllTenants(value *string) (bool, string) {
	if value == nil {
		return false, ""
	}
	if *value == "" {
		return true, ""
	}
	if allTenants, known := strictBoolean(*value); known {
		return allTenants, ""
	}
	return false, unrecognizedBooleanFault(*value)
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

func setTagFilter(filter *app.ListFilter, field string, tags []string) {
	switch field {
	case "tags":
		filter.Tags = tags
	case "tags-any":
		filter.TagsAny = tags
	case "not-tags":
		filter.NotTags = tags
	default:
		filter.NotTagsAny = tags
	}
}

func checkRegexFilter(field, value string) string {
	if _, err := regexp.Compile(value); value == "" || !utf8.ValidString(value) || err != nil {
		return fmt.Sprintf("Invalid input for query parameters %s. Value: %s. '%s' is not a 'regex'", field, value, value)
	}
	return ""
}

func checkIPFilter(field, value string) string {
	if fault := checkRegexFilter(field, value); fault != "" {
		return fault
	}
	if strings.Contains(value, `\`) {
		return "The IP filter does not support backslash escaping."
	}
	return ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L227
func (o *serverListOptions) applyAttributeFilters(allFilters bool, version microversion) {
	if !allFilters && !version.atLeast(nonAdminAttributeFiltersVersion) {
		o.attributes = app.AttributeFilter{}
	}
	if o.status != "" {
		o.attributes.VMState = nil
		if slices.Contains(taskOnlyStatuses, o.status) {
			o.attributes.TaskState = nil
		}
	}
	o.page.Filter.Attributes = o.attributes
}
