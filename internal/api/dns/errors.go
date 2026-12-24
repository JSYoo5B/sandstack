package dns

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/dns"
)

const requestIDHeader = "X-Openstack-Request-Id"

// errorBody is what Designate's fault wrapper writes.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/api/middleware.py
type errorBody struct {
	Code      int           `json:"code"`
	Type      string        `json:"type"`
	Message   string        `json:"message,omitempty"`
	Errors    []errorDetail `json:"errors,omitempty"`
	RequestID string        `json:"request_id"`
}

type errorDetail struct {
	Path           []any  `json:"path"`
	Message        string `json:"message"`
	Validator      string `json:"validator"`
	ValidatorValue any    `json:"validator_value"`
}

func statusOf(kind app.Kind) int {
	switch kind {
	case app.KindUnknown:
		return http.StatusInternalServerError
	case app.KindMissingProjectID:
		return http.StatusUnauthorized
	case app.KindForbidden, app.KindIllegalChild, app.KindIllegalParent, app.KindInvalidKey,
		app.KindInvalidTokenScope, app.KindNoEndpoint:
		return http.StatusForbidden
	case app.KindBlacklistNotFound, app.KindExportNotFound, app.KindImportNotFound, app.KindNotFound,
		app.KindPoolNotFound, app.KindRecordSetNotFound,
		app.KindShareNotFound, app.KindTLDNotFound, app.KindTransferAcceptNotFound,
		app.KindTransferRequestNotFound, app.KindTSIGKeyNotFound, app.KindZoneNotFound:
		return http.StatusNotFound
	case "method_not_allowed":
		return http.StatusMethodNotAllowed
	case app.KindDuplicateBlacklist, app.KindDuplicateRecordSet, app.KindDuplicateShare, app.KindDuplicateTLD,
		app.KindDuplicateTransferRequest, app.KindDuplicateTSIGKey, app.KindDuplicateZone:
		return http.StatusConflict
	case app.KindOverQuota:
		return http.StatusRequestEntityTooLarge
	case "unsupported_content_type":
		return http.StatusUnsupportedMediaType
	default:
		return http.StatusBadRequest
	}
}

func writeError(w http.ResponseWriter, requestID string, err error) {
	refusal := &app.Error{Kind: app.KindUnknown}
	errors.As(err, &refusal)
	body := errorBody{
		Code: statusOf(refusal.Kind), Type: string(refusal.Kind), Message: refusal.Message, RequestID: requestID,
	}
	for _, detail := range refusal.Details {
		body.Errors = append(body.Errors, detailView(detail))
	}
	writeJSON(w, body.Code, body)
}

func detailView(detail app.Detail) errorDetail {
	return errorDetail{
		Path: detail.Path, Message: detail.Message,
		Validator: detail.Validator, ValidatorValue: detail.ValidatorValue,
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(body)
}

// Unrouted answers an unknown path below the version root.
func Unrouted(newRequestID func() string) http.Handler {
	return refusal(newRequestID, &app.Error{Kind: app.KindNotFound, Message: "resource not found"})
}

// RefuseMethod answers a known path with an unsupported method.
func RefuseMethod(newRequestID func() string) http.Handler {
	return refusal(newRequestID, &app.Error{Kind: "method_not_allowed"})
}

func refusal(newRequestID func() string, err error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestID := newRequestID()
		w.Header().Set(requestIDHeader, requestID)
		writeError(w, requestID, err)
	})
}
