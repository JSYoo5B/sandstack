package volume

import (
	"errors"
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

type quotaFault struct {
	Code       int    `json:"code"`
	Message    string `json:"message"`
	RetryAfter string `json:"retryAfter"`
}

func writeQuotaFault(w http.ResponseWriter, err error, explainedKinds ...string) bool {
	var exceeded app.QuotaExceededError
	if !errors.As(err, &exceeded) {
		return false
	}
	message := exceeded.Error()
	if slices.Contains(explainedKinds, exceeded.Kind) {
		message = exceeded.Message
	}
	w.Header().Set("Retry-After", "0")
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]quotaFault{"overLimit": {
		Code: http.StatusRequestEntityTooLarge, Message: message, RetryAfter: "0",
	}})
	return true
}
