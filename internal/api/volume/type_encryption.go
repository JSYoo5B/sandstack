package volume

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

const (
	typeEncryptionPath         = typePath + "/encryption"
	typeEncryptionItemPath     = typeEncryptionPath + "/{key}"
	typeEncryptionGetPolicy    = "volume_extension:volume_type_encryption:get"
	typeEncryptionCreatePolicy = "volume_extension:volume_type_encryption:create"
	typeEncryptionUpdatePolicy = "volume_extension:volume_type_encryption:update"
	typeEncryptionDeletePolicy = "volume_extension:volume_type_encryption:delete"
)

var (
	typeEncryptionColumns = []string{"encryption_id", "volume_type_id", "cipher", "key_size", "provider",
		"control_location", "created_at", "updated_at", "deleted_at", "deleted"}

	typeEncryptionKeySizeSchema = schemaOf(typeIs("string", "integer", "null"),
		forNumbers(numberAtLeast(0)), forNumbers(numberAtMost(math.MaxInt32)), formatIs("key_size", checkKeySizeFormat))
	typeEncryptionProperties = properties(
		property("key_size", typeEncryptionKeySizeSchema),
		property("provider", schemaOf(typeIs("string"), minLength(0), maxLength(maxVolumeTextLength))),
		property("control_location", schemaOf(stringEnum("front-end", "back-end"))),
		property("cipher", optionalTextSchema),
	)
	typeEncryptionCreateSchema = actionSchema("encryption", schemaOf(
		typeIs("object"), typeEncryptionProperties, required("provider", "control_location")))
	typeEncryptionUpdateSchema = actionSchema("encryption", schemaOf(typeIs("object"), typeEncryptionProperties))
)

