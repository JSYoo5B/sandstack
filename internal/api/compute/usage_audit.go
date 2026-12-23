package compute

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const auditPeriodLayout = "2006-01-02 15:04:05"

var auditTimestampPattern = regexp.MustCompile(`^(\d{4})-(1[0-2]|0[1-9]|[1-9])-(3[01]|[12]\d|0[1-9]|[1-9]| [1-9])` +
	`\s+(2[0-3]|[0-1]\d|\d):([0-5]\d|\d):(6[01]|[0-5]\d|\d)(\.\d{1,6})?$`)

type instanceUsageAuditBody struct {
	PeriodBeginning string   `json:"period_beginning"`
	PeriodEnding    string   `json:"period_ending"`
	Hosts           int      `json:"num_hosts"`
	HostsDone       int      `json:"num_hosts_done"`
	HostsRunning    int      `json:"num_hosts_running"`
	HostsNotRun     int      `json:"num_hosts_not_run"`
	NotRun          []string `json:"hosts_not_run"`
	Instances       int      `json:"total_instances"`
	Errors          int      `json:"total_errors"`
	OverallStatus   string   `json:"overall_status"`
	Log             struct{} `json:"log"`
}

func (h handler) registerInstanceUsageAuditLog(router chi.Router, prefix string) {
	router.Get(prefix+"/os-instance_usage_audit_log", h.withProject(closedQuery(h.listInstanceUsageAuditLogs)))
	router.Get(prefix+"/os-instance_usage_audit_log/{before}", h.withProject(closedQuery(h.showInstanceUsageAuditLog)))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_usage_audit_log.py#L34-L130
func (h handler) listInstanceUsageAuditLogs(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-instance-usage-audit-log:list", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Log instanceUsageAuditBody `json:"instance_usage_audit_logs"`
	}{Log: instanceUsageAudit(h.service.InstanceUsageAudit(nil))})
}

func (h handler) showInstanceUsageAuditLog(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-instance-usage-audit-log:show", policy.Target{}) {
		return
	}
	id := pathParam(r, "before")
	before, ok := parseAuditTimestamp(id)
	if !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid timestamp for date "+id)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Log instanceUsageAuditBody `json:"instance_usage_audit_log"`
	}{Log: instanceUsageAudit(h.service.InstanceUsageAudit(&before))})
}

func parseAuditTimestamp(value string) (time.Time, bool) {
	groups := auditTimestampPattern.FindStringSubmatch(value)
	if groups == nil || strings.Contains(value, ".") != (groups[7] != "") {
		return time.Time{}, false
	}
	var fields [6]int
	for i := range fields {
		fields[i], _ = strconv.Atoi(strings.TrimSpace(groups[i+1]))
	}
	year, month, day, second := fields[0], time.Month(fields[1]), fields[2], fields[5]
	var nanoseconds int
	if fraction := strings.TrimPrefix(groups[7], "."); fraction != "" {
		nanoseconds, _ = strconv.Atoi(fraction + strings.Repeat("0", 9-len(fraction)))
	}
	parsed := time.Date(year, month, day, fields[3], fields[4], second, nanoseconds, time.UTC)
	return parsed, year > 0 && second < 60 && parsed.Day() == day
}

func instanceUsageAudit(audit appcompute.InstanceUsageAudit) instanceUsageAuditBody {
	hosts := len(audit.Hosts)
	done := "ALL"
	if hosts > 0 {
		done = fmt.Sprintf("0 of %d", hosts)
	}
	return instanceUsageAuditBody{
		PeriodBeginning: audit.PeriodBeginning.Format(auditPeriodLayout),
		PeriodEnding:    audit.PeriodEnding.Format(auditPeriodLayout),
		Hosts:           hosts,
		HostsNotRun:     hosts,
		NotRun:          audit.Hosts,
		OverallStatus:   done + " hosts done. 0 errors.",
	}
}
