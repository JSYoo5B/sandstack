package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"

	appshare "github.com/JSYoo5B/sandstack/internal/app/share"
	domain "github.com/JSYoo5B/sandstack/internal/domain/share"
)

const maxShareFixture = 1 << 16

var shareFixtureID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type shareFixtureRequest struct {
	ProjectID      *string         `json:"project_id"`
	Status         *string         `json:"status"`
	Protocol       *string         `json:"share_proto"`
	ExportLocation json.RawMessage `json:"export_location"`
	Public         bool            `json:"is_public"`
	AccessState    *string         `json:"access_state"`
}

type shareFixtureBody struct {
	ID             string                   `json:"id"`
	ProjectID      string                   `json:"project_id"`
	Status         string                   `json:"status"`
	Protocol       string                   `json:"share_proto"`
	ExportLocation *string                  `json:"export_location"`
	Public         bool                     `json:"is_public"`
	AccessState    string                   `json:"access_state"`
	AccessRules    []shareFixtureAccessRule `json:"access_rules"`
}

type shareFixtureAccessRule struct {
	Type       string `json:"access_type"`
	To         string `json:"access_to"`
	Level      string `json:"access_level"`
	State      string `json:"state"`
	LockReason string `json:"lock_reason"`
}

func registerShareControls(
	router chi.Router, service *appshare.Service, defaultProjectID string, projectExists func(string) bool,
) {
	const sharePath = "/shares/{shareID}"
	router.Put(sharePath, func(w http.ResponseWriter, r *http.Request) {
		share, ok := readShareFixture(w, r, controlPathParam(r, "shareID"), defaultProjectID)
		if !ok {
			return
		}
		if !projectExists(share.ProjectID) {
			http.Error(w, "Project not found", http.StatusBadRequest)
			return
		}
		service.Put(share)
		noContent(w, r)
	})
	router.Get(sharePath, func(w http.ResponseWriter, r *http.Request) {
		share, err := service.Get(controlPathParam(r, "shareID"))
		if err != nil {
			http.Error(w, "Share not found", http.StatusNotFound)
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]shareFixtureBody{"share": describeShareFixture(share)})
	})
	router.Delete(sharePath, func(w http.ResponseWriter, r *http.Request) {
		if err := service.Delete(controlPathParam(r, "shareID")); err != nil {
			http.Error(w, "Share not found", http.StatusNotFound)
			return
		}
		noContent(w, r)
	})
}

// readShareFixture reads an optional JSON object over the default share. A
// null export location leaves the share without one.
func readShareFixture(
	w http.ResponseWriter, r *http.Request, shareID, defaultProjectID string,
) (domain.Share, bool) {
	var request shareFixtureRequest
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxShareFixture))
	if data = bytes.TrimSpace(data); err == nil && len(data) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&request)
		if data[0] != '{' || err == nil && decoder.InputOffset() != int64(len(data)) {
			err = io.ErrUnexpectedEOF
		}
	}
	share := domain.Share{
		ID: shareID, ProjectID: defaultProjectID, Status: domain.StatusAvailable,
		Protocol: domain.ProtocolNFS, Public: request.Public, AccessState: domain.AccessActive,
	}
	for value, target := range map[*string]*string{
		request.ProjectID: &share.ProjectID, request.Status: &share.Status,
		request.Protocol: &share.Protocol, request.AccessState: &share.AccessState,
	} {
		if value != nil {
			*target = *value
		}
	}
	location := "192.0.2.10:/shares/share-" + shareID
	if share.Protocol == domain.ProtocolCephFS {
		location = "192.0.2.10:6789:/volumes/share-" + shareID
	}
	share.ExportLocation = &location
	if err == nil && request.ExportLocation != nil {
		share.ExportLocation = nil
		err = json.Unmarshal(request.ExportLocation, &share.ExportLocation)
	}
	if err != nil || !shareFixtureID.MatchString(shareID) || share.ProjectID == "" ||
		(share.AccessState != domain.AccessActive && share.AccessState != domain.AccessError) {
		http.Error(w, "Invalid share", http.StatusBadRequest)
		return domain.Share{}, false
	}
	return share, true
}

func describeShareFixture(share domain.Share) shareFixtureBody {
	rules := make([]shareFixtureAccessRule, len(share.AccessRules))
	for i, rule := range share.AccessRules {
		rules[i] = shareFixtureAccessRule(rule)
	}
	return shareFixtureBody{
		ID: share.ID, ProjectID: share.ProjectID, Status: share.Status, Protocol: share.Protocol,
		ExportLocation: share.ExportLocation, Public: share.Public, AccessState: share.AccessState,
		AccessRules: rules,
	}
}
