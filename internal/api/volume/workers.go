package volume

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const workerCleanupPolicy = "workers:cleanup"

type cleanupServiceBody struct {
	ID          int     `json:"id"`
	Host        string  `json:"host"`
	Binary      string  `json:"binary"`
	ClusterName *string `json:"cluster_name"`
}

func (h handler) cleanupWorkers(w http.ResponseWriter, r *http.Request, projectID string) {
	body, ok := readSchemaBody(w, r)
	if !ok || !versionAllows(w, r, 3, 24) || !checkRequestSchema(w, body, workerCleanupSchema) ||
		!h.authorize(w, r, projectID, workerCleanupPolicy) {
		return
	}
	var params map[string]any
	if err := json.Unmarshal(body, &params); err != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	resourceType, _ := params["resource_type"].(string)
	if resourceType != "" {
		if title := titleCase(resourceType); title != "Volume" && title != "Snapshot" {
			writeInvalidInput(w, "Resource type "+title+" not valid, must be Volume or Snapshot")
			return
		}
	}
	if resourceID, _ := params["resource_id"].(string); resourceID != "" && !hasCleanupLocation(params) {
		writeInvalidInput(w, "('There is no resource with UUID %s pending cleanup.', '"+resourceID+"')")
		return
	}
	if params["service_id"] == "" {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	cleaning := []cleanupServiceBody{}
	// Only services that are down are selected unless is_up is true, and
	// every sandbox service is up.
	if pythonBool(params["is_up"]) && params["service_id"] == nil && params["cluster_name"] == nil {
		filter := app.CleanupFilter{}
		filter.Host, _ = params["host"].(string)
		filter.Binary, _ = params["binary"].(string)
		if disabled, present := params["disabled"]; present && disabled != nil {
			value := pythonBool(disabled)
			filter.Disabled = &value
		}
		for _, service := range h.service.CleanupServices(filter) {
			cleaning = append(cleaning, cleanupServiceBody{ID: service.ID, Host: service.Host, Binary: service.Binary})
		}
	}
	writeJSON(w, http.StatusAccepted, map[string][]cleanupServiceBody{
		"cleaning": cleaning, "unavailable": {},
	})
}

func hasCleanupLocation(params map[string]any) bool {
	for _, key := range []string{"service_id", "cluster_name", "host"} {
		if _, present := params[key]; present {
			return true
		}
	}
	return false
}

func pythonBool(value any) bool {
	if flag, ok := value.(bool); ok {
		return flag
	}
	text, _ := value.(string)
	switch strings.ToLower(text) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	}
	return false
}

func titleCase(value string) string {
	afterCased := false
	return strings.Map(func(character rune) rune {
		mapped := unicode.ToTitle(character)
		if afterCased {
			mapped = unicode.ToLower(character)
		}
		afterCased = unicode.IsUpper(character) || unicode.IsLower(character) || unicode.IsTitle(character)
		return mapped
	}, value)
}
