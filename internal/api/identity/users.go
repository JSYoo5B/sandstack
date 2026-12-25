package identity

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type userResponse struct {
	User map[string]any `json:"user"`
}

func (h handler) getUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	user, err := h.service.GetUser(token, pathParam(r, "userID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_user", "Unable to get the user.")
		return
	}
	writeJSON(w, r, http.StatusOK, userResponse{User: h.userBody(r, user)})
}

func (h handler) createUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBodyPreservingNumbers(w, r, userCreateSchema)
	if !ok {
		return
	}
	user, err := h.service.CreateUser(token, body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:create_user", "Unable to create the user.")
		return
	}
	writeJSON(w, r, http.StatusCreated, userResponse{User: h.userWriteBody(r, user, body)})
}

func (h handler) updateUser(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBodyPreservingNumbers(w, r, userUpdateSchema)
	if !ok {
		return
	}
	user, err := h.service.UpdateUser(token, pathParam(r, "userID"), body)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:update_user", "Unable to update the user.")
		return
	}
	updated := h.userWriteBody(r, user, body)
	extra := map[string]any(user.Extra.Clone())
	if extra == nil {
		extra = map[string]any{}
	}
	updated["extra"] = extra
	writeJSON(w, r, http.StatusOK, userResponse{User: updated})
}

func (h handler) revokeUserTokens(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := h.service.RevokeUserTokens(token, pathParam(r, "userID")); err != nil {
		h.writeServiceError(w, r, err, "identity:revoke_tokens_for_user", "Unable to revoke the user's tokens.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var userListFilters = []string{
	"domain_id", "enabled", "idp_id", "name", "protocol_id", "unique_id", "password_expires_at",
}

type userList struct {
	Users     []map[string]any `json:"users"`
	Links     projectListLinks `json:"links"`
	Truncated *bool            `json:"truncated,omitempty"`
}

func (h handler) listUsers(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	query := queryPairsOf(orderedQuery(r.URL.RawQuery))
	if detail, valid := userListQuerySchema.validate(query.object()); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	request := appidentity.UserListRequest{PolicyFilters: map[string]string{}}
	for _, pair := range query.grouped() {
		if name, comparator, caseSensitive, found := listFilter(pair.key, userListFilters); found {
			request.Filters = append(request.Filters, appidentity.ListFilter{
				Name: name, Value: pair.value, Comparator: comparator, CaseSensitive: caseSensitive,
			})
		}
	}
	for _, name := range userListFilters {
		if value, found := query.first(name); found {
			request.PolicyFilters[name] = value
		}
	}
	request.Marker, _ = query.first("marker")
	if text, _ := query.first("limit"); text != "" {
		limit, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			h.writeError(w, r, http.StatusInternalServerError, unexpectedMessage)
			return
		}
		limit = min(limit, appidentity.MaxListLimit)
		request.Limit = &limit
	}
	page, err := h.service.ListUsers(token, request)
	var marker appidentity.MarkerNotFoundError
	if errors.As(err, &marker) {
		h.writeError(w, r, http.StatusNotFound, marker.Error())
		return
	}
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_users", "Unable to list users.")
		return
	}
	body := userList{Users: make([]map[string]any, 0, len(page.Users)), Links: projectListLinks{Self: h.requestURL(r)}}
	for _, user := range page.Users {
		body.Users = append(body.Users, h.userBody(r, user))
	}
	if page.Truncated {
		truncated := true
		body.Truncated = &truncated
		if len(page.Users) > 0 {
			next := h.endpointURL(r, identityPath+"/users") + "?" + query.with(
				"marker", page.Users[len(page.Users)-1].ID,
				"limit", strconv.Itoa(*page.Limit),
			)
			body.Links.Next = &next
		}
	}
	writeJSON(w, r, http.StatusOK, body)
}

func listFilter(key string, supported []string) (string, string, bool, bool) {
	for _, name := range supported {
		if key == name {
			return name, "equals", false, true
		}
	}
	for _, name := range supported {
		comparator, found := strings.CutPrefix(key, name+"__")
		if !found {
			continue
		}
		caseSensitive := true
		if rest, insensitive := strings.CutPrefix(comparator, "i"); insensitive {
			comparator, caseSensitive = rest, false
		}
		return name, comparator, caseSensitive, true
	}
	return "", "", false, false
}

