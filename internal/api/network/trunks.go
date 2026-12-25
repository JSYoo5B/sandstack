package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const maxTrunkDescriptionLength = 1024

var trunkFields = []string{
	"admin_state_up", "id", "name", "tenant_id", "project_id", "port_id", "status", "sub_ports", "description",
	"tags", "created_at", "updated_at", "revision_number", "tags-any", "not-tags", "not-tags-any",
}

type subPortBody struct {
	PortID           string `json:"port_id"`
	SegmentationType string `json:"segmentation_type"`
	SegmentationID   int    `json:"segmentation_id"`
}

type trunkBody struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	PortID       string        `json:"port_id"`
	Status       string        `json:"status"`
	AdminStateUp bool          `json:"admin_state_up"`
	ProjectID    string        `json:"project_id"`
	TenantID     string        `json:"tenant_id"`
	SubPorts     []subPortBody `json:"sub_ports"`
	Tags         []string      `json:"tags"`
	standardAttributesBody
}

type trunkResponse struct {
	Trunk any `json:"trunk"`
}

func describeSubPorts(subPorts []domain.SubPort) []subPortBody {
	bodies := make([]subPortBody, len(subPorts))
	for i, subPort := range subPorts {
		bodies[i] = subPortBody{
			PortID: subPort.PortID, SegmentationType: subPort.SegmentationType,
			SegmentationID: subPort.SegmentationID,
		}
	}
	return bodies
}

func describeTrunk(trunk domain.Trunk) trunkBody {
	return trunkBody{
		ID: trunk.ID, Name: trunk.Name, Description: trunk.Description, PortID: trunk.PortID,
		Status: trunk.Status, AdminStateUp: !trunk.AdminDown,
		ProjectID: trunk.ProjectID, TenantID: trunk.ProjectID,
		SubPorts: describeSubPorts(trunk.SubPorts), Tags: describeTags(trunk.Tags),
		standardAttributesBody: describeStandardAttributes(trunk.StandardAttributes),
	}
}

type trunkDetailsSubPortBody struct {
	subPortBody
	MACAddress string `json:"mac_address"`
}

type trunkDetailsBody struct {
	TrunkID  string                    `json:"trunk_id"`
	SubPorts []trunkDetailsSubPortBody `json:"sub_ports"`
}

// describePortFor adds the binding attributes and tags the caller can read and,
// for a trunk's parent, trunk_details.
func (h handler) describePortFor(caller policyCaller, port domain.Port) portBody {
	body := describePort(port)
	body.portBindingBody = h.describePortBinding(caller, port)
	target, _ := h.service.PortTarget(port.ID)
	body.Tags = describeShownTags(port.Tags, caller.allowed(portTagsRule, target))
	body.QoSNetworkPolicyID = optionalString(h.service.NetworkQoSPolicyID(port.NetworkID))
	body.ResourceRequest = h.describeResourceRequest(caller, port)
	details, found := h.service.PortTrunkDetails(port.ID)
	if !found {
		return body
	}
	body.TrunkDetails = &trunkDetailsBody{TrunkID: details.TrunkID, SubPorts: []trunkDetailsSubPortBody{}}
	for _, subPort := range details.SubPorts {
		body.TrunkDetails.SubPorts = append(body.TrunkDetails.SubPorts, trunkDetailsSubPortBody{
			subPortBody: describeSubPorts([]domain.SubPort{subPort.SubPort})[0], MACAddress: subPort.MACAddress,
		})
	}
	return body
}

func (h handler) registerTrunks(router chi.Router) {
	router.Get(Path+"/trunks", h.withProject(h.listTrunks))
	router.Post(Path+"/trunks", h.withProject(h.createTrunk))
	router.Get(Path+"/trunks/{trunkID}", h.withProject(h.showTrunk))
	router.Put(Path+"/trunks/{trunkID}", h.withProject(h.updateTrunk))
	router.Delete(Path+"/trunks/{trunkID}", h.withProject(h.deleteTrunk))
	router.Get(Path+"/trunks/{trunkID}/get_subports", h.withProject(h.getSubPorts))
	router.Put(Path+"/trunks/{trunkID}/add_subports", h.withProject(h.addSubPorts))
	router.Put(Path+"/trunks/{trunkID}/remove_subports", h.withProject(h.removeSubPorts))
}

