package image

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	memberSchemaPath     = Path + "/schemas/member"
	memberListSchemaPath = Path + "/schemas/members"
	maxMemberBody        = 64 * 1024
)

var (
	errMemberBody   = errors.New(`expected a member in the form {"member": "<project_id>"}`)
	errMemberStatus = errors.New(`expected a status in the form {"status": "<status>"}`)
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

func (h handler) listMembers(w http.ResponseWriter, r *http.Request, projectID string) {
	members, err := h.service.ListMembers(projectID, pathParam(r, "imageID"))
	if err != nil {
		writeMemberError(w, r, err, "", "get_members")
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

func (h handler) addMember(w http.ResponseWriter, r *http.Request, projectID string) {
	fields, ok := readMemberRequest(w, r)
	if !ok {
		return
	}
	var memberID *string
	if raw, found := fields["member"]; !found || json.Unmarshal(raw, &memberID) != nil ||
		memberID == nil || *memberID == "" {
		writeError(w, r, errMemberBody.Error(), http.StatusBadRequest)
		return
	}

	member, err := h.service.AddMember(projectID, pathParam(r, "imageID"), *memberID)
	if errors.Is(err, app.ErrMemberVisibility) {
		writeError(w, r, "Not allowed to create members for image "+pathParam(r, "imageID")+".", http.StatusForbidden)
		return
	}
	if err != nil {
		writeMemberError(w, r, err, *memberID, "add_member")
		return
	}
	writeJSON(w, http.StatusOK, describeMember(member))
}

func (h handler) showMember(w http.ResponseWriter, r *http.Request, projectID string) {
	member, err := h.service.GetMember(projectID, pathParam(r, "imageID"), pathParam(r, "memberID"))
	if errors.Is(err, app.ErrMemberVisibility) {
		writeError(w, r, "Only shared images have members.", http.StatusNotFound)
		return
	}
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"), "get_member")
		return
	}
	writeJSON(w, http.StatusOK, describeMember(member))
}

func (h handler) updateMember(w http.ResponseWriter, r *http.Request, projectID string) {
	fields, ok := readMemberRequest(w, r)
	if !ok {
		return
	}
	raw, found := fields["status"]
	if !found {
		writeError(w, r, errMemberStatus.Error(), http.StatusBadRequest)
		return
	}
	var status string
	_ = json.Unmarshal(raw, &status)

	member, err := h.service.UpdateMember(
		projectID, pathParam(r, "imageID"), pathParam(r, "memberID"), status,
	)
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"), "modify_member")
		return
	}
	writeJSON(w, http.StatusOK, describeMember(member))
}

func (h handler) removeMember(w http.ResponseWriter, r *http.Request, projectID string) {
	err := h.service.RemoveMember(projectID, pathParam(r, "imageID"), pathParam(r, "memberID"))
	if err != nil {
		writeMemberError(w, r, err, pathParam(r, "memberID"), "delete_member")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readMemberRequest(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMemberBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image member request is too large.", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err != nil || !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil || fields == nil {
		writeError(w, r, "Body expected in request.", http.StatusBadRequest)
		return nil, false
	}
	return fields, true
}

func writeMemberError(w http.ResponseWriter, r *http.Request, err error, memberID, action string) {
	imageID := pathParam(r, "imageID")
	switch {
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "Image not found.", http.StatusNotFound)
	case errors.Is(err, app.ErrMemberNotFound):
		writeError(w, r, memberID+" not found in the member list of the image "+imageID+".", http.StatusNotFound)
	case errors.Is(err, app.ErrMemberExists):
		writeError(w, r, "Member "+memberID+" is duplicated for image "+imageID, http.StatusConflict)
	case errors.Is(err, app.ErrMemberLimit):
		writeError(w, r, "The image member count exceeds the limit of 128.", http.StatusRequestEntityTooLarge)
	case errors.Is(err, app.ErrMemberVisibility):
		writeError(w, r, "Only shared images have members.", http.StatusForbidden)
	case errors.Is(err, app.ErrMemberForbidden):
		writeError(w, r, "You are not authorized to complete "+action+" action.", http.StatusForbidden)
	case errors.Is(err, app.ErrMemberStatus):
		writeError(w, r, `Incorrect request: Status must be "pending", "accepted" or "rejected".`, http.StatusBadRequest)
	default:
		writeError(w, r, "Unable to process the image member request.", http.StatusInternalServerError)
	}
}
