package image

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	imageTimeLayout = "2006-01-02T15:04:05Z"
)

var (
	imageVisibilities = map[string]bool{
		domain.VisibilityCommunity: true,
		domain.VisibilityPublic:    true,
		domain.VisibilityPrivate:   true,
		domain.VisibilityShared:    true,
	}
)

type imageBody struct {
	ID              string            `json:"id"`
	Name            *string           `json:"name"`
	Owner           *string           `json:"owner"`
	Status          string            `json:"status"`
	Visibility      string            `json:"visibility"`
	CreatedAt       string            `json:"created_at"`
	UpdatedAt       string            `json:"updated_at"`
	ContainerFormat *string           `json:"container_format"`
	DiskFormat      *string           `json:"disk_format"`
	MinDisk         int               `json:"min_disk"`
	MinRAM          int               `json:"min_ram"`
	Protected       bool              `json:"protected"`
	Hidden          bool              `json:"os_hidden"`
	Tags            []string          `json:"tags"`
	Checksum        *string           `json:"checksum"`
	HashAlgo        *string           `json:"os_hash_algo"`
	HashValue       *string           `json:"os_hash_value"`
	Size            *int64            `json:"size"`
	VirtualSize     *int64            `json:"virtual_size"`
	Self            string            `json:"self"`
	File            string            `json:"file"`
	Schema          string            `json:"schema"`
	Properties      map[string]string `json:"-"`
	NullProperties  map[string]bool   `json:"-"`
}

type imageCoreBody imageBody

func (b imageBody) MarshalJSON() ([]byte, error) {
	core, err := json.Marshal(imageCoreBody(b))
	if err != nil || len(b.Properties) == 0 {
		return core, err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(core, &fields); err != nil {
		return nil, err
	}
	for key, value := range b.Properties {
		if _, exists := fields[key]; exists {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if b.NullProperties[key] {
			encoded = json.RawMessage("null")
		}
		fields[key] = encoded
	}
	return json.Marshal(fields)
}

func describeImage(image domain.Image) imageBody {
	self := apiLink(Path + "/images/" + url.PathEscape(image.ID))
	body := imageBody{
		ID:              image.ID,
		Status:          image.Status(),
		Visibility:      image.Visibility,
		CreatedAt:       formatImageTime(image.CreatedAt),
		UpdatedAt:       formatImageTime(image.UpdatedAt),
		ContainerFormat: optionalImageFormat(image.ContainerFormat),
		DiskFormat:      optionalImageFormat(image.DiskFormat),
		MinDisk:         image.MinDiskGiB,
		MinRAM:          image.MinRAMMiB,
		Protected:       image.Protected,
		Hidden:          image.Hidden,
		Tags:            append([]string{}, image.Tags...),
		Self:            self,
		File:            self + "/file",
		Schema:          apiLink(imageSchemaPath),
		Properties:      image.Properties,
		NullProperties:  image.NullProperties,
	}
	if !image.NameNull {
		body.Name = &image.Name
	}
	if image.ProjectID != "" {
		body.Owner = &image.ProjectID
	}
	if image.Checksum != "" {
		body.Checksum = &image.Checksum
	}
	if image.HasKnownSize() {
		body.Size = &image.Size
	}
	if image.VirtualSize != 0 {
		body.VirtualSize = &image.VirtualSize
	}
	if image.HashAlgo != "" {
		body.HashAlgo = &image.HashAlgo
		body.HashValue = &image.HashValue
	}
	return body
}

func formatImageTime(value time.Time) string {
	return value.UTC().Format(imageTimeLayout)
}

func optionalImageFormat(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (h handler) showImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	imageID := pathParam(r, "imageID")
	image, err := h.service.GetDetail(caller, imageID)
	if writePolicyError(w, r, err) {
		return
	}
	if errors.Is(err, app.ErrDetailUnavailable) {
		writeError(w, r, "Image metadata is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	}
	if errors.Is(err, app.ErrImageNotFound) {
		writeError(w, r, "No image found with ID "+imageID, http.StatusNotFound)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read image.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, describeImage(image))
}
