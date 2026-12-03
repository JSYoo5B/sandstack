package server

import (
	"net/http"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

func NewWithVolumeMaxVersion(config Config, maxVersion apivolume.Version) (http.Handler, error) {
	return newSandbox(config, maxVersion)
}
