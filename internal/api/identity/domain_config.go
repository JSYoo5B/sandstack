package identity

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/go-chi/chi/v5"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/domains.py#L187-L350
func registerDomainConfigs(router chi.Router, h handler) {
	base := identityPath + "/domains"
	for _, path := range []string{
		base + "/config/default",
		base + "/config/{configGroup}/default",
		base + "/config/{configGroup}/{configOption}/default",
	} {
		getAndHead(router, path, h.getDomainConfigDefault)
	}
	configPath := base + "/{domainID}/config"
	router.Put(configPath, h.createDomainConfig)
	for _, path := range []string{
		configPath,
		configPath + "/{configGroup}",
		configPath + "/{configGroup}/{configOption}",
	} {
		getAndHead(router, path, h.getDomainConfig)
		router.Patch(path, h.updateDomainConfig)
		router.Delete(path, h.deleteDomainConfig)
	}
}

func (h handler) getDomainConfig(w http.ResponseWriter, r *http.Request) {
	config, err := h.service.GetDomainConfig(authToken(r), pathParam(r, "domainID"),
		pathParam(r, "configGroup"), pathParam(r, "configOption"))
	action := "identity:get_domain_config"
	if pathParam(r, "configGroup") == "security_compliance" {
		action = "identity:get_security_compliance_domain_config"
	}
	h.writeDomainConfig(w, r, http.StatusOK, config, err, action)
}

func (h handler) getDomainConfigDefault(w http.ResponseWriter, r *http.Request) {
	config, err := h.service.GetDomainConfigDefault(authToken(r),
		pathParam(r, "configGroup"), pathParam(r, "configOption"))
	h.writeDomainConfig(w, r, http.StatusOK, config, err, "identity:get_domain_config_default")
}

func (h handler) createDomainConfig(w http.ResponseWriter, r *http.Request) {
	config, check := domainConfigRequest(w, r)
	result, err := h.service.CreateDomainConfig(authToken(r), pathParam(r, "domainID"), config, check)
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	h.writeDomainConfig(w, r, status, result.Config, err, "identity:create_domain_config")
}

func (h handler) updateDomainConfig(w http.ResponseWriter, r *http.Request) {
	config, check := domainConfigRequest(w, r)
	updated, err := h.service.UpdateDomainConfig(authToken(r), pathParam(r, "domainID"),
		pathParam(r, "configGroup"), pathParam(r, "configOption"), config, check)
	h.writeDomainConfig(w, r, http.StatusOK, updated, err, "identity:update_domain_config")
}

func (h handler) deleteDomainConfig(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteDomainConfig(authToken(r), pathParam(r, "domainID"),
		pathParam(r, "configGroup"), pathParam(r, "configOption"))
	h.writeNoContent(w, r, err, "identity:delete_domain_config")
}

func (h handler) writeDomainConfig(w http.ResponseWriter, r *http.Request, status int, config map[string]any, err error, action string) {
	if err != nil {
		h.writeServiceError(w, r, err, action, "Unable to manage the domain configuration.")
		return
	}
	writeJSON(w, r, status, map[string]any{"config": config})
}

// These legacy routes force JSON and silently treat invalid/falsey input as {}.
// A truthy non-object root fails .get() only after policy and domain lookup.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L898-L900
func domainConfigRequest(w http.ResponseWriter, r *http.Request) (any, func() error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return map[string]any{}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return map[string]any{}, nil
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return map[string]any{}, nil
	}
	if !domainConfigJSONTruthy(value) {
		return map[string]any{}, nil
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, func() error { return appidentity.ErrUnexpected }
	}
	config, exists := root["config"]
	if !exists {
		config = map[string]any{}
	}
	return config, nil
}

func domainConfigJSONTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case json.Number:
		number, _ := value.Float64()
		return number != 0
	case []any:
		return len(value) > 0
	case map[string]any:
		return len(value) > 0
	default:
		return true
	}
}
