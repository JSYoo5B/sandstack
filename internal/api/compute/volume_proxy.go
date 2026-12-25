package compute

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	volumeProxyRemovedMicroversion = 36
	maxVolumeProxyItems            = 1000
	volumePolicyPrefix             = "os_compute_api:os-volumes:"
	cinderRoot                     = "/volume/v3/"
)

const unexpectedFaultPrefix = "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
	"and attach the Nova API log if possible.\n"

var (
	cinderText = schema{typeRule("string")}
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volumes.py
	proxyVolumeSchema = envelopeSchema("volume", schema{
		typeRule("object"),
		propertiesRule(
			property{"volume_type", cinderText},
			property{"metadata", schema{typeRule("object")}},
			property{"snapshot_id", cinderText},
			property{"size", schema{
				typeRule("integer", "string"),
				patternRule(anchoredPattern(`^[0-9]+$`, `^[0-9]+$`)),
				minimumRule(1, "1"),
			}},
			property{"availability_zone", cinderText},
			property{"display_name", cinderText},
			property{"display_description", cinderText},
		),
		requiredRule("size"),
		closedRule(
			"volume_type", "metadata", "snapshot_id", "size", "availability_zone",
			"display_name", "display_description",
		),
	})
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/snapshots.py
	proxySnapshotSchema = envelopeSchema("snapshot", schema{
		typeRule("object"),
		propertiesRule(
			property{"volume_id", cinderText},
			property{"force", schema{typeRule("boolean", "string"), enumRule(booleanChoices()...)}},
			property{"display_name", cinderText},
			property{"display_description", cinderText},
		),
		requiredRule("volume_id"),
		closedRule("volume_id", "force", "display_name", "display_description"),
	})
)

var (
	trueWords  = []string{"True", "TRUE", "true", "1", "ON", "On", "on", "YES", "Yes", "yes"}
	falseWords = []string{"False", "FALSE", "false", "0", "OFF", "Off", "off", "NO", "No", "no"}
)

func booleanChoices() []pyValue {
	choices := []pyValue{{kind: pyBool, flag: true}}
	for _, word := range trueWords {
		choices = append(choices, pyValue{kind: pyString, text: word})
	}
	choices = append(choices, pyValue{kind: pyBool})
	for _, word := range falseWords {
		choices = append(choices, pyValue{kind: pyString, text: word})
	}
	return choices
}

type cinderVolume struct {
	ID               string             `json:"id"`
	Status           string             `json:"status"`
	Size             int                `json:"size"`
	AvailabilityZone *string            `json:"availability_zone"`
	CreatedAt        string             `json:"created_at"`
	Name             *string            `json:"name"`
	Description      *string            `json:"description"`
	VolumeType       *string            `json:"volume_type"`
	SnapshotID       *string            `json:"snapshot_id"`
	Metadata         map[string]any     `json:"metadata"`
	Attachments      []cinderAttachment `json:"attachments"`
}

type cinderAttachment struct {
	ServerID *string `json:"server_id"`
	Device   *string `json:"device"`
}

type proxyVolume struct {
	ID                 string         `json:"id"`
	Status             string         `json:"status"`
	Size               int            `json:"size"`
	AvailabilityZone   *string        `json:"availabilityZone"`
	CreatedAt          string         `json:"createdAt"`
	Attachments        []any          `json:"attachments"`
	DisplayName        *string        `json:"displayName"`
	DisplayDescription *string        `json:"displayDescription"`
	VolumeType         *string        `json:"volumeType"`
	SnapshotID         *string        `json:"snapshotId"`
	Metadata           map[string]any `json:"metadata"`
}