type queryPair struct {
	key, value string
}

type queryPairs []queryPair

func queryPairsOf(pairs [][2]string) queryPairs {
	converted := make(queryPairs, 0, len(pairs))
	for _, pair := range pairs {
		converted = append(converted, queryPair{key: pair[0], value: pair[1]})
	}
	return converted
}

func (q queryPairs) first(key string) (string, bool) {
	for _, pair := range q {
		if pair.key == key {
			return pair.value, true
		}
	}
	return "", false
}

// grouped puts the values of a repeated key together at its first position, the
// order in which Werkzeug's MultiDict yields them.
//
// https://github.com/pallets/werkzeug/blob/48d43973bb934b4dd918a071f88c59deea84fdf0/src/werkzeug/datastructures/multi.py#L430-L443
func (q queryPairs) grouped() queryPairs {
	first := make(map[string]int, len(q))
	for i, pair := range q {
		if _, found := first[pair.key]; !found {
			first[pair.key] = i
		}
	}
	grouped := slices.Clone(q)
	slices.SortStableFunc(grouped, func(a, b queryPair) int { return first[a.key] - first[b.key] })
	return grouped
}

func (q queryPairs) object() *object {
	result := &object{values: map[string]any{}}
	for _, pair := range q {
		if _, found := result.values[pair.key]; !found {
			result.keys = append(result.keys, pair.key)
			result.values[pair.key] = pair.value
		}
	}
	return result
}

func (q queryPairs) with(replacements ...string) string {
	first := q.object()
	for i := 0; i+1 < len(replacements); i += 2 {
		if _, found := first.values[replacements[i]]; !found {
			first.keys = append(first.keys, replacements[i])
		}
		first.values[replacements[i]] = replacements[i+1]
	}
	encoded := make([]string, 0, len(first.keys))
	for _, key := range first.keys {
		encoded = append(encoded, url.QueryEscape(key)+"="+url.QueryEscape(first.values[key].(string)))
	}
	return strings.Join(encoded, "&")
}

func (h handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	if err := h.service.DeleteUser(authToken(r), pathParam(r, "userID")); err != nil {
		h.writeServiceError(w, r, err, "identity:delete_user", "Unable to delete the user.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) userBody(r *http.Request, user domainidentity.UserRecord) map[string]any {
	body := appidentity.UserTarget(user)
	if len(user.Federated) != 0 {
		identities := make([]userFederatedIdentityBody, 0, len(user.Federated))
		for _, identity := range user.Federated {
			protocols := make([]userFederatedProtocolBody, 0, len(identity.Protocols))
			for _, protocol := range identity.Protocols {
				protocols = append(protocols, userFederatedProtocolBody{
					ProtocolID: protocol.ProtocolID, UniqueID: protocol.UniqueID,
				})
			}
			identities = append(identities, userFederatedIdentityBody{
				IdentityProviderID: identity.IdentityProviderID, Protocols: protocols,
			})
		}
		body["federated"] = identities
	}
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/users/"+user.ID)}
	return body
}

type userFederatedIdentityBody struct {
	IdentityProviderID string                      `json:"idp_id"`
	Protocols          []userFederatedProtocolBody `json:"protocols"`
}

type userFederatedProtocolBody struct {
	ProtocolID string `json:"protocol_id"`
	UniqueID   string `json:"unique_id"`
}

func (h handler) userWriteBody(r *http.Request, user domainidentity.UserRecord, request map[string]any) map[string]any {
	body := h.userBody(r, user)
	// Successful writes with nonempty associations echo the validated request;
	// reads and empty/omitted updates reconstruct the canonical stored groups.
	if federated, ok := member(request, "user")["federated"].([]any); ok && len(federated) != 0 {
		body["federated"] = federated
	}
	return body
}

func (h handler) listUserGroups(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	groups, page, err := h.service.ListUserGroups(token, pathParam(r, "userID"), appidentity.GroupFilter{
		Names:   requestQuery(r)["name"],
		Inexact: appidentity.InexactListFilters(requestQuery(r), "name"),
	}, requestQuery(r).Get("limit"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_groups_for_user", "Unable to list groups.")
		return
	}
	h.writeGroupList(w, r, groups, page, map[string]any{"membership_expires_at": nil})
}
