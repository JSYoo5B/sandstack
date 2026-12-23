package volume

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

const invalidInputPrefix = "Invalid input received: "

var clusterFilters = []string{"name", "binary", "is_up", "disabled", "num_hosts", "num_down_hosts"}

var clusterReplicationFilters = []string{"replication_status", "frozen", "active_backend_id"}

// SandStack has no clusters, so the list is empty once its filters pass.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/clusters.py#L35-L108
func (h handler) listClusters(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, "clusters:get_all") {
		return
	}
	allowed := clusterFilters
	if volumeVersion(r).AtLeast(3, 26) {
		allowed = slices.Concat(clusterFilters, clusterReplicationFilters)
	}
	query := map[string]string{}
	var invalid []string
	for _, param := range orderedQuery(r.URL.RawQuery) {
		query[param.key] = param.value
		if !slices.Contains(allowed, param.key) && !slices.Contains(invalid, param.key) {
			invalid = append(invalid, param.key)
		}
	}
	if len(invalid) > 0 {
		writeFault(w, http.StatusBadRequest, "badRequest",
			invalidInputPrefix+"Invalid filter keys: "+strings.Join(invalid, ", "))
		return
	}
	for _, key := range []string{"disabled", "is_up"} {
		if value, found := query[key]; found && !isBooleanText(value) {
			writeFault(w, http.StatusBadRequest, "badRequest",
				"Value '"+value+"' for '"+key+"' is not a boolean.")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": []any{}})
}

func isBooleanText(value string) bool {
	return slices.Contains([]string{"1", "t", "true", "on", "y", "yes", "0", "f", "false", "off", "n", "no"},
		strings.ToLower(value))
}

func (h handler) showCluster(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, "clusters:get") {
		return
	}
	writeClusterNotFound(w, pythontext.Repr(app.VolumeServiceTopic), chi.URLParam(r, "clusterName"))
}

func writeClusterNotFound(w http.ResponseWriter, binary, name string) {
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Cluster {'binary': "+binary+", 'name': "+pythontext.Repr(name)+"} could not be found.")
}

// SandStack has no clusters, so enabling or disabling one finds none.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/clusters.py#L93-L150
func (h handler) updateCluster(schema jsonSchema) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		body, ok := readSchemaBody(w, r)
		if !ok || !versionAllows(w, r, 3, 7) || !validateBody(w, body, schema) ||
			!h.authorize(w, r, projectID, "clusters:update") {
			return
		}
		var fields map[string]*string
		if err := json.Unmarshal(body, &fields); err != nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
		binary := pythontext.Repr(app.VolumeServiceTopic)
		if value, present := fields["binary"]; present {
			binary = "None"
			if value != nil {
				binary = pythontext.Repr(*value)
			}
		}
		name := ""
		if value := fields["name"]; value != nil {
			name = *value
		}
		writeClusterNotFound(w, binary, name)
	}
}

// The backend holds nothing that Block Storage does not manage, so a listing
// that reaches a volume service is empty.
//
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/resource_common_manage.py#L44-L76
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2006-L2044
func (h handler) listManageable(rule, member string) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !h.authorize(w, r, projectID, rule) {
			return
		}
		query := map[string]string{}
		for _, param := range orderedQuery(r.URL.RawQuery) {
			query[param.key] = param.value
		}
		host, cluster := query["host"], ""
		missing := "Host field is missing."
		if volumeVersion(r).AtLeast(3, 17) {
			cluster = query["cluster"]
			missing = "One and only one of cluster and host must be set."
		}
		if (host == "") == (cluster == "") {
			writeFault(w, http.StatusBadRequest, "badRequest", invalidInputPrefix+missing)
			return
		}
		if message := manageableQueryFault(query); message != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", message)
			return
		}
		if cluster != "" {
			writeFault(w, http.StatusNotFound, "itemNotFound",
				"Service "+app.VolumeServiceTopic+" could not be found.")
			return
		}
		backend, _, _ := strings.Cut(host, "#")
		services := h.service.BlockServices()
		index := slices.IndexFunc(services, func(service app.BlockService) bool {
			return service.Binary == app.VolumeServiceTopic && app.MatchesServiceHost(service.Host, backend)
		})
		switch {
		case index < 0:
			writeFault(w, http.StatusNotFound, "itemNotFound",
				"Service "+app.VolumeServiceTopic+" could not be found on host "+backend+".")
		case services[index].Disabled:
			writeFault(w, http.StatusBadRequest, "badRequest", "Service is unavailable at this time.")
		default:
			writeJSON(w, http.StatusOK, map[string]any{member: []any{}})
		}
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L97-L220
func manageableQueryFault(query map[string]string) string {
	if value, found := query["limit"]; found {
		limit, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return "limit param must be an integer"
		}
		if limit < 0 {
			return "limit param must be positive"
		}
	}
	if value, found := query["offset"]; found {
		if _, err := parseVolumeListOffset(value); err != nil {
			return err.Error()
		}
	}
	sorts, sorted := query["sort"]
	key, keyed := query["sort_key"]
	direction, directed := query["sort_dir"]
	if sorted && (keyed || directed) {
		return "The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter."
	}
	if !keyed {
		key = "reference"
	}
	if !directed {
		direction = "desc"
	}
	keys, directions := []string{key}, []string{direction}
	if sorted {
		keys, directions = nil, nil
		for part := range strings.SplitSeq(strings.TrimSpace(sorts), ",") {
			name, order, _ := strings.Cut(part, ":")
			if order == "" {
				order = "desc"
			}
			keys, directions = append(keys, name), append(directions, order)
		}
	}
	if invalid := unlisted(keys, "reference", "size"); invalid != "" {
		return "Invalid sort keys passed: " + invalid
	}
	if invalid := unlisted(directions, "asc", "desc"); invalid != "" {
		return "Invalid sort dirs passed: " + invalid
	}
	return ""
}

func unlisted(values []string, allowed ...string) string {
	var invalid []string
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !slices.Contains(allowed, value) && !slices.Contains(invalid, value) {
			invalid = append(invalid, value)
		}
	}
	return strings.Join(invalid, ", ")
}