// readSubPorts applies Neutron's subports validator and returns its message
// for the first entry it refuses.
func readSubPorts(raw json.RawMessage) ([]app.SubPortRequest, string) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, fmt.Sprintf("Invalid data format for subports: '%s' is not a list", pythonText(raw))
	}
	entries := make([]map[string]json.RawMessage, len(items))
	ports := map[string]bool{}
	segmentations := map[string]bool{}
	for i, item := range items {
		entry, err := readObject(item)
		if err != nil {
			return nil, fmt.Sprintf("Invalid data format for subport: '%s' is not a dict", pythonText(item))
		}
		entries[i] = entry
		rawPort, found := entry["port_id"]
		if !found {
			return nil, "A valid port UUID must be specified"
		}
		var portID string
		if json.Unmarshal(rawPort, &portID) != nil || !uuids.IsLike(portID) {
			return nil, fmt.Sprintf("Invalid UUID for subport: '%s'", pythonText(rawPort))
		}
		if ports[portID] {
			return nil, fmt.Sprintf("Non unique UUID for subport: '%s'", portID)
		}
		ports[portID] = true
		segmentationType := entry["segmentation_type"]
		if pythonText(segmentationType) == domain.SegmentationTypeInherit {
			for j := i + 1; j < len(items); j++ {
				if entries[j], err = readObject(items[j]); err != nil {
					return nil, fmt.Sprintf("Invalid data format for subport: '%s' is not a dict", pythonText(items[j]))
				}
			}
			break
		}
		rawID := entry["segmentation_id"]
		hasID := rawID != nil && !isNull(rawID)
		hasType := segmentationType != nil && !isNull(segmentationType) && pythonText(segmentationType) != ""
		if (!hasType || !hasID) && len(entry) > 1 {
			return nil, fmt.Sprintf("Invalid subport details '%s': missing segmentation information. "+
				"Must specify both segmentation_id and segmentation_type", pythonRepr(items[i]))
		}
		if hasID {
			key := pythonRepr(segmentationType) + "\x00" + pythonRepr(rawID)
			if segmentations[key] {
				return nil, fmt.Sprintf("Segmentation ID '%s' for '%s' is not unique", pythonText(rawID), portID)
			}
			segmentations[key] = true
		}
	}
	requests := make([]app.SubPortRequest, len(entries))
	for i, entry := range entries {
		request := app.SubPortRequest{Text: pythonRepr(items[i])}
		request.PortID = strings.ToLower(pythonText(entry["port_id"]))
		if raw, found := entry["segmentation_type"]; found {
			segmentationType := pythonText(raw)
			request.SegmentationType = &segmentationType
		}
		if raw, found := entry["segmentation_id"]; found {
			if value, ok := pythonInteger(raw); ok && !isNull(raw) {
				request.SegmentationID = &value
			} else {
				text := pythonText(raw)
				request.InvalidID = &text
			}
		}
		requests[i] = request
	}
	return requests, ""
}

func isNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func (a resourceAttributes) trunkText(create *app.TrunkCreate, changes *app.TrunkUpdate) *resourceRequestError {
	if a.has("name") {
		var name string
		if err := a.string("name", &name, false, maxResourceNameLength); err != nil {
			return err
		}
		create.Name, changes.Name = name, &name
	}
	if raw, found := a.fields["description"]; found {
		var description string
		if !decodeCreateField(raw, &description) {
			return invalidAttribute("description", fmt.Sprintf("'%s' is not a valid string", pythonText(raw)))
		}
		if utf8.RuneCountInString(description) > maxTrunkDescriptionLength {
			return invalidAttribute("description",
				fmt.Sprintf("'%s' exceeds maximum length of %d", description, maxTrunkDescriptionLength))
		}
		create.Description, changes.Description = description, &description
	}
	return nil
}