type proxyVolumeAttachment struct {
	ID       string  `json:"id"`
	VolumeID string  `json:"volumeId"`
	ServerID *string `json:"serverId"`
	Device   string  `json:"device,omitempty"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes.py#L42-L101
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L140-L191
func describeProxyVolume(volume cinderVolume) proxyVolume {
	attachments := []any{struct{}{}}
	if len(volume.Attachments) > 0 {
		first := proxyVolumeAttachment{ID: volume.ID, VolumeID: volume.ID, ServerID: volume.Attachments[0].ServerID}
		for _, attachment := range volume.Attachments {
			if sameText(attachment.ServerID, first.ServerID) {
				first.Device = ""
				if attachment.Device != nil {
					first.Device = *attachment.Device
				}
			}
		}
		attachments = []any{first}
	}
	metadata := volume.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	return proxyVolume{
		ID: volume.ID, Status: volume.Status, Size: volume.Size, AvailabilityZone: volume.AvailabilityZone,
		CreatedAt: volume.CreatedAt, Attachments: attachments, DisplayName: volume.Name,
		DisplayDescription: volume.Description, VolumeType: volume.VolumeType, SnapshotID: volume.SnapshotID,
		Metadata: metadata,
	}
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type cinderSnapshot struct {
	ID          string  `json:"id"`
	VolumeID    string  `json:"volume_id"`
	Status      string  `json:"status"`
	Size        int     `json:"size"`
	CreatedAt   string  `json:"created_at"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type proxySnapshot struct {
	ID                 string  `json:"id"`
	VolumeID           string  `json:"volumeId"`
	Status             string  `json:"status"`
	Size               int     `json:"size"`
	CreatedAt          string  `json:"createdAt"`
	DisplayName        *string `json:"displayName"`
	DisplayDescription *string `json:"displayDescription"`
}

func describeProxySnapshot(snapshot cinderSnapshot) proxySnapshot {
	return proxySnapshot{
		ID: snapshot.ID, VolumeID: snapshot.VolumeID, Status: snapshot.Status, Size: snapshot.Size,
		CreatedAt: snapshot.CreatedAt, DisplayName: snapshot.Name, DisplayDescription: snapshot.Description,
	}
}

type cinderReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (reply *cinderReply) Header() http.Header { return reply.header }

func (reply *cinderReply) WriteHeader(status int) {
	if reply.status == 0 {
		reply.status = status
	}
}

func (reply *cinderReply) Write(data []byte) (int, error) {
	reply.WriteHeader(http.StatusOK)
	return reply.body.Write(data)
}

func (reply *cinderReply) succeeded() bool { return reply.status < http.StatusMultipleChoices }

// clientText renders the failure as python-cinderclient stringifies it.
//
// https://github.com/openstack/python-cinderclient/blob/4ffbbc8de8471c1c87e94fae33bd6c56b89f0ae3/cinderclient/exceptions.py#L125-L321
func (reply *cinderReply) clientText() string {
	text := reply.message() + " (HTTP " + strconv.Itoa(reply.status) + ")"
	if id := reply.header.Get("X-Compute-Request-Id"); id != "" {
		text += " (Request-ID: " + id + ")"
	}
	return text
}

func (reply *cinderReply) message() string {
	var faults map[string]httpFault
	if err := json.Unmarshal(reply.body.Bytes(), &faults); err == nil {
		for _, fault := range faults {
			return fault.Message
		}
	}
	if reply.body.Len() > 0 {
		return "n/a"
	}
	return http.StatusText(reply.status)
}

var cinderClientExceptions = map[int]string{
	http.StatusUnauthorized:          "Unauthorized",
	http.StatusNotFound:              "NotFound",
	http.StatusNotAcceptable:         "NotAcceptable",
	http.StatusRequestEntityTooLarge: "OverLimit",
	http.StatusNotImplemented:        "HTTPNotImplemented",
}

func cinderClientClass(status int) string {
	name, ok := cinderClientExceptions[status]
	if !ok {
		name = "ClientException"
	}
	return "cinderclient.exceptions." + name
}

// callCinder sends one Block Storage request with the caller's token.
func (h handler) callCinder(r *http.Request, scope requestScope, method, path string, body any) *cinderReply {
	var content bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&content).Encode(body)
	}
	routing := context.WithValue(r.Context(), chi.RouteCtxKey, (*chi.Context)(nil))
	request, _ := http.NewRequestWithContext(routing, method, cinderRoot+url.PathEscape(scope.projectID)+path, &content)
	request.Host = r.Host
	request.Header.Set("X-Auth-Token", r.Header.Get("X-Auth-Token"))
	if body != nil {
		request.Header.Set("Content-Type", jsonMediaType)
	}
	reply := &cinderReply{header: http.Header{}}
	h.volumeAPI.ServeHTTP(reply, request)
	reply.WriteHeader(http.StatusOK)
	return reply
}

type cinderFaults map[int]func(http.ResponseWriter, *cinderReply)

