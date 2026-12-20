package volume

import (
	"errors"
	"net/http"
	"strconv"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func (h handler) describeDetailedVolume(r *http.Request, volume domain.Volume) volumeBody {
	body := h.describeVolume(r, volume)
	h.addVolumeAttributes(r, &body, volume)
	if volume.ImageMetadataReady {
		body.ImageMetadata = describeVolumeImageMetadata(volume.ImageSource)
	}
	return body
}

func (h handler) showVolumeImageMetadata(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeMetadataGetPolicy) {
		return
	}
	source, err := h.service.GetPublishedImageSource(projectID, volumeID)
	if errors.Is(err, app.ErrVolumeImageMetadataNotFound) {
		writeFault(w, http.StatusNotFound, "itemNotFound", err.Error())
		return
	}
	writeVolumeMetadata(w, volumeID, describeVolumeImageMetadata(source), err)
}

func describeVolumeImageMetadata(source domain.ImageSource) map[string]string {
	if source.ID == "" {
		return map[string]string{}
	}
	metadata := map[string]string{
		"image_id": source.ID,
		"size":     strconv.FormatInt(source.Size, 10),
		"min_disk": strconv.Itoa(source.MinDiskGiB),
		"min_ram":  strconv.Itoa(source.MinRAMMiB),
	}
	for key, value := range map[string]string{
		"image_name":       source.Name,
		"container_format": source.ContainerFormat,
		"disk_format":      source.DiskFormat,
		"checksum":         source.Checksum,
	} {
		if value != "" {
			metadata[key] = value
		}
	}
	return metadata
}