func parseCreateTrunk(data []byte) (app.TrunkCreate, requestOwnership, *resourceRequestError) {
	refuse := func(err *resourceRequestError) (app.TrunkCreate, requestOwnership, *resourceRequestError) {
		return app.TrunkCreate{}, requestOwnership{}, err
	}
	attributes, err := readResourceAttributes(data, "trunk", trunkFields)
	if err != nil {
		return refuse(err)
	}
	ownership, err := attributes.ownership()
	if err != nil {
		return refuse(err)
	}
	for _, field := range []string{
		"id", "port_id", "status", "tags", "created_at", "updated_at", "revision_number",
		"tags-any", "not-tags", "not-tags-any",
	} {
		if field == "port_id" {
			if err := attributes.require(field); err != nil {
				return refuse(err)
			}
		} else if attributes.has(field) {
			return refuse(badResourceRequest("Attribute '%s' not allowed in POST", field))
		}
	}
	var request app.TrunkCreate
	var adminStateUp *bool
	if err := attributes.boolean("admin_state_up", &adminStateUp); err != nil {
		return refuse(err)
	}
	request.AdminDown = adminStateUp != nil && !*adminStateUp
	var changes app.TrunkUpdate
	if err := attributes.trunkText(&request, &changes); err != nil {
		return refuse(err)
	}
	if err := ownership.checkValue(); err != nil {
		return refuse(err)
	}
	var portID *string
	if isNull(attributes.fields["port_id"]) {
		return refuse(invalidAttribute("port_id", "'None' is not a valid UUID"))
	}
	if err := attributes.uuidOrNone("port_id", &portID); err != nil {
		return refuse(err)
	}
	request.PortID = *portID
	if raw, found := attributes.fields["sub_ports"]; found {
		subPorts, reason := readSubPorts(raw)
		if reason != "" {
			return refuse(invalidAttribute("sub_ports", reason))
		}
		request.SubPorts = subPorts
	}
	return request, ownership, nil
}

func parseUpdateTrunk(data []byte) (app.TrunkUpdate, *resourceRequestError) {
	attributes, err := readResourceAttributes(data, "trunk", trunkFields)
	if err != nil {
		return app.TrunkUpdate{}, err
	}
	if err := attributes.rejectReadOnly(
		"id", "tenant_id", "port_id", "status", "sub_ports",
		"tags", "created_at", "updated_at", "revision_number", "tags-any", "not-tags", "not-tags-any",
		"project_id",
	); err != nil {
		return app.TrunkUpdate{}, err
	}
	var changes app.TrunkUpdate
	if err := attributes.boolean("admin_state_up", &changes.AdminStateUp); err != nil {
		return app.TrunkUpdate{}, err
	}
	var create app.TrunkCreate
	if err := attributes.trunkText(&create, &changes); err != nil {
		return app.TrunkUpdate{}, err
	}
	return changes, nil
}

func (c policyCaller) trunkCaller(projectID string) app.TrunkCaller {
	return app.TrunkCaller{ProjectID: projectID, AllProjects: c.global}
}

type trunkCreatePlan struct {
	request app.TrunkCreate
	owner   string
}

func (h handler) createTrunk(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[trunkCreatePlan, domain.Trunk, trunkBody]{
		label:      "trunk",
		resource:   "trunk",
		collection: "trunks",
		quota:      "trunk",
		owner:      func(plan trunkCreatePlan) string { return plan.owner },
		plan: func(data []byte) (trunkCreatePlan, bool) {
			if caller.rejectForeignProject(w, data, "trunk", projectID) {
				return trunkCreatePlan{}, false
			}
			request, ownership, requestErr := parseCreateTrunk(data)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return trunkCreatePlan{}, false
			}
			owner, requestErr := caller.resourceOwner(projectID, ownership)
			if requestErr != nil {
				writeResourceRequestError(w, requestErr)
				return trunkCreatePlan{}, false
			}
			return trunkCreatePlan{request: request, owner: owner}, true
		},
		authorize: func(plan trunkCreatePlan) bool {
			target := policy.Target{"project_id": plan.owner, "tenant_id": plan.owner}
			return caller.authorizeCreate(w, "create_trunk", nil, target)
		},
		create: func(plan trunkCreatePlan) (domain.Trunk, error) {
			return h.service.CreateTrunk(plan.owner, caller.trunkCaller(projectID), plan.request)
		},
		fail: func(_ trunkCreatePlan, _ domain.Trunk, err error) {
			writeTrunkError(w, err)
		},
		describe: func(_ trunkCreatePlan, trunk domain.Trunk) trunkBody {
			return describeTrunk(trunk)
		},
	})
}

