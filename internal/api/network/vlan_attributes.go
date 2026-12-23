package network

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const (
	vlanTransparentField = "vlan_transparent"
	qinqField            = "qinq"
)

func parseCreateBoolean(fields map[string]json.RawMessage, field string) (bool, error) {
	value, found := fields[field]
	if !found {
		return false, nil
	}
	enabled, err := parseBooleanAttribute(value)
	if err != nil {
		return false, err
	}
	return *enabled, nil
}

func writeVLANAttributeError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, app.ErrVLANTransparentWithQinQ):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad network request: "+
			"Attributes 'vlan_transparent' and 'qinq' can not be set to True for the same network..")
	case errors.Is(err, app.ErrVLANTransparencyUnsupported):
		writeError(w, http.StatusBadRequest, "VlanTransparencyDriverError", "Backend does not support VLAN Transparency.")
	case errors.Is(err, app.ErrVLANQinQUnsupported):
		writeError(w, http.StatusBadRequest, "VlanQinqDriverError", "Backend does not support VLAN QinQ.")
	default:
		return false
	}
	return true
}