// writeCinderFault answers a failed call. Statuses the operation does not
// handle become the Nova exception class that escapes the upstream controller.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/volume/cinder.py#L254-L346
func writeCinderFault(w http.ResponseWriter, reply *cinderReply, handled cinderFaults) {
	if write, ok := handled[reply.status]; ok {
		write(w, reply)
		return
	}
	class := cinderClientClass(reply.status)
	switch reply.status {
	case http.StatusForbidden:
		writeFault(w, http.StatusForbidden, "forbidden", reply.clientText())
		return
	case http.StatusBadRequest:
		class = "nova.exception.InvalidInput"
	}
	writeUnexpectedFault(w, class)
}

func writeUnexpectedFault(w http.ResponseWriter, class string) {
	writeFault(w, http.StatusInternalServerError, "computeFault", unexpectedFaultPrefix+"<class '"+class+"'>")
}

func cinderInvalidInput(w http.ResponseWriter, reply *cinderReply) {
	writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+reply.clientText())
}

func cinderMissing(message string) func(http.ResponseWriter, *cinderReply) {
	return func(w http.ResponseWriter, _ *cinderReply) {
		writeFault(w, http.StatusNotFound, "itemNotFound", message)
	}
}

func cinderUnexpected(class string) func(http.ResponseWriter, *cinderReply) {
	return func(w http.ResponseWriter, _ *cinderReply) { writeUnexpectedFault(w, class) }
}

func volumeMissing(id string) string   { return "Volume " + id + " could not be found." }
func snapshotMissing(id string) string { return "Snapshot " + id + " could not be found." }

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes.py
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/snapshots.py
func (h handler) registerVolumeProxy(router chi.Router, prefix string) {
	volumes := prefix + "/os-volumes"
	router.Get(volumes, h.withVolumeQuery("list", h.listProxyVolumes))
	router.Get(volumes+"/detail", h.withVolumeQuery("detail", h.listProxyVolumes))
	router.Post(volumes, h.withVolumeBody("create", proxyVolumeSchema, h.createProxyVolume))
	router.Get(volumes+"/{volumeID}", h.withVolumeCaller("show", h.showProxyVolume))
	router.Delete(volumes+"/{volumeID}", h.withVolumeCaller("delete", h.deleteProxyVolume))
	snapshots := prefix + "/os-snapshots"
	router.Get(snapshots, h.withVolumeQuery("snapshots:list", h.listProxySnapshots))
	router.Get(snapshots+"/detail", h.withVolumeQuery("snapshots:detail", h.listProxySnapshots))
	router.Post(snapshots, h.withVolumeBody("snapshots:create", proxySnapshotSchema, h.createProxySnapshot))
	router.Get(snapshots+"/{snapshotID}", h.withVolumeCaller("snapshots:show", h.showProxySnapshot))
	router.Delete(snapshots+"/{snapshotID}", h.withVolumeCaller("snapshots:delete", h.deleteProxySnapshot))
}

func (h handler) withVolumeProxy(
	next func(http.ResponseWriter, *http.Request, requestScope),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if scope.version.atLeast(volumeProxyRemovedMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		next(w, r, scope)
	})
}

func (h handler) withVolumeCaller(
	action string, next func(http.ResponseWriter, *http.Request, requestScope),
) http.HandlerFunc {
	return h.withVolumeProxy(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		if h.authorizeProject(w, scope, volumePolicyPrefix+action) {
			next(w, r, scope)
		}
	})
}

func (h handler) withVolumeQuery(
	action string, next func(http.ResponseWriter, *http.Request, requestScope),
) http.HandlerFunc {
	return h.withVolumeProxy(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		query := webob.Query(r.URL.RawQuery)
		if fault := integerQueryFault(query, "limit", "offset"); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
		if h.authorizeProject(w, scope, volumePolicyPrefix+action) {
			next(w, r, scope)
		}
	})
}

func (h handler) withVolumeBody(
	action string, rules schema,
	next func(http.ResponseWriter, *http.Request, requestScope, map[string]json.RawMessage),
) http.HandlerFunc {
	return h.withProject(func(w http.ResponseWriter, r *http.Request, scope requestScope) {
		data, ok := readRequestBody(w, r, "volume")
		if !ok {
			return
		}
		body := pyValue{kind: pyNull}
		if len(data) > 0 {
			var err error
			if body, err = decodePython(data); err != nil {
				writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
				return
			}
		}
		if scope.version.atLeast(volumeProxyRemovedMicroversion) {
			writeFault(w, http.StatusNotFound, "itemNotFound", methodNotFoundFault)
			return
		}
		if !validateNovaBody(w, body, rules) || !h.authorizeProject(w, scope, volumePolicyPrefix+action) {
			return
		}
		var envelope map[string]map[string]json.RawMessage
		if err := json.Unmarshal(data, &envelope); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "Malformed request body")
			return
		}
		for _, fields := range envelope {
			next(w, r, scope, fields)
		}
	})
}

