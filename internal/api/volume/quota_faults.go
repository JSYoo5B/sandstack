package volume

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

type quotaFault struct {
	Code       int    `json:"code"`
	Message    string `json:"message"`
	RetryAfter string `json:"retryAfter"`
}

func writeQuotaExceeded(w http.ResponseWriter, err error) bool {
	var exceeded app.QuotaExceededError
	if !errors.As(err, &exceeded) {
		return false
	}
	w.Header().Set("Retry-After", "0")
	writeJSON(w, http.StatusRequestEntityTooLarge, map[string]quotaFault{"overLimit": {
		Code: http.StatusRequestEntityTooLarge, Message: exceeded.Error(), RetryAfter: "0",
	}})
	return true
}
