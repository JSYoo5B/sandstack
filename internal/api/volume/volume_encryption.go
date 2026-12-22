package volume

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	volumeEncryptionPath   = volumePath + "/encryption"
	volumeEncryptionPolicy = "volume_extension:volume_encryption_metadata"
)

func (h handler) registerVolumeEncryptionRoutes(router chi.Router) {
	router.Get(volumeEncryptionPath, h.withProject(h.asVolumeOwner(h.showVolumeEncryption)))
	router.Get(volumeEncryptionPath+"/{key}", h.withProject(h.asVolumeOwner(h.showVolumeEncryptionItem)))
}

func (h handler) volumeEncryption(w http.ResponseWriter, r *http.Request, projectID string) (map[string]any, bool) {
	volumeID := pathParam(r, "volumeID")
	encryption, err := h.service.VolumeEncryption(projectID, volumeID)
	if errors.Is(err, app.ErrVolumeNotFound) {
		writeVolumeNotFound(w, volumeID)
		return nil, false
	}
	if !h.authorize(w, r, encryption.ProjectID, volumeEncryptionPolicy) {
		return nil, false
	}
	values := map[string]any{"encryption_key_id": nil}
	if encryption.KeyID != "" {
		values["encryption_key_id"] = encryption.KeyID
	}
	if specs := encryption.Type; specs != nil {
		values["control_location"] = specs.ControlLocation
		values["provider"] = specs.Provider
		values["cipher"], values["key_size"] = nil, nil
		if specs.Cipher != nil {
			values["cipher"] = *specs.Cipher
		}
		if specs.KeySize != nil {
			values["key_size"] = *specs.KeySize
		}
	}
	return values, true
}

func (h handler) showVolumeEncryption(w http.ResponseWriter, r *http.Request, projectID string) {
	if values, ok := h.volumeEncryption(w, r, projectID); ok {
		writeJSON(w, http.StatusOK, values)
	}
}

// Cinder returns the bare value as the response, which fails for an integer.
func (h handler) showVolumeEncryptionItem(w http.ResponseWriter, r *http.Request, projectID string) {
	values, ok := h.volumeEncryption(w, r, projectID)
	if !ok {
		return
	}
	value, present := values[pathParam(r, "key")]
	switch text, isText := value.(string); {
	case present && value == nil:
		writeEmptyJSON(w, http.StatusOK)
	case isText:
		writeEmptyBody(w, http.StatusOK)
		_, _ = w.Write([]byte(text))
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}