// cinderList follows the Block Storage next links, as python-cinderclient does.
func cinderList[T any](
	h handler, w http.ResponseWriter, r *http.Request, scope requestScope, collection string,
) ([]T, bool) {
	items := []T{}
	path := "/" + collection + "/detail"
	for path != "" {
		reply := h.callCinder(r, scope, http.MethodGet, path, nil)
		if !reply.succeeded() {
			writeCinderFault(w, reply, cinderFaults{
				http.StatusBadRequest: cinderUnexpected("nova.exception.InvalidInput"),
			})
			return nil, false
		}
		var page map[string]json.RawMessage
		var batch []T
		var links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		}
		err := json.Unmarshal(reply.body.Bytes(), &page)
		if err == nil {
			err = json.Unmarshal(page[collection], &batch)
		}
		if err != nil {
			writeUnexpectedFault(w, "cinderclient.exceptions.ClientException")
			return nil, false
		}
		items = append(items, batch...)
		path = ""
		if json.Unmarshal(page[collection+"_links"], &links) == nil {
			for _, link := range links {
				if next, err := url.Parse(link.Href); err == nil && link.Rel == "next" {
					path = "/" + collection + "/detail?" + next.RawQuery
				}
			}
		}
	}
	return limitedItems(items, r), true
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L215-L231
func limitedItems[T any](items []T, r *http.Request) []T {
	query := webob.Query(r.URL.RawQuery)
	last := func(name string) int {
		values := query[name]
		if len(values) == 0 {
			return 0
		}
		number, err := strconv.Atoi(values[len(values)-1])
		if err != nil {
			return int(^uint(0) >> 1)
		}
		return number
	}
	limit := last("limit")
	if limit == 0 || limit > maxVolumeProxyItems {
		limit = maxVolumeProxyItems
	}
	items = items[min(last("offset"), len(items)):]
	return items[:min(limit, len(items))]
}

func (h handler) listProxyVolumes(w http.ResponseWriter, r *http.Request, scope requestScope) {
	volumes, ok := cinderList[cinderVolume](h, w, r, scope, "volumes")
	if !ok {
		return
	}
	described := make([]proxyVolume, len(volumes))
	for i, volume := range volumes {
		described[i] = describeProxyVolume(volume)
	}
	writeJSON(w, http.StatusOK, map[string][]proxyVolume{"volumes": described})
}

func (h handler) showProxyVolume(w http.ResponseWriter, r *http.Request, scope requestScope) {
	id := pathParam(r, "volumeID")
	reply := h.callCinder(r, scope, http.MethodGet, "/volumes/"+url.PathEscape(id), nil)
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{http.StatusNotFound: cinderMissing(volumeMissing(id))})
		return
	}
	writeProxyVolume(w, reply)
}

func writeProxyVolume(w http.ResponseWriter, reply *cinderReply) {
	var body struct {
		Volume cinderVolume `json:"volume"`
	}
	if err := json.Unmarshal(reply.body.Bytes(), &body); err != nil {
		writeUnexpectedFault(w, "cinderclient.exceptions.ClientException")
		return
	}
	writeJSON(w, http.StatusOK, map[string]proxyVolume{"volume": describeProxyVolume(body.Volume)})
}

func (h handler) deleteProxyVolume(w http.ResponseWriter, r *http.Request, scope requestScope) {
	id := pathParam(r, "volumeID")
	reply := h.callCinder(r, scope, http.MethodDelete, "/volumes/"+url.PathEscape(id), nil)
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{
			http.StatusBadRequest: cinderInvalidInput,
			http.StatusNotFound:   cinderMissing(volumeMissing(id)),
		})
		return
	}
	writeEmpty(w, http.StatusAccepted)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes.py#L182-L240
