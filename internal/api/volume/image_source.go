package volume

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func (h handler) describeDetailedVolume(r *http.Request, volume domain.Volume) volumeBody {
	body := h.describeVolume(r, volume)
	h.addVolumeAttributes(r, &body, volume)
	if h.allowed(r, credentialsOf(r).ProjectID, imageMetadataShowPolicy) {
		body.ImageMetadata = volume.ImageMetadata
	}
	return body
}

func (h handler) showVolumeImageMetadata(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeMetadataGetPolicy) {
		return
	}
	metadata, err := h.service.GetImageMetadata(projectID, volumeID)
	if errors.Is(err, app.ErrVolumeImageMetadataNotFound) {
		writeImageMetadataNotFound(w, volumeID)
		return
	}
	writeVolumeMetadata(w, volumeID, metadata, err)
}

func writeImageMetadataNotFound(w http.ResponseWriter, volumeID string) {
	writeFault(w, http.StatusNotFound, "itemNotFound",
		"Glance metadata for volume/snapshot "+volumeID+" cannot be found.")
}
