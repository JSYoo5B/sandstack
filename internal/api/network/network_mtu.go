package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const mtuField = "mtu"

func parseMTU(raw json.RawMessage) (int, error) {
	value, ok := pythonInteger(raw)
	if !ok {
		return 0, invalidResourceInput("'%s' is not an integer", pythonText(raw))
	}
	if value < 0 {
		return 0, invalidAttribute(mtuField, fmt.Sprintf("'%d' should be non-negative", value))
	}
	return value, nil
}

func writeMTUError(w http.ResponseWriter, err error) bool {
	var tooBig *app.MTUTooBigError
	var conflict *app.MTUSubnetConflictError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+tooBig.Error()+".")
	case errors.As(err, &conflict):
		writeError(w, http.StatusConflict, "NetworkMTUSubnetConflict", conflict.Error())
	default:
		return false
	}
	return true
}