func (h handler) createProxyVolume(
	w http.ResponseWriter, r *http.Request, scope requestScope, fields map[string]json.RawMessage,
) {
	if raw, ok := fields["snapshot_id"]; ok {
		var id string
		_ = json.Unmarshal(raw, &id)
		reply := h.callCinder(r, scope, http.MethodGet, "/snapshots/"+url.PathEscape(id), nil)
		if !reply.succeeded() {
			writeCinderFault(w, reply, cinderFaults{http.StatusNotFound: cinderMissing(snapshotMissing(id))})
			return
		}
	}
	volume := map[string]json.RawMessage{}
	for source, target := range map[string]string{
		"size": "size", "snapshot_id": "snapshot_id", "volume_type": "volume_type",
		"availability_zone": "availability_zone", "metadata": "metadata",
		"display_name": "name", "display_description": "description",
	} {
		if value, ok := fields[source]; ok {
			volume[target] = value
		}
	}
	reply := h.callCinder(r, scope, http.MethodPost, "/volumes", map[string]any{"volume": volume})
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{
			http.StatusBadRequest: cinderInvalidInput,
			http.StatusNotFound:   cinderUnexpected("nova.exception.NotFound"),
			http.StatusRequestEntityTooLarge: func(w http.ResponseWriter, reply *cinderReply) {
				writeFault(w, http.StatusForbidden, "forbidden", reply.message())
			},
		})
		return
	}
	var created struct {
		Volume cinderVolume `json:"volume"`
	}
	if err := json.Unmarshal(reply.body.Bytes(), &created); err == nil {
		w.Header().Set("Location", h.endpointURL(r, r.URL.Path)+"/"+created.Volume.ID)
	}
	writeProxyVolume(w, reply)
}

func (h handler) listProxySnapshots(w http.ResponseWriter, r *http.Request, scope requestScope) {
	snapshots, ok := cinderList[cinderSnapshot](h, w, r, scope, "snapshots")
	if !ok {
		return
	}
	described := make([]proxySnapshot, len(snapshots))
	for i, snapshot := range snapshots {
		described[i] = describeProxySnapshot(snapshot)
	}
	writeJSON(w, http.StatusOK, map[string][]proxySnapshot{"snapshots": described})
}

func writeProxySnapshot(w http.ResponseWriter, reply *cinderReply) {
	var body struct {
		Snapshot cinderSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(reply.body.Bytes(), &body); err != nil {
		writeUnexpectedFault(w, "cinderclient.exceptions.ClientException")
		return
	}
	writeJSON(w, http.StatusOK, map[string]proxySnapshot{"snapshot": describeProxySnapshot(body.Snapshot)})
}

func (h handler) showProxySnapshot(w http.ResponseWriter, r *http.Request, scope requestScope) {
	id := pathParam(r, "snapshotID")
	reply := h.callCinder(r, scope, http.MethodGet, "/snapshots/"+url.PathEscape(id), nil)
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{http.StatusNotFound: cinderMissing(snapshotMissing(id))})
		return
	}
	writeProxySnapshot(w, reply)
}

func (h handler) deleteProxySnapshot(w http.ResponseWriter, r *http.Request, scope requestScope) {
	id := pathParam(r, "snapshotID")
	reply := h.callCinder(r, scope, http.MethodDelete, "/snapshots/"+url.PathEscape(id), nil)
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{http.StatusNotFound: cinderMissing(snapshotMissing(id))})
		return
	}
	writeEmpty(w, http.StatusAccepted)
}

func (h handler) createProxySnapshot(
	w http.ResponseWriter, r *http.Request, scope requestScope, fields map[string]json.RawMessage,
) {
	var force any
	_ = json.Unmarshal(fields["force"], &force)
	forced := force == true
	if word, ok := force.(string); ok {
		forced = slices.Contains(trueWords, word)
	}
	snapshot := map[string]any{"volume_id": fields["volume_id"], "force": forced}
	for source, target := range map[string]string{"display_name": "name", "display_description": "description"} {
		if value, ok := fields[source]; ok {
			snapshot[target] = value
		}
	}
	reply := h.callCinder(r, scope, http.MethodPost, "/snapshots", map[string]any{"snapshot": snapshot})
	if !reply.succeeded() {
		writeCinderFault(w, reply, cinderFaults{
			http.StatusNotFound: cinderUnexpected("nova.exception.VolumeNotFound"),
			http.StatusRequestEntityTooLarge: func(w http.ResponseWriter, _ *cinderReply) {
				writeFault(w, http.StatusForbidden, "forbidden", "Quota exceeded for resources: snapshots")
			},
		})
		return
	}
	writeProxySnapshot(w, reply)
}
