package image

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const (
	fixtureContainerFormat = domain.ContainerFormatBare
	fixtureDiskFormat      = domain.DiskFormatQCOW2
)

var (
	imageVisibilities = map[string]bool{
		domain.VisibilityCommunity: true,
		domain.VisibilityPublic:    true,
		domain.VisibilityPrivate:   true,
		domain.VisibilityShared:    true,
	}
	errImageVisibility = errors.New("the image visibility must be community, public, private, or shared")
)

type imageBody struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Owner           string            `json:"owner"`
	Status          string            `json:"status"`
	Visibility      string            `json:"visibility"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
	ContainerFormat *string           `json:"container_format"`
	DiskFormat      *string           `json:"disk_format"`
	MinDisk         int               `json:"min_disk"`
	MinRAM          int               `json:"min_ram"`
	Protected       bool              `json:"protected"`
	Hidden          bool              `json:"os_hidden"`
	Tags            []string          `json:"tags"`
	Checksum        *string           `json:"checksum"`
	HashAlgo        *string           `json:"os_hash_algo,omitempty"`
	HashValue       *string           `json:"os_hash_value,omitempty"`
	Size            *int64            `json:"size"`
	VirtualSize     *int64            `json:"virtual_size"`
	Self            string            `json:"self"`
	File            string            `json:"file"`
	Schema          string            `json:"schema"`
	Properties      map[string]string `json:"-"`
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
		fields[key] = encoded
	}
	return json.Marshal(fields)
}

func describeImage(image domain.Image) imageBody {
	self := Path + "/images/" + url.PathEscape(image.ID)
	body := imageBody{
		ID:              image.ID,
		Name:            image.Name,
		Owner:           image.ProjectID,
		Status:          image.Status(),
		Visibility:      image.Visibility,
		CreatedAt:       image.CreatedAt,
		UpdatedAt:       image.UpdatedAt,
		ContainerFormat: optionalImageFormat(image.ContainerFormat),
		DiskFormat:      optionalImageFormat(image.DiskFormat),
		MinDisk:         image.MinDiskGiB,
		MinRAM:          image.MinRAMMiB,
		Protected:       image.Protected,
		Hidden:          image.Hidden,
		Tags:            append([]string{}, image.Tags...),
		Self:            self,
		File:            self + "/file",
		Schema:          imageSchemaPath,
		Properties:      image.Properties,
	}
	if image.Checksum != "" {
		body.Checksum = &image.Checksum
		body.Size = &image.Size
	}
	if image.Staged {
		body.Size = &image.Size
	}
	if image.HashAlgo != "" {
		body.HashAlgo = &image.HashAlgo
		body.HashValue = &image.HashValue
	}
	return body
}

func optionalImageFormat(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (h handler) showImage(w http.ResponseWriter, r *http.Request, projectID string) {
	image, err := h.service.GetDetail(projectID, chi.URLParam(r, "imageID"))
	if errors.Is(err, app.ErrDetailUnavailable) {
		http.Error(w, "Image metadata is temporarily unavailable.", http.StatusServiceUnavailable)
		return
	}
	if errors.Is(err, app.ErrImageNotFound) {
		http.Error(w, "Image not found.", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Unable to read image.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, describeImage(image))
}
