package compute

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	keyPairTimeFormat         = "2006-01-02T15:04:05.000000"
	keyPairPagingMicroversion = 35
)

type keyPairSummary struct {
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	PublicKey   string `json:"public_key"`
}

type createdKeyPair struct {
	keyPairSummary
	UserID     string `json:"user_id"`
	PrivateKey string `json:"private_key,omitempty"`
}

type keyPairDetail struct {
	keyPairSummary
	UserID    string  `json:"user_id"`
	ID        int     `json:"id"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
	Deleted   bool    `json:"deleted"`
	DeletedAt *string `json:"deleted_at"`
}

func summarizeKeyPair(pair domaincompute.KeyPair) keyPairSummary {
	return keyPairSummary{Fingerprint: pair.Fingerprint, Name: pair.Name, PublicKey: pair.PublicKey}
}

func (h handler) createKeyPair(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "key pair")
	if !ok || !validateNovaBody(w, body, createKeyPairSchema(scope.version)) {
		return
	}
	request := keyPairRequestOf(body)

	userID := scope.userID
	if request.userID != "" {
		userID = request.userID
	}
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:create", policy.Target{"user_id": userID}) {
		return
	}
	if scope.projectID == "" {
		writeFault(w, http.StatusForbidden, "forbidden", "Forbidden")
		return
	}
	var pair domaincompute.KeyPair
	var privateKey string
	var err error
	quota := h.service.KeyPairQuota(scope.projectID, scope.userID)
	switch {
	case request.keyType == domaincompute.KeyPairTypeX509 && request.publicKey != nil:
		pair, err = h.keyPairs.ImportX509(userID, request.name, *request.publicKey, quota)
	case request.keyType == domaincompute.KeyPairTypeX509:
		pair, privateKey, err = h.keyPairs.GenerateX509(userID, request.name, quota)
	case request.publicKey != nil:
		pair, err = h.keyPairs.Import(userID, request.name, *request.publicKey, quota)
	default:
		pair, privateKey, err = h.keyPairs.Generate(userID, request.name, quota)
	}
	if err != nil {
		writeKeyPairError(w, userID, request.name, err)
		return
	}
	status := http.StatusOK
	if scope.version.atLeast(2) {
		status = http.StatusCreated
	}
	created := createdKeyPair{keyPairSummary: summarizeKeyPair(pair), UserID: pair.UserID, PrivateKey: privateKey}
	writeJSON(w, status, struct {
		KeyPair any `json:"keypair"`
	}{KeyPair: versionedView(created, keyPairTypeField(pair, scope.version))})
}

func keyPairTypeField(pair domaincompute.KeyPair, version microversion) []viewField {
	if !version.atLeast(2) {
		return nil
	}
	keyType := pair.Type
	if keyType == "" {
		keyType = domaincompute.KeyPairTypeSSH
	}
	return []viewField{{key: "type", value: keyType}}
}

func keyPairUser(r *http.Request, scope requestScope) string {
	if scope.version.atLeast(10) {
		if values := webob.Query(r.URL.RawQuery)["user_id"]; len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return scope.userID
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L177-L224
func (h handler) listKeyPairs(w http.ResponseWriter, r *http.Request, scope requestScope) {
	type item struct {
		KeyPair any `json:"keypair"`
	}
	paged := scope.version.atLeast(keyPairPagingMicroversion)
	var page limitMarkerPage
	if paged {
		var fault string
		if page, fault = parseLimitMarkerPage(webob.Query(r.URL.RawQuery)); fault != "" {
			writeFault(w, http.StatusBadRequest, "badRequest", fault)
			return
		}
	}
	userID := keyPairUser(r, scope)
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:index", policy.Target{"user_id": userID}) {
		return
	}
	pairs := h.keyPairs.List(userID)
	if paged {
		var err error
		if pairs, err = h.keyPairs.ListPage(userID, page.marker, page.limit); err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", "Marker "+*page.marker+" could not be found.")
			return
		}
	}
	response := struct {
		KeyPairs []item         `json:"keypairs"`
		Links    []resourceLink `json:"keypairs_links,omitempty"`
	}{KeyPairs: make([]item, len(pairs))}
	for i, pair := range pairs {
		response.KeyPairs[i] = item{KeyPair: versionedView(summarizeKeyPair(pair), keyPairTypeField(pair, scope.version))}
	}
	if paged && page.limit > 0 && len(pairs) == page.limit {
		response.Links = h.keyPairListLinks(r, scope.pathProject, pairs[len(pairs)-1].Name)
	}
	writeJSON(w, http.StatusOK, response)
}

type limitMarkerPage struct {
	marker *string
	limit  int
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L229-L234
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L234-L241
func parseLimitMarkerPage(query url.Values) (limitMarkerPage, string) {
	page := limitMarkerPage{limit: maxServerListLimit}
	if fault := nonNegativeQueryFault(query, "limit"); fault != "" {
		return limitMarkerPage{}, fault
	}
	if values := query["limit"]; len(values) > 0 {
		page.limit, _ = parseServerListLimit(values[len(values)-1])
	}
	if values := query["marker"]; len(values) > 0 {
		page.marker = &values[len(values)-1]
	}
	return page, ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L229-L234
func nonNegativeQueryFault(query url.Values, name string) string {
	for _, value := range query[name] {
		if value == "" {
			return "Invalid input for query parameters " + name + ". Value: . '' should be non-empty"
		}
		if strings.Trim(value, "0123456789") != "" {
			return fmt.Sprintf("Invalid input for query parameters %s. Value: %s. %s does not match '^[0-9]*$'",
				name, value, pythonRepr(value))
		}
	}
	return ""
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L388-L396
func (h handler) keyPairListLinks(r *http.Request, pathProject, marker string) []resourceLink {
	query := nextLinkQuery(webob.Query(r.URL.RawQuery), marker, "user_id", "limit")
	href := h.endpointURL(r, Path+computeProjectPath(pathProject)+"/os-keypairs") + "?" + query.Encode()
	return []resourceLink{{Rel: "next", Href: href}}
}

func (h handler) showKeyPair(w http.ResponseWriter, r *http.Request, scope requestScope) {
	userID := keyPairUser(r, scope)
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:show", policy.Target{"user_id": userID}) {
		return
	}
	pair, err := h.keyPairs.Get(userID, pathParam(r, "keyPairName"))
	if err != nil {
		writeKeyPairError(w, userID, pathParam(r, "keyPairName"), err)
		return
	}
	detail := keyPairDetail{
		keyPairSummary: summarizeKeyPair(pair),
		UserID:         pair.UserID,
		ID:             pair.ID,
		CreatedAt:      pair.CreatedAt.UTC().Format(keyPairTimeFormat),
	}
	writeJSON(w, http.StatusOK, struct {
		KeyPair any `json:"keypair"`
	}{KeyPair: versionedView(detail, keyPairTypeField(pair, scope.version))})
}

func (h handler) deleteKeyPair(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if refuseUndecodableQuery(w, r) {
		return
	}
	userID := keyPairUser(r, scope)
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:delete", policy.Target{"user_id": userID}) {
		return
	}
	if err := h.keyPairs.Delete(userID, pathParam(r, "keyPairName")); err != nil {
		writeKeyPairError(w, userID, pathParam(r, "keyPairName"), err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if scope.version.atLeast(2) {
		writeEmpty(w, http.StatusNoContent)
		return
	}
	writeEmpty(w, http.StatusAccepted)
}

func writeKeyPairError(w http.ResponseWriter, userID, name string, err error) {
	switch {
	case errors.Is(err, appcompute.ErrKeyPairNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Keypair "+name+" not found for user "+userID)
	case errors.Is(err, appcompute.ErrKeyPairExists):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Key pair '"+name+"' already exists.")
	case errors.Is(err, appcompute.ErrKeyPairQuota):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appcompute.ErrInvalidPublicKey), errors.Is(err, appcompute.ErrInvalidCertificate):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the key pair request.")
	}
}
