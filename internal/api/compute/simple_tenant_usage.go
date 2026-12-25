package compute

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	usagePagingMicroversion = 40
	usagePolicyPrefix       = "os_compute_api:os-simple-tenant-usage:"
	usageCollection         = "/os-simple-tenant-usage"
	usageDateFault          = "Invalid datetime string: Datetime is in invalid format"
	usagePeriodFault        = "Invalid start time. The start time cannot occur after the end time."
)

type serverUsageBody struct {
	Hours      float64 `json:"hours"`
	Flavor     string  `json:"flavor"`
	InstanceID string  `json:"instance_id"`
	Name       string  `json:"name"`
	TenantID   string  `json:"tenant_id"`
	MemoryMB   int     `json:"memory_mb"`
	LocalGB    int     `json:"local_gb"`
	VCPUs      int     `json:"vcpus"`
	StartedAt  string  `json:"started_at"`
	EndedAt    *string `json:"ended_at"`
	State      string  `json:"state"`
	Uptime     int64   `json:"uptime"`
}

type tenantUsageBody struct {
	TenantID           string            `json:"tenant_id"`
	ServerUsages       []serverUsageBody `json:"server_usages,omitempty"`
	TotalLocalGBUsage  float64           `json:"total_local_gb_usage"`
	TotalVCPUsUsage    float64           `json:"total_vcpus_usage"`
	TotalMemoryMBUsage float64           `json:"total_memory_mb_usage"`
	TotalHours         float64           `json:"total_hours"`
	Start              string            `json:"start"`
	Stop               string            `json:"stop"`
}

type usageReport struct {
	tenants  []*tenantUsageBody
	count    int
	lastID   string
	pageSize int
	query    url.Values
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py#L256-L303
func (h handler) listUsages(w http.ResponseWriter, r *http.Request, scope requestScope) {
	report, ok := h.usageReport(w, r, scope, "list", "", policy.Target{})
	if !ok {
		return
	}
	response := struct {
		Usages []*tenantUsageBody `json:"tenant_usages"`
		Links  []resourceLink     `json:"tenant_usages_links,omitempty"`
	}{Usages: report.tenants, Links: h.usageLinks(r, scope, usageCollection, report)}
	writeJSON(w, http.StatusOK, response)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py#L305-L357
func (h handler) showUsage(w http.ResponseWriter, r *http.Request, scope requestScope) {
	tenantID := pathParam(r, "tenantID")
	report, ok := h.usageReport(w, r, scope, "show", tenantID, policy.Target{"project_id": tenantID})
	if !ok {
		return
	}
	var usage any = struct{}{}
	if len(report.tenants) > 0 {
		usage = report.tenants[0]
	}
	response := struct {
		Usage any            `json:"tenant_usage"`
		Links []resourceLink `json:"tenant_usage_links,omitempty"`
	}{Usage: usage, Links: h.usageLinks(r, scope, usageCollection+"/"+url.PathEscape(tenantID), report)}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) usageReport(
	w http.ResponseWriter, r *http.Request, scope requestScope, rule, tenantID string, target policy.Target,
) (usageReport, bool) {
	given := webob.Query(r.URL.RawQuery)
	paged := scope.version.atLeast(usagePagingMicroversion)
	page := limitMarkerPage{limit: maxServerListLimit}
	if paged {
		var fault string
		if page, fault = parseLimitMarkerPage(given); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return usageReport{}, false
		}
	}
	if !h.authorize(w, scope, usagePolicyPrefix+rule, target) {
		return usageReport{}, false
	}
	times := stdlibQuery(r)
	start, startValid := parseUsageTime(firstNonEmpty(times["start"]))
	stop, stopValid := parseUsageTime(firstNonEmpty(times["end"]))
	if !startValid || !stopValid {
		writeFault(w, http.StatusBadRequest, "badRequest", usageDateFault)
		return usageReport{}, false
	}
	period, err := h.service.UsagePeriod(start, stop)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", usagePeriodFault)
		return usageReport{}, false
	}
	usages, err := h.service.Usages(appcompute.UsageQuery{
		Period: period, ProjectID: tenantID, Marker: page.marker, Limit: page.limit,
	})
	if errors.Is(err, appcompute.ErrUsageMarkerNotFound) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Marker "+*page.marker+" could not be found.")
		return usageReport{}, false
	}
	if err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to report usage.")
		return usageReport{}, false
	}

	detailed := rule == "show" || firstNonEmpty(given["detailed"]) == "1"
	report := summarizeUsages(usages, period, detailed)
	if paged {
		report.pageSize = page.limit
		report.query = usageLinkQuery(given, rule == "list")
	}
	return report, true
}