type typeEncryptionBody struct {
	EncryptionID    string  `json:"encryption_id"`
	VolumeTypeID    string  `json:"volume_type_id"`
	Cipher          *string `json:"cipher"`
	KeySize         *int    `json:"key_size"`
	Provider        string  `json:"provider"`
	ControlLocation string  `json:"control_location"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       *string `json:"updated_at"`
	DeletedAt       *string `json:"deleted_at"`
	Deleted         bool    `json:"deleted"`
}

func (h handler) registerTypeEncryptionRoutes(router chi.Router) {
	router.Get(typeEncryptionPath, h.withProject(h.listTypeEncryption))
	router.Post(typeEncryptionPath, h.withProject(h.createTypeEncryption))
	router.Get(typeEncryptionItemPath, h.withProject(h.showTypeEncryptionItem))
	router.Put(typeEncryptionItemPath, h.withProject(h.updateTypeEncryption))
	router.Delete(typeEncryptionItemPath, h.withProject(h.deleteTypeEncryption))
}

func (h handler) listTypeEncryption(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, typeEncryptionGetPolicy) {
		return
	}
	typeID := pathParam(r, "typeID")
	encryption, ok, err := h.service.TypeEncryption(typeID)
	switch {
	case err != nil:
		writeTypeEncryptionError(w, typeID, "read", err)
	case !ok:
		writeJSON(w, http.StatusOK, struct{}{})
	default:
		writeJSON(w, http.StatusOK, describeTypeEncryption(encryption))
	}
}

func (h handler) showTypeEncryptionItem(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, typeEncryptionGetPolicy) {
		return
	}
	typeID, key := pathParam(r, "typeID"), pathParam(r, "key")
	encryption, ok, err := h.service.TypeEncryption(typeID)
	if err == nil && (!ok || !slices.Contains(typeEncryptionColumns, key)) {
		err = app.ErrTypeEncryptionNotFound
	}
	if err != nil {
		writeTypeEncryptionError(w, typeID, "read", err)
		return
	}
	data, _ := json.Marshal(describeTypeEncryption(encryption))
	var columns map[string]json.RawMessage
	_ = json.Unmarshal(data, &columns)
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{key: columns[key]})
}

func (h handler) createTypeEncryption(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, typeEncryptionCreateSchema)
	if !ok || !h.authorize(w, r, projectID, typeEncryptionCreatePolicy) {
		return
	}
	fields := body.fields["encryption"]
	typeID := pathParam(r, "typeID")
	encryption, err := h.service.CreateTypeEncryption(typeID, typeEncryptionChange(fields))
	if err != nil {
		writeTypeEncryptionError(w, typeID, "create", err)
		return
	}
	response := echoTypeEncryption(fields)
	response["volume_type_id"], _ = json.Marshal(encryption.VolumeTypeID)
	response["encryption_id"], _ = json.Marshal(encryption.ID)
	writeJSON(w, http.StatusOK, map[string]any{"encryption": response})
}

func (h handler) updateTypeEncryption(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readValidBody(w, r, typeEncryptionUpdateSchema)
	if !ok || !h.authorize(w, r, projectID, typeEncryptionUpdatePolicy) {
		return
	}
	fields := body.fields["encryption"]
	typeID := pathParam(r, "typeID")
	var err error
	if slices.ContainsFunc(fields.keys, func(key string) bool { return !slices.Contains(typeEncryptionColumns, key) }) {
		if err = h.service.CheckTypeEncryptionChangeable(typeID); err == nil {
			writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
			return
		}
	} else {
		err = h.service.UpdateTypeEncryption(typeID, typeEncryptionChange(fields))
	}
	if err != nil {
		writeTypeEncryptionError(w, typeID, "update", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"encryption": echoTypeEncryption(fields)})
}

func (h handler) deleteTypeEncryption(w http.ResponseWriter, r *http.Request, projectID string) {
	if !h.authorize(w, r, projectID, typeEncryptionDeletePolicy) {
		return
	}
	typeID := pathParam(r, "typeID")
	if err := h.service.DeleteTypeEncryption(typeID); err != nil {
		writeTypeEncryptionError(w, typeID, "delete", err)
		return
	}
	writeEmptyBody(w, http.StatusAccepted)
}

func writeTypeEncryptionError(w http.ResponseWriter, typeID, verb string, err error) {
	var message string
	switch {
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeIDNotFound(w, typeID)
		return
	case errors.Is(err, app.ErrTypeEncryptionNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Volume type encryption for type "+typeID+" does not exist.")
		return
	case errors.Is(err, app.ErrVolumeTypeInUse):
		message = "Cannot " + verb + " encryption specs. Volume type in use."
	case errors.Is(err, app.ErrTypeEncryptionExists):
		message = "Volume type encryption for type " + typeID + " already exists."
	case errors.Is(err, app.ErrTypeEncryptionKeySize):
		message = "Error writing field to database"
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	writeFault(w, http.StatusBadRequest, "badRequest", message)
}

func forNumbers(keyword schemaKeyword) schemaKeyword {
	return func(node schemaNode) *schemaFault {
		if node.value.kind != kindNumber {
			return nil
		}
		return keyword(node)
	}
}

func checkKeySizeFormat(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindString {
		return true, nil
	}
	number, ok := new(big.Int).SetString(node.value.text, 10)
	if !ok || number.String() != node.value.text {
		return false, directFault("Invalid input received: key_size must be an integer.")
	}
	return true, nil
}

func keySizeValue(value *jsonValue) *int64 {
	var number *big.Int
	switch value.kind {
	case kindString:
		number, _ = new(big.Int).SetString(value.text, 10)
	case kindNumber:
		number, _ = cinderInteger(value)
	}
	if number == nil {
		return nil
	}
	size := int64(math.MaxInt64)
	if number.IsInt64() {
		size = number.Int64()
	}
	return &size
}

func typeEncryptionChange(fields *jsonValue) app.TypeEncryptionChange {
	change := app.TypeEncryptionChange{
		Provider:        optionalJSONText(fields.fields["provider"]),
		ControlLocation: optionalJSONText(fields.fields["control_location"]),
	}
	if cipher, present := fields.fields["cipher"]; present {
		change.SetCipher, change.Cipher = true, optionalJSONText(cipher)
	}
	if size, present := fields.fields["key_size"]; present {
		change.SetKeySize, change.KeySize = true, keySizeValue(size)
	}
	return change
}

func echoTypeEncryption(fields *jsonValue) map[string]json.RawMessage {
	echo := make(map[string]json.RawMessage, len(fields.keys))
	for _, key := range fields.keys {
		echo[key] = fields.fields[key].raw
	}
	if value, present := fields.fields["key_size"]; present {
		if size := keySizeValue(value); size != nil {
			echo["key_size"] = json.RawMessage(strconv.FormatInt(*size, 10))
		}
	}
	return echo
}

func describeTypeEncryption(encryption domain.TypeEncryption) typeEncryptionBody {
	return typeEncryptionBody{
		EncryptionID:    encryption.ID,
		VolumeTypeID:    encryption.VolumeTypeID,
		Cipher:          encryption.Cipher,
		KeySize:         encryption.KeySize,
		Provider:        encryption.Provider,
		ControlLocation: encryption.ControlLocation,
		CreatedAt:       encryption.CreatedAt.UTC().Format(timestampLayout),
		UpdatedAt:       optionalTimestamp(encryption.UpdatedAt),
	}
}
