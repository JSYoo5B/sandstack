package volume

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

type hostSummary struct {
	HostName      string `json:"host_name"`
	Service       string `json:"service"`
	Zone          string `json:"zone"`
	ServiceStatus string `json:"service-status"`
	ServiceState  string `json:"service-state"`
	LastUpdate    string `json:"last-update"`
}

type hostResource struct {
	Host            string `json:"host"`
	Project         string `json:"project"`
	VolumeCount     string `json:"volume_count"`
	TotalVolumeGB   string `json:"total_volume_gb"`
	SnapshotCount   string `json:"snapshot_count"`
	TotalSnapshotGB string `json:"total_snapshot_gb"`
}

func (h handler) hostSummaries(r *http.Request) []hostSummary {
	var zone string
	for _, param := range orderedQuery(r.URL.RawQuery) {
		if param.key == "zone" {
			zone = param.value
		}
	}
	summaries := []hostSummary{}
	if zone != "" && zone != app.StandardAvailabilityZone {
		return summaries
	}
	for _, service := range h.service.ServiceHosts() {
		summaries = append(summaries, hostSummary{
			HostName:      service.Host,
			Service:       service.Binary,
			Zone:          app.StandardAvailabilityZone,
			ServiceStatus: "available",
			ServiceState:  "enabled",
			LastUpdate:    service.Updated,
		})
	}
	return summaries
}

func (h handler) listHosts(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, hostsPolicy) {
		return
	}
	if refuseUndecodableQuery(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string][]hostSummary{"hosts": h.hostSummaries(r)})
}

func (h handler) showHost(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, hostsPolicy) {
		return
	}
	host := pathParam(r, "host")
	if !app.MatchesServiceHost(app.VolumeServiceHost, host) || !h.volumeServiceEnabled() {
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Service "+app.VolumeServiceTopic+" could not be found on host "+host+".")
		return
	}
	total, projects := h.service.VolumeHostUsage()
	total.ProjectID = "(total)"
	resources := []map[string]hostResource{}
	for _, usage := range append([]app.HostUsage{total}, projects...) {
		resources = append(resources, map[string]hostResource{"resource": {
			Host:            host,
			Project:         usage.ProjectID,
			VolumeCount:     strconv.Itoa(usage.Volumes),
			TotalVolumeGB:   strconv.Itoa(usage.VolumeGigabytes),
			SnapshotCount:   strconv.Itoa(usage.Snapshots),
			TotalSnapshotGB: strconv.Itoa(usage.SnapshotGigabytes),
		}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"host": resources})
}

func (h handler) volumeServiceEnabled() bool {
	return slices.ContainsFunc(h.service.ServiceHosts(), func(s app.ServiceHost) bool {
		return s.Binary == app.VolumeServiceTopic
	})
}

var updateHostSchema = schemaOf(
	typeIs("object"),
	properties(property("status", schemaOf(typeIs("string"), stringEnum("enable", "disable")))),
)

func (h handler) updateHost(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok {
		return
	}
	if !h.allowed(r, projectID, "context_is_admin") {
		writeFault(w, http.StatusForbidden, "forbidden", "User does not have admin privileges")
		return
	}
	host := pathParam(r, "host")
	if !slices.ContainsFunc(h.hostSummaries(r), func(s hostSummary) bool { return s.HostName == host }) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Host "+host+" could not be found.")
		return
	}
	if !checkRequestSchema(w, body, updateHostSchema) || !h.authorize(w, r, projectID, hostsPolicy) {
		return
	}
	value, _ := decodeValidJSON([]byte(strings.TrimSpace(string(body))))
	enabling := false
	for _, key := range value.keys {
		field := value.fields[key]
		if field.kind != kindString {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
		if strings.ToLower(strings.TrimSpace(key)) != "status" {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid update setting: '"+key+"'")
			return
		}
		if status := strings.ToLower(strings.TrimSpace(field.text)); status != "enable" && status != "disable" {
			writeFault(w, http.StatusBadRequest, "badRequest", "Invalid status: '"+field.text+"'")
			return
		}
		enabling = true
	}
	if enabling {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
