package volume

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	poolStatsPolicy    = "scheduler_extension:scheduler_stats:get_pools"
	capabilitiesPolicy = "volume_extension:capabilities"
	hostsPolicy        = "volume_extension:hosts"
)

func (h handler) registerSchedulerRoutes(router chi.Router) {
	router.Get(projectPath+"/scheduler-stats/get_pools", h.withProject(h.listPools))
	router.Get(projectPath+"/capabilities/{host}", h.withProject(h.showCapabilities))
	router.Get(projectPath+"/os-hosts", h.withProject(h.listHosts))
	router.Get(projectPath+"/os-hosts/{host}", h.withProject(h.showHost))
	router.Put(projectPath+"/os-hosts/{host}", h.withProject(h.updateHost))
}

type poolBody struct {
	Name         string         `json:"name"`
	Capabilities map[string]any `json:"capabilities,omitempty"`
}

func (h handler) listPools(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, poolStatsPolicy) {
		return
	}
	var keys []string
	query := map[string]string{}
	if refuseUndecodableQuery(w, r) {
		return
	}
	for _, param := range orderedQuery(r.URL.RawQuery) {
		if _, seen := query[param.key]; !seen {
			keys = append(keys, param.key)
		}
		query[param.key] = param.value
	}
	detail := false
	if value, ok := query["detail"]; ok {
		parsed, valid := parseBoolString(strings.ToLower(strings.TrimSpace(value)))
		if !valid {
			writeFault(w, http.StatusBadRequest, "badRequest", "Value '"+value+"' for 'detail' is not a boolean.")
			return
		}
		detail = parsed
	}
	filter, ok := poolFilter(w, volumeVersion(r), keys, query)
	if !ok {
		return
	}
	pools, err := h.service.Pools(filter)
	var missing app.PoolTypeNotFoundError
	switch {
	case errors.As(err, &missing):
		writeFault(w, http.StatusNotFound, "itemNotFound", missing.Error())
		return
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	bodies := []poolBody{}
	for _, pool := range pools {
		body := poolBody{Name: pool.Name}
		if detail {
			body.Capabilities = pool.Capabilities
		}
		bodies = append(bodies, body)
	}
	writeJSON(w, http.StatusOK, map[string][]poolBody{"pools": bodies})
}

func poolFilter(
	w http.ResponseWriter, version Version, keys []string, query map[string]string,
) (app.PoolFilter, bool) {
	filter := app.PoolFilter{Capabilities: map[string]string{}}
	if !version.AtLeast(3, 28) {
		return filter, true
	}
	var invalid []string
	for _, key := range keys {
		switch key {
		case "detail":
		case "name":
			filter.Name = query[key]
		case "volume_type":
			if version.AtLeast(3, 35) {
				filter.VolumeType = query[key]
			}
		case "all_tenants":
			if !version.AtLeast(3, 31) {
				filter.Capabilities[key] = query[key]
			}
		default:
			if strings.ContainsFunc(key, func(c rune) bool { return c > unicode.MaxASCII }) &&
				version.AtLeast(3, 31) {
				writeFault(w, http.StatusBadRequest, "badRequest", "Filter keys can only contain ASCII characters.")
				return app.PoolFilter{}, false
			}
			if version.AtLeast(3, 31) {
				invalid = append(invalid, key)
				continue
			}
			filter.Capabilities[key] = query[key]
		}
	}
	if len(invalid) > 0 {
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid filters "+strings.Join(invalid, ",")+" are found in query options.")
		return app.PoolFilter{}, false
	}
	return filter, true
}

func (h handler) showCapabilities(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, capabilitiesPolicy) {
		return
	}
	host := pathParam(r, "host")
	if !app.MatchesServiceHost(app.VolumeServiceHost, host) {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Can't find service: "+host)
		return
	}
	capabilities := h.service.BackendCapabilities()
	topic := app.VolumeServiceTopic + "." + app.VolumeServiceHost
	writeJSON(w, http.StatusOK, map[string]any{
		"namespace":           "OS::Storage::Capabilities::" + topic,
		"vendor_name":         capabilities["vendor_name"],
		"volume_backend_name": capabilities["volume_backend_name"],
		"pool_name":           nil,
		"driver_version":      capabilities["driver_version"],
		"storage_protocol":    capabilities["storage_protocol"],
		"display_name":        nil,
		"description":         nil,
		"visibility":          nil,
		"replication_targets": []string{},
		"properties":          capabilities["properties"],
	})
}
