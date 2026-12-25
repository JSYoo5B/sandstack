package compute

import (
	"cmp"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/addresslike"
	"github.com/JSYoo5B/sandstack/internal/platform/integers"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const maxServerListLimit = 1000

type serverListOptions struct {
	page          app.PageOptions
	query         url.Values
	ip            *string
	ip6           *string
	aliasName     *regexp.Regexp
	imageRef      *string
	allTenants    *string
	project       *string
	deleted       *bool
	softDeleted   *bool
	unknownStatus bool
	status        string
	attributes    app.AttributeFilter
	invalidFields []string
	sortFault     string
	lockedFault   string
	adminSortKey  string
}

const nonAdminAttributeFiltersVersion = 83

var matchNothing = regexp.MustCompile(`a^`)

var adminOnlyPatterns = []string{
	"node", "display_description", "locked_by", "root_device_name", "kernel_id", "ramdisk_id", "access_ip_v4",
	"access_ip_v6", "auto_disk_config", "launch_index",
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L114
var taskOnlyStatuses = []string{"reboot", "hard_reboot", "password", "rebuild", "migrating", "resize", "revert_resize"}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L43-L140
var novaServerStatuses = map[string]bool{
	"active": true, "build": true, "deleted": true, "error": true,
	"hard_reboot": true, "migrating": true, "password": true, "paused": true, "reboot": true,
	"rebuild": true, "rescue": true, "resize": true, "revert_resize": true, "shelved": true,
	"shelved_offloaded": true, "shutoff": true, "soft_deleted": true, "suspended": true,
	"verify_resize": true,
}

func parseServerListQuery(raw string) (serverListOptions, string) {
	return parseVersionedServerListQuery(raw, baselineMicroversion)
}

func parseVersionedServerListQuery(raw string, version microversion) (serverListOptions, string) {
	query, err := webob.ParseQuery(raw)
	if err != nil {
		return serverListOptions{}, "The server list query is malformed."
	}
	options := serverListOptions{page: app.PageOptions{Limit: maxServerListLimit}, query: url.Values{}}
	known := serverListParameters(version)
	if fault := serverListValueFault(query, known, version); fault != "" {
		return serverListOptions{}, fault
	}
	for _, field := range webob.QueryNames(raw) {
		values := query[field]
		if len(values) == 0 {
			continue
		}
		private := strings.HasPrefix(field, "_")
		if !private && !slices.Contains(known, field) {
			continue
		}
		// Nova's next link keeps the greatest value of a repeated parameter.
		options.query.Set(field, slices.Max(values))
		if private || slices.Contains(joinedTableParameters, field) {
			options.invalidFields = append(options.invalidFields, field)
			continue
		}
		value := values[len(values)-1]
		switch field {
		case "name":
			pattern, err := compileListPattern(value)
			if err != nil {
				return serverListOptions{}, invalidListPattern(field, value)
			}
			options.page.Filter.Name, options.aliasName = pattern, nil
		case "display_name":
			pattern, err := compileListPattern(value)
			if err != nil {
				return serverListOptions{}, invalidListPattern(field, value)
			}
			options.aliasName = pattern
		case "status":
			options.setStatuses(values)
		case "reservation_id":
			pattern, err := compileListPattern(value)
			if err != nil {
				return serverListOptions{}, invalidListPattern(field, value)
			}
			options.page.Filter.ReservationID = pattern
		case "image":
			options.page.Filter.Image, options.imageRef = &value, nil
		case "image_ref":
			options.imageRef = &value
		case "uuid":
			options.page.Filter.ID = &value
		case "host":
			options.attributes.Host = &value
		case "flavor":
			options.page.Filter.Flavor = &value
		case "ip":
			options.ip = &value
		case "ip6":
			options.ip6 = &value
		case "tags", "tags-any", "not-tags", "not-tags-any":
			setTagFilter(&options.page.Filter, field, strings.Split(value, ","))
		case "changes-since", "changes-before":
			var checkpoint time.Time
			for _, value := range values {
				var fault string
				if checkpoint, fault = parseServerCheckpoint(field, value); fault != "" {
					return serverListOptions{}, fault
				}
			}
			if field == "changes-since" {
				options.page.Filter.ChangesSince = &checkpoint
			} else {
				options.page.Filter.ChangesBefore = &checkpoint
			}
		case "locked":
			locked, recognized := strictBoolean(value)
			if !recognized {
				options.lockedFault = unrecognizedBooleanFault(value)
				continue
			}
			options.page.Filter.Locked = &locked
		case "deleted":
			deleted, _ := strictBoolean(value)
			options.deleted = &deleted
		case "soft_deleted":
			softDeleted := value != ""
			options.softDeleted = &softDeleted
		case "sort_key":
			if fault := sortKeyFault(values, version); fault != "" {
				return serverListOptions{}, fault
			}
		case "availability_zone", "config_drive", "key_name", "created_at", "launched_at", "terminated_at",
			"power_state", "progress", "hostname",
			"node", "display_description", "locked_by", "root_device_name", "kernel_id", "ramdisk_id",
			"access_ip_v4", "access_ip_v6", "auto_disk_config", "launch_index":
			pattern, err := compileListPattern(value)
			switch {
			case errors.Is(err, errListPatternSize):
				return serverListOptions{}, invalidListPattern(field, value)
			case err != nil:
				pattern = matchNothing
			}
			if options.attributes.Patterns == nil {
				options.attributes.Patterns = map[string]*regexp.Regexp{}
			}
			options.attributes.Patterns[field] = pattern
		case "user_id":
			options.attributes.UserID = &value
		case "vm_state":
			options.attributes.VMState = &value
		case "task_state":
			options.attributes.TaskState = &value
		case "all_tenants":
			options.allTenants = &value
		case "project_id", "tenant_id":
			options.project = &value
		case "marker":
			options.page.Marker = value
		case "limit":
			page, fault := parseLimitMarkerPage(url.Values{field: values})
			if fault != "" {
				return serverListOptions{}, fault
			}
			options.page.Limit = page.limit
		}
	}
	if version.atLeast(apiCleanupVersion) {
		if fault := unknownListParameterFault(raw, known); fault != "" {
			return serverListOptions{}, fault
		}
	}
	options.page.Sort, options.adminSortKey, options.sortFault = serverSort(
		query["sort_key"], query["sort_dir"], version)
	return options, ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L574-L719
func serverListValueFault(query url.Values, known []string, version microversion) string {
	regexes, tags := regexListParameters[:len(regexListParameters)-4], regexListParameters[len(regexListParameters)-4:]
	split := slices.Index(regexes, "ip")
	order := slices.Concat(regexes[:split], []string{"sort_key", "changes-since", "ip", "ip6", "created_at", "limit"},
		tags, []string{"changes-before"})
	for _, field := range order {
		values := query[field]
		if len(values) == 0 || !slices.Contains(known, field) {
			continue
		}
		fault := ""
		switch field {
		case "sort_key":
			fault = sortKeyFault(values, version)
		case "limit":
			_, fault = parseLimitMarkerPage(url.Values{field: values})
		default:
			for _, value := range values {
				if field == "changes-since" || field == "changes-before" {
					_, fault = parseServerCheckpoint(field, value)
				} else {
					fault = checkListPattern(field, value)
				}
				if fault != "" {
					break
				}
			}
		}
		if fault != "" {
			return fault
		}
	}
	return ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L684-L719
func unknownListParameterFault(raw string, known []string) string {
	var unknown []string
	for _, field := range webob.QueryNames(raw) {
		if !strings.HasPrefix(field, "_") && !slices.Contains(known, field) {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) == 0 {
		return ""
	}
	slices.Sort(unknown)
	verb := "does"
	if len(unknown) > 1 {
		verb = "do"
	}
	return reprList(unknown) + " " + verb + " not match any of the regexes: '^_'"
}

// IP filters also take no backslash.
func checkListPattern(field, value string) string {
	if field == "ip" || field == "ip6" {
		return checkIPFilter(field, value)
	}
	return checkRegexFilter(field, value)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L126-L140
func (o *serverListOptions) setStatuses(values []string) {
	o.unknownStatus = true
	var statuses []domain.Status
	for _, value := range values {
		lower := pythontext.Lower(value)
		if !novaServerStatuses[lower] {
			continue
		}
		o.unknownStatus = false
		o.status = lower
		statuses = append(statuses, domain.Status(strings.ToLower(value)))
	}
	if len(statuses) > 0 {
		o.page.Filter.Status, o.page.Filter.OrStatuses = &statuses[0], statuses[1:]
	}
}

func (o serverListOptions) listsTaskStatusesOnly() bool {
	taskOnly := func(status domain.Status) bool { return slices.Contains(taskOnlyStatuses, string(status)) }
	status := o.page.Filter.Status
	return status != nil && taskOnly(*status) &&
		!slices.ContainsFunc(o.page.Filter.OrStatuses, func(other domain.Status) bool { return !taskOnly(other) })
}

// listsDeletedOnly reports whether the statuses select only deleted servers.
func (o serverListOptions) listsDeletedOnly() bool {
	status := o.page.Filter.Status
	return status != nil && *status == "deleted" &&
		!slices.ContainsFunc(o.page.Filter.OrStatuses, func(other domain.Status) bool { return other != "deleted" })
}

// deletedScope selects what Nova lists. Deleted servers join a changes-since or
// changes-before list unless a token with all filters says otherwise.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L259-L283
func (o serverListOptions) deletedScope(allFilters bool) app.DeletedScope {
	switch {
	case o.listsDeletedOnly():
		return app.DeletedServers
	case o.deleted != nil && allFilters:
		if *o.deleted {
			return app.DeletedServers
		}
		return app.LiveServers
	case o.page.Filter.ChangesSince != nil || o.page.Filter.ChangesBefore != nil:
		return app.LiveAndDeletedServers
	}
	return app.LiveServers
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
		return invalidListPattern(field, value)
	}
	return ""
}

func checkIPFilter(field, value string) string {
	if fault := checkRegexFilter(field, value); fault != "" {
		return fault
	}
	if addresslike.EscapeDependsOnDatabase(value) {
		return "The IP filter does not support backslash escaping."
	}
	return ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L227
func (o *serverListOptions) applyAttributeFilters(allFilters bool, version microversion) {
	if !allFilters && !version.atLeast(5) {
		o.ip6 = nil
	}
	if !allFilters && !version.atLeast(nonAdminAttributeFiltersVersion) {
		o.attributes = app.AttributeFilter{}
	}
	if allFilters {
		o.page.Filter.Name = cmp.Or(o.aliasName, o.page.Filter.Name)
		o.page.Filter.Image = cmp.Or(o.imageRef, o.page.Filter.Image)
	} else {
		o.page.Filter.ID, o.attributes.Host = nil, nil
		for _, column := range adminOnlyPatterns {
			delete(o.attributes.Patterns, column)
		}
	}
	if !allFilters && !version.atLeast(hostnameMicroversion) {
		delete(o.attributes.Patterns, "hostname")
	}
	if o.status != "" {
		o.attributes.VMState = nil
		if o.listsTaskStatusesOnly() {
			o.attributes.TaskState = nil
		}
	}
	o.page.Filter.Attributes = o.attributes
}
