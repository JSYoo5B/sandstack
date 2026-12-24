package identity

import (
	"fmt"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// OrderedDomainConfig carries a config with the order in which its groups and
// options were submitted, which decides the invalid entry that is reported.
type OrderedDomainConfig struct {
	Value   any
	Groups  []string
	Options map[string][]string
}

type DomainConfigResult struct {
	Config  map[string]any
	Created bool
}

func (s *Service) CreateDomainConfig(
	token, domainID string, config any, check func() error,
) (DomainConfigResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkDomainConfigWrite(token, domainID, "identity:create_domain_config", check); err != nil {
		return DomainConfigResult{}, err
	}
	validated, err := validateDomainConfig(config)
	if err != nil {
		return DomainConfigResult{}, err
	}
	created := len(s.resources.GetDomainConfig(domainID)) == 0
	s.resources.SetDomainConfig(domainID, validated)
	return DomainConfigResult{Config: readableDomainConfig(validated), Created: created}, nil
}

func (s *Service) GetDomainConfig(token, domainID, group, option string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	action := "identity:get_domain_config"
	if group == "security_compliance" {
		action = "identity:get_security_compliance_domain_config"
	}
	if err := s.enforceToken(token, PolicyRequest{Action: action}); err != nil {
		return nil, err
	}
	if group == "security_compliance" {
		if domainID != DefaultDomainID {
			return nil, invalidDomainConfig(
				"Reading security compliance information for any domain other than the default domain " +
					"is not allowed or supported.")
		}
		if option != "" && option != "password_regex" && option != "password_regex_description" {
			return nil, invalidDomainConfig(
				"Reading security compliance values other than password_regex and " +
					"password_regex_description is not allowed.")
		}
		values := domain.DomainConfig{"security_compliance": map[string]any{
			"password_regex": nil, "password_regex_description": nil,
		}}
		if _, found := s.resources.GetDomain(domainID); !found {
			return nil, NotFoundError{Kind: "domain", ID: domainID}
		}
		return selectDomainConfig(values, domainID, group, option)
	}
	if err := validateDomainConfigSelector(group, option); err != nil {
		return nil, err
	}
	// The controller defers a missing domain until after policy and config lookup.
	selected, err := selectDomainConfig(
		readableDomainConfig(s.resources.GetDomainConfig(domainID)), domainID, group, option,
	)
	if err != nil {
		return nil, err
	}
	if _, found := s.resources.GetDomain(domainID); !found {
		return nil, NotFoundError{Kind: "domain", ID: domainID}
	}
	return selected, nil
}

func (s *Service) UpdateDomainConfig(
	token, domainID, group, option string, config any, check func() error,
) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkDomainConfigWrite(token, domainID, "identity:update_domain_config", check); err != nil {
		return nil, err
	}
	if group != "" && option != "" {
		submitted := orderedDomainConfig(config)
		config = OrderedDomainConfig{
			Value: map[string]any{group: submitted.Value}, Groups: []string{group},
			Options: map[string][]string{group: submitted.Groups},
		}
	}
	validated, err := validateDomainConfig(config)
	if err != nil {
		return nil, err
	}
	if err := validateDomainConfigSelector(group, option); err != nil {
		return nil, err
	}
	current := s.resources.GetDomainConfig(domainID)
	if group != "" {
		values, exists := validated[group].(map[string]any)
		if option != "" && !exists {
			return nil, ErrUnexpected
		}
		if len(validated) != 1 || (option != "" && len(values) != 1) {
			if option != "" {
				return nil, invalidDomainConfig(fmt.Sprintf(
					"Trying to update option %s in group %s, so that, and only that, "+
						"option must be specified  in the config", option, group))
			}
			return nil, invalidDomainConfig(fmt.Sprintf(
				"Trying to update group %s, so that, and only that, group must be specified in the config", group))
		}
		if !exists {
			return nil, invalidDomainConfig(fmt.Sprintf(
				"request to update group %s, but config provided contains group %s instead",
				group, firstConfigKey(validated)))
		}
		if option != "" {
			if _, found := values[option]; !found {
				return nil, invalidDomainConfig(fmt.Sprintf(
					"Trying to update option %s in group %s, but config provided contains option %s instead",
					option, group, firstConfigKey(values)))
			}
		}
		if _, err := selectDomainConfig(current, domainID, group, option); err != nil {
			return nil, err
		}
	}
	if current == nil {
		current = domain.DomainConfig{}
	}
	for key, raw := range validated {
		values, _ := current[key].(map[string]any)
		if values == nil {
			values = map[string]any{}
			current[key] = values
		}
		for name, value := range raw.(map[string]any) {
			values[name] = value
		}
	}
	s.resources.SetDomainConfig(domainID, current)
	return selectDomainConfig(readableDomainConfig(current), domainID, "", "")
}

func (s *Service) DeleteDomainConfig(token, domainID, group, option string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkDomainConfigWrite(token, domainID, "identity:delete_domain_config", nil); err != nil {
		return err
	}
	if err := validateDomainConfigSelector(group, option); err != nil {
		return err
	}
	current := s.resources.GetDomainConfig(domainID)
	if group == "" {
		s.resources.SetDomainConfig(domainID, nil)
		return nil
	}
	values, _ := current[group].(map[string]any)
	if len(values) == 0 {
		return missingDomainConfig(domainID, group, "")
	}
	if option != "" {
		if !domainConfigOptionTruthy(current, group, option) {
			return missingDomainConfig(domainID, group, option)
		}
		delete(values, option)
		if len(values) == 0 {
			delete(current, group)
		}
	} else {
		delete(current, group)
	}
	s.resources.SetDomainConfig(domainID, current)
	return nil
}

func (s *Service) GetDomainConfigDefault(token, group, option string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enforceToken(token, PolicyRequest{Action: "identity:get_domain_config_default"}); err != nil {
		return nil, err
	}
	if err := validateDomainConfigSelector(group, option); err != nil {
		return nil, err
	}
	if group == "ldap" && option == "password" {
		return nil, invalidDomainConfig("Reading the default for option password in group ldap is not supported")
	}
	return selectDomainConfig(domainConfigDefaults.Clone(), "", group, option)
}

func (s *Service) checkDomainConfigWrite(token, domainID, action string, check func() error) error {
	if err := s.enforceToken(token, PolicyRequest{Action: action}); err != nil {
		return err
	}
	if _, found := s.resources.GetDomain(domainID); !found {
		return NotFoundError{Kind: "domain", ID: domainID}
	}
	if check != nil {
		return check()
	}
	return nil
}
