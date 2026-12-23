package volume

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

var errMetadataItemMismatch = errors.New("Request body and URI mismatch")

type metadataItemTarget struct {
	param          string
	resource       string
	notFound       error
	keyPattern     *regexp.Regexp
	strictEnvelope bool
	conditional    bool
	schema         jsonSchema
	guard          func(w http.ResponseWriter, r *http.Request, projectID, id string, actions ...string) bool
	readPolicies   []string
	updatePolicies []string
	deletePolicy   string
	read           func(projectID, id string) (map[string]string, error)
	merge          func(projectID, id string, values map[string]string) (map[string]string, error)
	remove         func(projectID, id, key string) error
}

type metadataItemResponse struct {
	Meta map[string]string `json:"meta"`
}

func (h handler) volumeMetadataItems() metadataItemTarget {
	return metadataItemTarget{
		param:          "volumeID",
		resource:       "Volume",
		notFound:       app.ErrVolumeNotFound,
		keyPattern:     cinderMetadataKey,
		strictEnvelope: true,
		conditional:    true,
		schema:         volumeMetadataItemSchema,
		guard:          h.guardVolume,
		readPolicies:   []string{volumeGetPolicy, volumeMetadataGetPolicy},
		updatePolicies: []string{volumeGetPolicy, volumeMetadataUpdatePolicy},
		deletePolicy:   volumeMetadataDeletePolicy,
		read:           h.service.GetVolumeMetadata,
		merge:          h.service.MergeVolumeMetadata,
		remove:         h.service.DeleteVolumeMetadataKey,
	}
}

func (h handler) snapshotMetadataItems() metadataItemTarget {
	return metadataItemTarget{
		param:          "snapshotID",
		resource:       "Snapshot",
		notFound:       app.ErrSnapshotNotFound,
		keyPattern:     snapshotMetadataKey,
		schema:         snapshotMetadataItemSchema,
		guard:          h.guardSnapshot,
		readPolicies:   []string{snapshotGetPolicy, snapshotMetadataGetPolicy},
		updatePolicies: []string{snapshotGetPolicy, snapshotMetadataUpdatePolicy},
		deletePolicy:   snapshotMetadataDeletePolicy,
		read: func(projectID, snapshotID string) (map[string]string, error) {
			snapshot, err := h.service.GetSnapshot(projectID, snapshotID)
			return snapshot.Metadata, err
		},
		merge:  h.service.MergeSnapshotMetadata,
		remove: h.service.DeleteSnapshotMetadataKey,
	}
}

func withRoutableMetadataKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(pathParam(r, "key"), "/") {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	}
}

func (t metadataItemTarget) show(w http.ResponseWriter, r *http.Request, projectID string) {
	id, key := pathParam(r, t.param), pathParam(r, "key")
	if !t.guard(w, r, projectID, id, t.readPolicies...) {
		return
	}
	metadata, err := t.read(projectID, id)
	if err == nil {
		value, ok := metadata[key]
		if !ok {
			err = app.ErrMetadataKeyNotFound
		}
		metadata = map[string]string{key: value}
	}
	t.write(w, id, key, metadata, err)
}

func (t metadataItemTarget) update(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, strings.ToLower(t.resource)+" metadata")
	if !ok {
		return
	}
	id, key := pathParam(r, t.param), pathParam(r, "key")
	if !checkRequestSchema(w, data, t.schema) {
		return
	}
	item, err := parseMetadataItemRequest(data, t.keyPattern, t.strictEnvelope)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if t.conditional {
		matched, err := metadataPreconditionHolds(r, func() (map[string]string, error) {
			return t.read(projectID, id)
		})
		if err != nil {
			t.write(w, id, key, nil, err)
			return
		}
		if !matched {
			writePreconditionFailed(w)
			return
		}
	}
	if _, ok := item[key]; !ok {
		writeFault(w, http.StatusBadRequest, "badRequest", errMetadataItemMismatch.Error())
		return
	}
	if !t.guard(w, r, projectID, id, t.updatePolicies...) {
		return
	}
	_, err = t.merge(projectID, id, item)
	t.write(w, id, key, item, err)
}

func (t metadataItemTarget) delete(w http.ResponseWriter, r *http.Request, projectID string) {
	id, key := pathParam(r, t.param), pathParam(r, "key")
	if !t.guard(w, r, projectID, id, t.readPolicies...) {
		return
	}
	metadata, err := t.read(projectID, id)
	if err == nil {
		if _, ok := metadata[key]; !ok {
			err = app.ErrMetadataKeyNotFound
		}
	}
	if err == nil && !t.guard(w, r, projectID, id, t.deletePolicy) {
		return
	}
	if err == nil {
		err = t.remove(projectID, id, key)
	}
	if err != nil {
		t.write(w, id, key, nil, err)
		return
	}
	writeEmptyBody(w, http.StatusOK)
}

func (t metadataItemTarget) write(w http.ResponseWriter, id, key string, item map[string]string, err error) {
	switch {
	case errors.Is(err, t.notFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", t.resource+" "+id+" could not be found.")
	case errors.Is(err, app.ErrMetadataKeyNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", t.resource+" "+id+" has no metadata with key "+key+".")
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault",
			"Unable to access "+strings.ToLower(t.resource)+" metadata.")
	default:
		writeJSON(w, http.StatusOK, metadataItemResponse{Meta: item})
	}
}

func parseMetadataItemRequest(
	data []byte,
	keyPattern *regexp.Regexp,
	strictEnvelope bool,
) (map[string]string, error) {
	if !utf8.Valid(data) {
		return nil, errInvalidMetadataRequest
	}
	envelope, err := readLastValueObject(data)
	raw, ok := envelope["meta"]
	if err != nil || !ok || strictEnvelope && len(envelope) != 1 {
		return nil, errInvalidMetadataRequest
	}
	item, err := parseMetadataValues(raw, keyPattern)
	if err != nil || len(item) != 1 {
		return nil, errInvalidMetadataRequest
	}
	return item, nil
}