// readTrunk resolves a trunk the caller can see and returns its acting project.
func (h handler) readTrunk(
	w http.ResponseWriter, r *http.Request, projectID string,
) (domain.Trunk, policyCaller, policy.Target, bool) {
	trunkID := pathParam(r, "trunkID")
	caller := h.policyCaller(r)
	target, found := h.service.TrunkTarget(trunkID)
	trunk, err := h.service.GetTrunk(caller.acting(projectID, target, found), trunkID)
	if err != nil {
		writeTrunkError(w, err)
		return domain.Trunk{}, caller, nil, false
	}
	return trunk, caller, target, true
}

func (h handler) showTrunk(w http.ResponseWriter, r *http.Request, projectID string) {
	trunk, caller, target, ok := h.readTrunk(w, r, projectID)
	if !ok || !caller.authorizeShow(w, "get_trunk", target) {
		return
	}
	writeJSON(w, http.StatusOK, trunkResponse{
		Trunk: selectFields(describeTrunk(trunk), requestedFields(webob.Query(r.URL.RawQuery))),
	})
}

func (h handler) updateTrunk(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "trunk")
	if !ok {
		return
	}
	changes, requestErr := parseUpdateTrunk(data)
	if requestErr != nil {
		writeResourceRequestError(w, requestErr)
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	trunk, caller, target, ok := h.readTrunk(w, r, projectID)
	if !ok || !caller.authorizeChange(w, "update_trunk", "get_trunk", nil, target) {
		return
	}
	updated, err := h.service.UpdateTrunk(trunk.ProjectID, trunk.ID, changes, ifMatch)
	if err != nil {
		writeTrunkError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, trunkResponse{Trunk: describeTrunk(updated)})
}

func (h handler) deleteTrunk(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	trunk, caller, target, ok := h.readTrunk(w, r, projectID)
	if !ok || !caller.authorizeChange(w, "delete_trunk", "get_trunk", nil, target) {
		return
	}
	if err := h.service.DeleteTrunk(trunk.ProjectID, trunk.ID, ifMatch); err != nil {
		writeTrunkError(w, err)
		return
	}
	writeNoContent(w)
}

func (h handler) getSubPorts(w http.ResponseWriter, r *http.Request, projectID string) {
	trunk, caller, target, ok := h.readTrunk(w, r, projectID)
	if !ok || !caller.authorizeMemberAction(w, "get_subports", "get_trunk", target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		SubPorts []subPortBody `json:"sub_ports"`
	}{SubPorts: describeSubPorts(trunk.SubPorts)})
}

// Neutron hands a member action body to the plugin without attribute validation,
// so a missing body or sub_ports key fails there with a generic 500.
func (h handler) readSubPortAction(
	w http.ResponseWriter, r *http.Request, projectID, action string,
) (domain.Trunk, policyCaller, json.RawMessage, bool) {
	refuse := func() (domain.Trunk, policyCaller, json.RawMessage, bool) {
		return domain.Trunk{}, policyCaller{}, nil, false
	}
	data, ok := readCreateBody(w, r, "trunk")
	if !ok {
		return refuse()
	}
	var body map[string]json.RawMessage
	if len(data) > 0 {
		var err error
		if body, err = readObject(data); err != nil {
			writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Body contains invalid data")
			return refuse()
		}
	}
	trunk, caller, target, ok := h.readTrunk(w, r, projectID)
	if !ok || !caller.authorizeMemberAction(w, action, "get_trunk", target) {
		return refuse()
	}
	subPorts, found := body["sub_ports"]
	if !found {
		writeTrunkError(w, errMalformedSubPorts)
		return refuse()
	}
	return trunk, caller, subPorts, true
}

var errMalformedSubPorts = errors.New("malformed trunk action body")

func (h handler) addSubPorts(w http.ResponseWriter, r *http.Request, projectID string) {
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	trunk, caller, raw, ok := h.readSubPortAction(w, r, projectID, "add_subports")
	if !ok {
		return
	}
	// The plugin counts the entries before it validates them.
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil && items != nil {
		if err := h.service.CheckSubPortLimit(trunk.ProjectID, trunk.ID, len(items)); err != nil {
			writeTrunkError(w, err)
			return
		}
	} else if text := bytes.TrimSpace(raw); len(text) == 0 || (text[0] != '"' && text[0] != '{') {
		writeTrunkError(w, errMalformedSubPorts)
		return
	}
	requests, reason := readSubPorts(raw)
	if reason != "" {
		writeResourceRequestError(w, invalidResourceInput("%s", reason))
		return
	}
	updated, err := h.service.AddSubPorts(trunk.ProjectID, trunk.ID, caller.trunkCaller(projectID), requests, ifMatch)
	if err != nil {
		writeTrunkError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, describeTrunk(updated))
}

