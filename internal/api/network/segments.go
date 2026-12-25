package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	segmentsPath          = Path + "/segments"
	maxProviderTypeLength = 32
	maxPhysicalNetworkLen = 64
)

var segmentFields = []string{
	"id", "tenant_id", "project_id", "network_id", "physical_network", "network_type", "segmentation_id",
	"name", "description", "revision_number", "created_at", "updated_at",
}

var segmentSortKeys = []string{
	"id", "network_id", "physical_network", "network_type", "segmentation_id", "name",
}

type segmentBody struct {
	ID              string  `json:"id"`
	NetworkID       string  `json:"network_id"`
	Name            *string `json:"name"`
	Description     string  `json:"description"`
	PhysicalNetwork *string `json:"physical_network"`
	NetworkType     string  `json:"network_type"`
	SegmentationID  *int    `json:"segmentation_id"`
	standardAttributesBody
}

type segmentResponse struct {
	Segment any `json:"segment"`
}

func describeSegment(segment app.SegmentView) segmentBody {
	return segmentBody{
		ID: segment.ID, NetworkID: segment.NetworkID, Name: segment.Name, Description: segment.Description,
		PhysicalNetwork: segment.PhysicalNetwork, NetworkType: segment.NetworkType,
		SegmentationID:         segment.SegmentationID,
		standardAttributesBody: describeStandardAttributes(segment.StandardAttributes),
	}
}

func (h handler) registerSegments(router chi.Router) {
	router.Get(segmentsPath, h.withProject(h.listSegments))
	router.Post(segmentsPath, h.withProject(h.createSegment))
	router.Get(segmentsPath+"/{segmentID}", h.withProject(h.showSegment))
	router.Put(segmentsPath+"/{segmentID}", h.withProject(h.updateSegment))
	router.Delete(segmentsPath+"/{segmentID}", h.withProject(h.deleteSegment))
}

func (a resourceAttributes) segmentName(target **string) *resourceRequestError {
	raw, found := a.fields["name"]
	if !found || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	var name string
	if err := a.string("name", &name, false, maxResourceNameLength); err != nil {
		return err
	}
	*target = &name
	return nil
}

func (a resourceAttributes) segmentDescription(target **string) *resourceRequestError {
	description, err := parseDescription(a.fields["description"])
	if err != nil {
		return badResourceRequest("%s", err.Error())
	}
	*target = description
	return nil
}

func parseCreateSegment(data []byte) (app.SegmentCreate, requestOwnership, *resourceRequestError) {
	var request app.SegmentCreate
	var ownership requestOwnership
	attributes, err := readResourceAttributes(data, "segment", segmentFields)
	if err != nil {
		return request, ownership, err
	}
	if attributes.has("id") {
		return request, ownership, badResourceRequest("Attribute 'id' not allowed in POST")
	}
	if err := attributes.require("network_id", "network_type"); err != nil {
		return request, ownership, err
	}
	for _, field := range []string{"revision_number", "created_at", "updated_at"} {
		if attributes.has(field) {
			return request, ownership, badResourceRequest("Attribute '%s' not allowed in POST", field)
		}
	}
	if ownership, err = attributes.ownership(); err != nil {
		return request, ownership, err
	}
	if err := ownership.checkValue(); err != nil {
		return request, ownership, err
	}
	if json.Unmarshal(attributes.fields["network_id"], &request.NetworkID) != nil ||
		!uuids.IsLike(request.NetworkID) {
		return request, ownership, invalidAttribute("network_id",
			fmt.Sprintf("'%s' is not a valid UUID", pythonText(attributes.fields["network_id"])))
	}
	if attributes.has("physical_network") {
		var physicalNetwork string
		if err := attributes.string("physical_network", &physicalNetwork, false, maxPhysicalNetworkLen); err != nil {
			return request, ownership, err
		}
		request.PhysicalNetwork = &physicalNetwork
	}
	if err := attributes.string("network_type", &request.NetworkType, false, maxProviderTypeLength); err != nil {
		return request, ownership, err
	}
	if err := attributes.integer("segmentation_id", &request.SegmentationID, false); err != nil {
		return request, ownership, err
	}
	if err := attributes.segmentName(&request.Name); err != nil {
		return request, ownership, err
	}
	var description *string
	if err := attributes.segmentDescription(&description); err != nil {
		return request, ownership, err
	}
	if description != nil {
		request.Description = *description
	}
	return request, ownership, nil
}

func parseUpdateSegment(data []byte) (app.SegmentUpdate, *resourceRequestError) {
	var changes app.SegmentUpdate
	attributes, err := readResourceAttributes(data, "segment", segmentFields)
	if err != nil {
		return changes, err
	}
	for _, field := range segmentFields {
		if field != "name" && field != "description" && attributes.has(field) {
			return changes, attributes.rejectReadOnly(field)
		}
	}
	changes.SetName = attributes.has("name")
	if err := attributes.segmentName(&changes.Name); err != nil {
		return changes, err
	}
	return changes, attributes.segmentDescription(&changes.Description)
}

