package compute

import (
	"errors"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

var consoleControlChars = regexp.MustCompile("[\x00-\x08\x0B-\x1F]")

func (h handler) showConsoleOutput(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, consoleOutputSchema())
	if !ok {
		return
	}
	var length *int64
	if value, ok := body.fields["os-getConsoleOutput"].field("length"); ok {
		length = consoleLength(value)
	}

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-console-output")
	if !allowed {
		return
	}
	output, err := h.service.ConsoleOutput(scope.projectID, pathParam(r, "serverID"), length)
	var notReady *appcompute.NotReadyError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &notReady):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the console output.")
	default:
		writeJSON(w, http.StatusOK, struct {
			Output string `json:"output"`
		}{Output: consoleControlChars.ReplaceAllString(output, "")})
	}
}

func consoleLength(value pyValue) *int64 {
	if value.kind == pyNull {
		return nil
	}
	length := int64(math.MaxInt64)
	if integer, ok := new(big.Int).SetString(strings.TrimSpace(value.text), 10); ok {
		if integer.IsInt64() {
			length = integer.Int64()
		}
	} else if value.number < math.MaxInt64 {
		length = int64(value.number)
	}
	return &length
}
