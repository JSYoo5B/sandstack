package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const (
	externalField  = "router:external"
	isDefaultField = "is_default"
)

func parseExternal(fields map[string]json.RawMessage) (*bool, error) {
	var external *bool
	if err := (resourceAttributes{resource: "network", fields: fields}).boolean(externalField, &external); err != nil {
		return nil, err
	}
	return external, nil
}

func parseIsDefault(fields map[string]json.RawMessage) (*bool, error) {
	var isDefault *bool
	if err := (resourceAttributes{resource: "network", fields: fields}).boolean(isDefaultField, &isDefault); err != nil {
		return nil, err
	}
	return isDefault, nil
}

func writeDefaultExternalNetworkError(w http.ResponseWriter, err error) bool {
	var exists *app.DefaultExternalNetworkExistsError
	if !errors.As(err, &exists) {
		return false
	}
	writeError(w, http.StatusConflict, "DefaultExternalNetworkExists", exists.Error())
	return true
}

func writeExternalNetworkError(w http.ResponseWriter, err error) bool {
	var inUse *app.ExternalNetworkInUseError
	if !errors.As(err, &inUse) {
		return false
	}
	writeError(w, http.StatusConflict, "ExternalNetworkInUse", fmt.Sprintf(
		"External network %s cannot be updated to be made non-external, since it has existing gateway ports.",
		inUse.NetworkID))
	return true
}
