package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	memberSchemaPath     = Path + "/schemas/member"
	memberListSchemaPath = Path + "/schemas/members"
	maxMemberBody        = 64 * 1024
)

var (
	errMemberBody   = errors.New(`Expected a member in the form: {"member": "image_id"}`)
	errMemberStatus = errors.New(`Expected a status in the form: {"status": "status"}`)
)

type memberBody struct {
	ImageID   string `json:"image_id"`
	MemberID  string `json:"member_id"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Schema    string `json:"schema"`
}

func describeMember(member domain.Member) memberBody {
	return memberBody{
		ImageID:   member.ImageID,
		MemberID:  member.MemberID,
		Status:    member.Status,
		CreatedAt: formatImageTime(member.CreatedAt),
		UpdatedAt: formatImageTime(member.UpdatedAt),
		Schema:    apiLink(memberSchemaPath),
	}
}

func (h handler) listMembers(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	members, err := h.service.ListMembers(caller, pathParam(r, "imageID"))
	if err != nil {
		writeMemberError(w, r, err, "")
		return
	}
	body := struct {
		Members []memberBody `json:"members"`
		Schema  string       `json:"schema"`
	}{Members: make([]memberBody, 0, len(members)), Schema: apiLink(memberListSchemaPath)}
	for _, member := range members {
		body.Members = append(body.Members, describeMember(member))
	}
	writeJSON(w, http.StatusOK, body)
}

func (h handler) addMember(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, ok := readMemberRequest(w, r, errMemberBody)
	if !ok {
		return
	}
	raw, found := fields["member"]
	if !found {
		writeError(w, r, "Member to be added not specified", http.StatusBadRequest)
		return
	}
	var value any
	_ = json.Unmarshal(raw, &value)
	if pythonFalsy(value) {
		writeError(w, r, "Member can't be empty", http.StatusBadRequest)
		return
	}
	imageID := pathParam(r, "imageID")
	var member domain.Member
	var err error
	var name string
	switch typed := value.(type) {
	case []any, map[string]any:
		if err = h.service.CheckMemberAdd(caller, imageID); err == nil {
			writeError(w, r, errImageServer.Error(), http.StatusInternalServerError)
			return
		}
	case string:
		name = typed
		member, err = h.service.AddMember(caller, imageID, typed)
	case bool:
		name = pythonString(typed)
		member, err = h.service.AddMember(caller, imageID, "1")
	default:
		name = string(bytes.TrimSpace(raw))
		member, err = h.service.AddMember(caller, imageID, name)
	}
	if errors.Is(err, app.ErrMemberVisibility) {
		writeError(w, r, "Not allowed to create members for image "+imageID+".", http.StatusForbidden)
		return
	}
	if err != nil {
		writeMemberError(w, r, err, name)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		memberBody
		MemberID any `json:"member_id"`
	}{describeMember(member), json.RawMessage(raw)})
}

func (h handler) showMember(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	member, err := h.service.GetMember(caller, pathParam(r, "imageID"), pathParam(r, "memberID"))
	var forbidden *app.ForbiddenError
	if errors.As(err, &forbidden) {
		writeError(w, r, forbidden.Error(), http.StatusNotFound)
		return
	}
	if errors.Is(err, app.ErrMemberVisibility) {
		writeError(w, r, "Only shared images have members.", http.StatusNotFound)
		return
	}
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"))
		return
	}
	writeJSON(w, http.StatusOK, describeMember(member))
}

func (h handler) updateMember(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	fields, ok := readMemberRequest(w, r, errMemberStatus)
	if !ok {
		return
	}
	raw, found := fields["status"]
	if !found {
		writeError(w, r, "Status not specified", http.StatusBadRequest)
		return
	}
	var status string
	_ = json.Unmarshal(raw, &status)

	member, err := h.service.UpdateMember(
		caller, pathParam(r, "imageID"), pathParam(r, "memberID"), status,
	)
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"))
		return
	}
	writeJSON(w, http.StatusOK, describeMember(member))
}

func (h handler) removeMember(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	err := h.service.RemoveMember(caller, pathParam(r, "imageID"), pathParam(r, "memberID"))
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// memberVisibilityMessage is how each member operation reports an image that
// is not shared.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py#L228-L330
func memberVisibilityMessage(method, imageID string) string {
	switch method {
	case http.MethodPut:
		return "Not allowed to update members for image " + imageID + "."
	case http.MethodDelete:
		return "Not allowed to delete members for image " + imageID + "."
	}
	return "Not allowed to list members for image " + imageID + ": Only shared images have members."
}

func pythonFalsy(value any) bool {
	switch typed := value.(type) {
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return value == nil || value == "" || value == false || value == float64(0)
}

func readMemberRequest(
	w http.ResponseWriter, r *http.Request, notObject error,
) (map[string]json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMemberBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image member request is too large.", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err != nil {
		writeError(w, r, "Unable to read the image member request.", http.StatusBadRequest)
		return nil, false
	}
	if _, err := decodeImageBody(data); err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		writeError(w, r, notObject.Error(), http.StatusBadRequest)
		return nil, false
	}
	return fields, true
}

func writeMemberError(w http.ResponseWriter, r *http.Request, err error, memberID string) {
	imageID := pathParam(r, "imageID")
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image "+imageID+" not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrMemberNotFound):
		writeError(w, r, memberID+" not found in the member list of the image "+imageID+".", http.StatusNotFound)
	case errors.Is(err, app.ErrMemberExists):
		writeError(w, r, "Member "+memberID+" is duplicated for image "+imageID, http.StatusConflict)
	case errors.Is(err, app.ErrMemberLimit):
		writeError(w, r, "Image member limit exceeded for image "+imageID+": The limit has been exceeded on the "+
			"number of allowed image members for this image. Attempted: 129, Maximum: 128:",
			http.StatusRequestEntityTooLarge)
	case errors.Is(err, app.ErrMemberVisibility):
		writeError(w, r, memberVisibilityMessage(r.Method, imageID), http.StatusForbidden)
	case errors.Is(err, app.ErrMemberStatus):
		writeError(w, r, `Incorrect request: Status must be "pending", "accepted" or "rejected".`, http.StatusBadRequest)
	default:
		writeError(w, r, "Unable to process the image member request.", http.StatusInternalServerError)
	}
}