func (h handler) createSegment(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "segment")
	if !ok {
		return
	}
	if h.policyCaller(r).rejectForeignProject(w, data, "segment", projectID) {
		return
	}
	request, ownership, requestErr := parseCreateSegment(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	caller := h.policyCaller(r)
	owner, requestErr := caller.resourceOwner(projectID, ownership)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	target := policy.Target{"project_id": owner, "tenant_id": owner}
	if !caller.authorizeCreate(w, "create_segment", nil, target) {
		return
	}
	segment, err := h.service.CreateSegment(request)
	if err != nil {
		writeSegmentError(w, request.NetworkID, "", err)
		return
	}
	writeJSON(w, http.StatusCreated, segmentResponse{Segment: describeSegment(segment)})
}

func (h handler) showSegment(w http.ResponseWriter, r *http.Request, _ string) {
	segmentID := pathParam(r, "segmentID")
	segment, err := h.service.GetSegment(segmentID)
	if err != nil {
		writeSegmentError(w, "", segmentID, err)
		return
	}
	if !h.policyCaller(r).authorizeShow(w, "get_segment", policy.Target{}) {
		return
	}
	writeJSON(w, http.StatusOK, segmentResponse{
		Segment: selectFields(describeSegment(segment), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) listSegments(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The segment list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "network_id", "physical_network", "network_type",
		"segmentation_id", "name", "description", "revision_number") {
		return
	}
	segmentationIDs, err := parseIntegerFilter(query["segmentation_id"])
	if writeRequestError(w, err) {
		return
	}
	options, ok := parseLegacyListOptions(w, query, segmentSortKeys...)
	if !ok {
		return
	}
	page := h.service.ListSegmentsPage(app.SegmentListFilter{
		IDs: query["id"], NetworkIDs: query["network_id"], NetworkTypes: query["network_type"],
		PhysicalNetworks: query["physical_network"], SegmentationIDs: segmentationIDs,
		Names: query["name"], Descriptions: query["description"],
		Revisions: parseRevisionFilter(query),
	}, options)
	var shown []string
	response := struct {
		Segments []any      `json:"segments"`
		Links    []pageLink `json:"segments_links,omitempty"`
	}{Segments: []any{}}
	fields := requestedFields(query)
	if h.policyCaller(r).allowed("get_segment", policy.Target{}) {
		for _, segment := range page.Items {
			shown = append(shown, segment.ID)
			response.Segments = append(response.Segments, selectFields(describeSegment(segment), fields))
		}
	}
	response.Links = h.shownLinks(r, segmentsPath, shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) authorizeSegmentChange(w http.ResponseWriter, r *http.Request, segmentID, action string) bool {
	if _, err := h.service.GetSegment(segmentID); err != nil {
		writeSegmentError(w, "", segmentID, err)
		return false
	}
	return h.policyCaller(r).authorizeChange(w, action, "get_segment", nil, policy.Target{})
}

func (h handler) updateSegment(w http.ResponseWriter, r *http.Request, _ string) {
	data, ok := readCreateBody(w, r, "segment")
	if !ok {
		return
	}
	changes, requestErr := parseUpdateSegment(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	segmentID := pathParam(r, "segmentID")
	if !h.authorizeSegmentChange(w, r, segmentID, "update_segment") {
		return
	}
	segment, err := h.service.UpdateSegment(segmentID, changes, ifMatch)
	if err != nil {
		writeSegmentError(w, "", segmentID, err)
		return
	}
	writeJSON(w, http.StatusOK, segmentResponse{Segment: describeSegment(segment)})
}

func (h handler) deleteSegment(w http.ResponseWriter, r *http.Request, _ string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	segmentID := pathParam(r, "segmentID")
	if !h.authorizeSegmentChange(w, r, segmentID, "delete_segment") {
		return
	}
	if err := h.service.DeleteSegment(segmentID, ifMatch); err != nil {
		writeSegmentError(w, "", segmentID, err)
		return
	}
	writeNoContent(w)
}

func writeSegmentError(w http.ResponseWriter, networkID, segmentID string, err error) {
	var inUse *app.SegmentInUseError
	switch {
	case errors.Is(err, app.ErrSegmentNotFound):
		writeError(w, http.StatusNotFound, "SegmentNotFound",
			fmt.Sprintf("Segment %s could not be found.", segmentID))
	case errors.As(err, &inUse):
		writeError(w, http.StatusConflict, "SegmentInUse",
			fmt.Sprintf("Segment '%s' cannot be deleted: %s.", segmentID, inUse.Error()))
	case errors.Is(err, app.ErrNetworkNotFound):
		writeError(w, http.StatusNotFound, "NetworkNotFound",
			fmt.Sprintf("Network %s could not be found.", networkID))
	case writeMTUError(w, err):
	case writeProviderSegmentError(w, err):
	default:
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