func summarizeUsages(usages []appcompute.ServerUsage, period appcompute.UsagePeriod, detailed bool) usageReport {
	report := usageReport{tenants: []*tenantUsageBody{}, count: len(usages)}
	var tenant *tenantUsageBody
	for _, usage := range usages {
		report.lastID = usage.InstanceID
		if tenant == nil || tenant.TenantID != usage.ProjectID {
			tenant = &tenantUsageBody{
				TenantID: usage.ProjectID,
				Start:    formatUsageTime(period.Start),
				Stop:     formatUsageTime(period.Stop),
			}
			report.tenants = append(report.tenants, tenant)
		}
		tenant.TotalLocalGBUsage += float64(usage.LocalGiB) * usage.Hours
		tenant.TotalVCPUsUsage += float64(usage.VCPUs) * usage.Hours
		tenant.TotalMemoryMBUsage += float64(usage.RAMMiB) * usage.Hours
		tenant.TotalHours += usage.Hours
		if !detailed {
			continue
		}
		body := serverUsageBody{
			Hours:      usage.Hours,
			Flavor:     usage.Flavor,
			InstanceID: usage.InstanceID,
			Name:       usage.Name,
			TenantID:   usage.ProjectID,
			MemoryMB:   usage.RAMMiB,
			LocalGB:    usage.LocalGiB,
			VCPUs:      usage.VCPUs,
			StartedAt:  formatUsageTime(usage.StartedAt),
			State:      usage.State,
			Uptime:     usage.Uptime,
		}
		if !usage.EndedAt.IsZero() {
			ended := formatUsageTime(usage.EndedAt)
			body.EndedAt = &ended
		}
		tenant.ServerUsages = append(tenant.ServerUsages, body)
	}
	return report
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L367-L445
func (h handler) usageLinks(
	r *http.Request, scope requestScope, collection string, report usageReport,
) []resourceLink {
	if report.pageSize == 0 || report.count != report.pageSize {
		return nil
	}
	project := scope.pathProject
	if project == "" && scope.projectID != "" && strings.Contains(r.URL.String(), scope.projectID) {
		project = scope.projectID
	}
	report.query.Set("marker", report.lastID)
	href := h.endpointURL(r, Path+computeProjectPath(project)+collection) + "?" + report.query.Encode()
	return []resourceLink{{Rel: "next", Href: href}}
}

// Nova drops query parameters outside its schema and keeps the greatest value
// of a repeated one in the next link.
func usageLinkQuery(given url.Values, list bool) url.Values {
	names := []string{"start", "end", "limit", "marker"}
	if list {
		names = append(names, "detailed")
	}
	query := url.Values{}
	for _, name := range names {
		if values := given[name]; len(values) > 0 {
			query.Set(name, slices.Max(values))
		}
	}
	return query
}

func firstNonEmpty(values []string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func formatUsageTime(value time.Time) string {
	return value.UTC().Format(usageLayout)
}

// The formats are Python strptime's, which accepts unpadded fields.
var usageTimePattern = func() *regexp.Regexp {
	const (
		date     = `(\d{4})-(1[0-2]|0[1-9]|[1-9])-(3[01]|[12]\d|0[1-9]|[1-9]| [1-9])`
		clock    = `(2[0-3]|[01]\d|\d):([0-5]\d|\d):(6[01]|[0-5]\d|\d)`
		fraction = `\.(\d{1,6})`
	)
	return regexp.MustCompile(`(?i)^` + date + `(?:T` + clock + `(?:` + fraction + `)?|\s+` + clock + fraction + `)$`)
}()

// parseUsageTime returns nil for an omitted value and false for an invalid one.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/simple_tenant_usage.py#L198-L222
func parseUsageTime(value string) (*time.Time, bool) {
	if value == "" {
		return nil, true
	}
	match := usageTimePattern.FindStringSubmatch(value)
	if match == nil {
		return nil, false
	}
	fields := match[4:8]
	if fields[0] == "" {
		fields = match[8:12]
	}
	number := func(text string) int {
		parsed, _ := strconv.Atoi(strings.TrimSpace(text))
		return parsed
	}
	year, month, day := number(match[1]), time.Month(number(match[2])), number(match[3])
	hour, minute, second := number(fields[0]), number(fields[1]), number(fields[2])
	microsecond := number((fields[3] + "000000")[:6])
	parsed := time.Date(year, month, day, hour, minute, second, microsecond*int(time.Microsecond), time.UTC)
	if year == 0 || second > 59 || parsed.Day() != day {
		return nil, false
	}
	return &parsed, true
}
