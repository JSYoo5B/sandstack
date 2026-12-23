package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
)

const (
	importInfoPath      = Path + "/info/import"
	importMethodsHeader = "OpenStack-image-import-methods"
	maxImportBody       = 64 * 1024
)

type importMethodsBody struct {
	Description string   `json:"description"`
	Type        string   `json:"type"`
	Value       []string `json:"value"`
}

func (h handler) showImportInfo(w http.ResponseWriter, _ *http.Request, _ app.Caller) {
	writeJSON(w, http.StatusOK, struct {
		ImportMethods importMethodsBody `json:"import-methods"`
	}{ImportMethods: importMethods()})
}

func importMethods() importMethodsBody {
	return importMethodsBody{
		Description: "Import methods available.",
		Type:        "array",
		Value:       app.ImportMethods(),
	}
}

func (h handler) stageImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	if !acceptsImageData(w, r) {
		return
	}
	imageID := pathParam(r, "imageID")
	if err := h.service.CheckStage(caller, imageID); err != nil {
		writeImportError(w, r, imageID, err)
		return
	}
	if r.ContentLength > MaxUploadBytes {
		writeStageTooLarge(w, r)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxUploadBytes))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeStageTooLarge(w, r)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the staged image data.", http.StatusBadRequest)
		return
	}
	if err := h.service.Stage(caller, imageID, string(data)); err != nil {
		writeImportError(w, r, imageID, err)
		return
	}
	writeNoContent(w)
}

func writeStageTooLarge(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, "The incoming image is too large: The provided image is too large.", http.StatusRequestEntityTooLarge)
}

func (h handler) importImage(w http.ResponseWriter, r *http.Request, caller app.Caller) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	var sizeError *http.MaxBytesError
	if errors.As(err, &sizeError) {
		writeError(w, r, "The image import request is too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		writeError(w, r, "Unable to read the image import request.", http.StatusBadRequest)
		return
	}
	request, err := parseImportRequest(data)
	if errors.Is(err, errImageServer) {
		writeError(w, r, err.Error(), http.StatusInternalServerError)
		return
	}
	if err != nil {
		writeError(w, r, err.Error(), http.StatusBadRequest)
		return
	}
	imageID := pathParam(r, "imageID")
	if err := h.service.CheckImport(caller, imageID); err != nil {
		writeImportError(w, r, imageID, err)
		return
	}
	if !request.allStoresMustSucceed {
		writeError(w, r, "All_stores_must_succeed can only be set with enabled_backends "+request.uri, http.StatusBadRequest)
		return
	}
	task := app.ImportCaller{
		UserID:    caller.UserID,
		RequestID: w.Header().Get("X-Openstack-Request-Id"),
		Request:   request.body,
	}
	if err := h.service.Import(caller, imageID, task); err != nil {
		writeImportError(w, r, imageID, err)
		return
	}
	w.Header().Set("Content-Type", noContentType)
	w.WriteHeader(http.StatusAccepted)
}

type importRequest struct {
	body                 map[string]any
	uri                  string
	allStoresMustSucceed bool
}

func parseImportRequest(data []byte) (importRequest, error) {
	if len(data) == 0 {
		return importRequest{}, errors.New("Body expected in request.")
	}
	var body any
	if err := json.Unmarshal(data, &body); err != nil {
		return importRequest{}, errors.New("Malformed JSON in request body.")
	}
	fields, ok := body.(map[string]any)
	if !ok {
		if _, list := body.([]any); !list {
			return importRequest{}, errors.New("Unexpected body type. Expected list/dict.")
		}
		return importRequest{}, errImageServer
	}
	rawMethod, ok := fields["method"]
	if !ok {
		return importRequest{}, errors.New("Import request requires a 'method' field.")
	}
	method, ok := rawMethod.(map[string]any)
	if !ok {
		return importRequest{}, errImageServer
	}
	name, ok := method["name"]
	if !ok {
		return importRequest{}, errors.New("Import request requires a 'name' field.")
	}
	nameText, _ := name.(string)
	if !slices.Contains(app.ImportMethods(), nameText) {
		return importRequest{}, fmt.Errorf("Unknown import method name '%s'.", pythonString(name))
	}
	request := importRequest{body: fields, uri: "None", allStoresMustSucceed: true}
	if value, ok := fields["all_stores_must_succeed"]; ok {
		flag, isBool := value.(bool)
		if !isBool {
			return importRequest{}, errors.New("'all_stores_must_succeed' must be boolean value only")
		}
		request.allStoresMustSucceed = flag
	}
	if value, ok := fields["all_stores"]; ok {
		if _, isBool := value.(bool); !isBool {
			return importRequest{}, errors.New("'all_stores' must be boolean value only")
		}
	}
	if uri, ok := method["uri"]; ok {
		request.uri = pythonString(uri)
	}
	return request, nil
}

func pythonString(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case string:
		return value
	case bool:
		if value {
			return "True"
		}
		return "False"
	default:
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
}

func writeImportError(w http.ResponseWriter, r *http.Request, imageID string, err error) {
	var transition *app.StatusTransitionError
	switch {
	case writePolicyError(w, r, err):
	case errors.Is(err, app.ErrImageNotFound):
		writeError(w, r, "No image found with ID "+imageID, http.StatusNotFound)
	case errors.As(err, &transition):
		writeError(w, r, transition.Error(), http.StatusConflict)
	case errors.Is(err, app.ErrImportActive):
		writeError(w, r, "Image with status active cannot be target for import", http.StatusConflict)
	case errors.Is(err, app.ErrImportNotStaged):
		writeError(w, r, "Image needs to be staged before 'glance-direct' method can be used", http.StatusConflict)
	case errors.Is(err, app.ErrImportContainerFormat):
		writeError(w, r, "'container_format' needs to be set before import", http.StatusConflict)
	case errors.Is(err, app.ErrImportDiskFormat):
		writeError(w, r, "'disk_format' needs to be set before import", http.StatusConflict)
	default:
		writeError(w, r, "Unable to import the image.", http.StatusInternalServerError)
	}
}
