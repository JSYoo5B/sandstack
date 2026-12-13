package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const keyPairTimeFormat = "2006-01-02T15:04:05.000000"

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
	data, ok := readRequestBody(w, r, "key pair")
	if !ok {
		return
	}
	request, err := parseKeyPairRequest(data, scope.version)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	userID := scope.userID
	if request.userID != "" {
		userID = request.userID
	}
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:create", policy.Target{"user_id": userID}) {
		return
	}
	var pair domaincompute.KeyPair
	var privateKey string
	switch {
	case request.keyType == domaincompute.KeyPairTypeX509 && request.publicKey != nil:
		pair, err = h.keyPairs.ImportX509(userID, request.name, *request.publicKey)
	case request.keyType == domaincompute.KeyPairTypeX509:
		err = appcompute.ErrX509Generation
	case request.publicKey != nil:
		pair, err = h.keyPairs.Import(userID, request.name, *request.publicKey)
	default:
		pair, privateKey, err = h.keyPairs.Generate(userID, request.name)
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
		if values := r.URL.Query()["user_id"]; len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return scope.userID
}

func (h handler) listKeyPairs(w http.ResponseWriter, r *http.Request, scope requestScope) {
	type item struct {
		KeyPair any `json:"keypair"`
	}
	userID := keyPairUser(r, scope)
	if !h.authorize(w, scope, "os_compute_api:os-keypairs:index", policy.Target{"user_id": userID}) {
		return
	}
	pairs := h.keyPairs.List(userID)
	response := struct {
		KeyPairs []item `json:"keypairs"`
	}{KeyPairs: make([]item, len(pairs))}
	for i, pair := range pairs {
		response.KeyPairs[i] = item{KeyPair: versionedView(summarizeKeyPair(pair), keyPairTypeField(pair, scope.version))}
	}
	writeJSON(w, http.StatusOK, response)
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
	case errors.Is(err, appcompute.ErrInvalidPublicKey), errors.Is(err, appcompute.ErrInvalidCertificate),
		errors.Is(err, appcompute.ErrX509Generation):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the key pair request.")
	}
}
