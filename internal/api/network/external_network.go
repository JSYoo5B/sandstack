package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const externalField = "router:external"

func parseExternal(fields map[string]json.RawMessage) (*bool, error) {
	var external *bool
	if err := (resourceAttributes{resource: "network", fields: fields}).boolean(externalField, &external); err != nil {
		return nil, err
	}
	return external, nil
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
