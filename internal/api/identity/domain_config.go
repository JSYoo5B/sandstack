package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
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
	raw, check := readLegacyMember(w, r, "config")
	config := orderedDomainConfig(raw)
	result, err := h.service.CreateDomainConfig(authToken(r), pathParam(r, "domainID"), config, check)
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	h.writeDomainConfig(w, r, status, result.Config, err, "identity:create_domain_config")
}

func (h handler) updateDomainConfig(w http.ResponseWriter, r *http.Request) {
	raw, check := readLegacyMember(w, r, "config")
	config := orderedDomainConfig(raw)
	updated, err := h.service.UpdateDomainConfig(authToken(r), pathParam(r, "domainID"),
		pathParam(r, "configGroup"), pathParam(r, "configOption"), config, check)
	h.writeDomainConfig(w, r, http.StatusOK, updated, err, "identity:update_domain_config")
}

func orderedDomainConfig(raw any) appidentity.OrderedDomainConfig {
	config := appidentity.OrderedDomainConfig{Value: plainLegacyValue(raw)}
	body, ok := raw.(*object)
	if !ok || body == nil {
		return config
	}
	config.Groups = body.keys
	config.Options = map[string][]string{}
	for _, group := range body.keys {
		if options, ok := body.values[group].(*object); ok && options != nil {
			config.Options[group] = options.keys
		}
	}
	return config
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