func (h handler) removeSubPorts(w http.ResponseWriter, r *http.Request, projectID string) {
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	trunk, _, raw, ok := h.readSubPortAction(w, r, projectID, "remove_subports")
	if !ok {
		return
	}
	if err := h.service.CheckTrunkManageable(trunk.ProjectID, trunk.ID); err != nil {
		writeTrunkError(w, err)
		return
	}
	requests, reason := readSubPorts(raw)
	if reason != "" {
		writeResourceRequestError(w, invalidResourceInput("%s", reason))
		return
	}
	portIDs := make([]string, len(requests))
	for i, request := range requests {
		portIDs[i] = request.PortID
	}
	updated, err := h.service.RemoveSubPorts(trunk.ProjectID, trunk.ID, portIDs, ifMatch)
	if err != nil {
		writeTrunkError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, describeTrunk(updated))
}

func (h handler) listTrunks(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The trunk list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "revision_number", "name", "description", "port_id", "status", "admin_state_up",
		"project_id", "tenant_id", "tags", "tags-any", "not-tags", "not-tags-any") {
		return
	}
	adminStates, err := parseNativeBooleanFilters(query["admin_state_up"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	options, ok := parseLegacyListOptions(w, query, trunkSortKeys...)
	if !ok {
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	page := h.service.ListTrunksPage(projectID, app.TrunkListFilter{
		IDs: query["id"], Names: query["name"], Descriptions: query["description"],
		Revisions: parseRevisionFilter(query),
		PortIDs:   query["port_id"], Statuses: query["status"], AdminStates: adminStates,
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"],
		Tags: parseTagFilter(query), AllProjects: caller.global,
	}, options)
	var shown []string
	response := struct {
		Trunks []any      `json:"trunks"`
		Links  []pageLink `json:"trunks_links,omitempty"`
	}{Trunks: []any{}}
	for _, trunk := range page.Items {
		target, _ := h.service.TrunkTarget(trunk.ID)
		if caller.allowed("get_trunk", target) {
			shown = append(shown, trunk.ID)
			response.Trunks = append(response.Trunks, selectFields(describeTrunk(trunk), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/trunks", shown)
	writeJSON(w, http.StatusOK, response)
}

var trunkErrorStatuses = map[string]int{
	"TrunkNotFound":                     http.StatusNotFound,
	"PortNotFound":                      http.StatusNotFound,
	"SubPortNotFound":                   http.StatusNotFound,
	"InvalidInput":                      http.StatusBadRequest,
	"TooManySubPorts":                   http.StatusBadRequest,
	"TrunkPortInUse":                    http.StatusConflict,
	"ParentPortInUse":                   http.StatusConflict,
	"PortInUse":                         http.StatusConflict,
	"TrunkInUse":                        http.StatusConflict,
	"DuplicateSubPort":                  http.StatusConflict,
	"SubPortMtuGreaterThanTrunkPortMtu": http.StatusConflict,
	"TrunkDisabled":                     http.StatusConflict,
	"TrunkInErrorState":                 http.StatusConflict,
	"PortInUseAsTrunkParent":            http.StatusConflict,
	"PortInUseAsSubPort":                http.StatusConflict,
}

// writeTrunkRefusal reports a trunk refusal and whether err was one.
func writeTrunkRefusal(w http.ResponseWriter, err error) bool {
	var refusal *app.TrunkError
	if !errors.As(err, &refusal) {
		return false
	}
	writeError(w, trunkErrorStatuses[refusal.Kind], refusal.Kind, refusal.Message)
	return true
}

func writeTrunkError(w http.ResponseWriter, err error) {
	if errors.Is(err, app.ErrTrunkOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['trunk'].")
		return
	}
	if !writeTrunkRefusal(w, err) {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
			"Request Failed: internal server error while processing your request.")
	}
}
