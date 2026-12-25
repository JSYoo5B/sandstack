package network

import (
	"errors"
	"slices"
	"strconv"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const (
	routerServiceType = "L3_ROUTER_NAT"
	ovnRouterDriver   = "neutron.services.ovn_l3.service_providers.ovn.OvnDriver"
)

var serviceProviders = []domain.ServiceProvider{
	{ServiceType: routerServiceType, Name: "ovn", Driver: ovnRouterDriver, Default: true},
}

var flavorServiceTypes = []string{
	"CORE", routerServiceType, "FLAVORS", "QOS", "PORTFORWARDING", "TAG", "timestamp", "trunk", "segments",
	"revision_plugin", "auto-allocated-topology", "network-ip-availability",
}

var (
	ErrFlavorNotFound         = errors.New("flavor not found")
	ErrFlavorInUse            = errors.New("flavor is in use")
	ErrServiceProfileNotFound = errors.New("service profile not found")
	ErrServiceProfileInUse    = errors.New("service profile is in use")
	ErrServiceProfileEmpty    = errors.New("service profile needs a driver or metainfo")
	ErrFlavorValueUnstorable  = errors.New("flavor value cannot be stored")
	ErrServiceProfileDisabled = errors.New("service profile is disabled")
	ErrDriverNotFound         = errors.New("service profile driver not found")
	ErrFlavorBindingExists    = errors.New("service profile is already associated")
	ErrFlavorBindingNotFound  = errors.New("service profile is not associated")
	ErrInvalidServiceType     = errors.New("invalid service type")
)

type FlavorError struct {
	Kind      error
	FlavorID  string
	ProfileID string
	Driver    string
}

func (e *FlavorError) Error() string { return e.Kind.Error() }
func (e *FlavorError) Unwrap() error { return e.Kind }

type flavorState struct {
	flavors  map[string]domain.Flavor
	profiles map[string]domain.ServiceProfile
}

type FlavorUpdate struct {
	Name        *string
	Description **string
	Enabled     *bool
}

type ServiceProfileUpdate struct {
	Description **string
	Driver      *string
	Metainfo    **string
	Enabled     *bool
	Unstorable  bool
}

type ProfileColumns struct {
	Unstorable    bool
	BlankMetainfo bool
}

type FlavorListFilter struct {
	IDs          []string
	Names        []string
	Descriptions []string
	ServiceTypes []string
	Enabled      []bool
}

type ServiceProfileListFilter struct {
	IDs          []string
	Descriptions []string
	Drivers      []string
	Metainfos    []string
	Enabled      []bool
}

var flavorSortFields = sortFields[domain.Flavor]{
	"name":         byValue(func(f domain.Flavor) string { return f.Name }),
	"description":  byValue(func(f domain.Flavor) string { return optionalText(f.Description) }),
	"service_type": byValue(func(f domain.Flavor) string { return f.ServiceType }),
	"enabled":      byBool(func(f domain.Flavor) bool { return f.Enabled }),
}

var serviceProfileSortFields = sortFields[domain.ServiceProfile]{
	"description": byValue(func(p domain.ServiceProfile) string { return optionalText(p.Description) }),
	"driver":      byValue(func(p domain.ServiceProfile) string { return p.Driver }),
	"metainfo":    byValue(func(p domain.ServiceProfile) string { return optionalText(p.Metainfo) }),
	"enabled":     byBool(func(p domain.ServiceProfile) bool { return p.Enabled }),
}

func optionalText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func matchesOptional(wanted []string, value *string) bool {
	return len(wanted) == 0 || value != nil && slices.Contains(wanted, *value)
}

func cloneFlavor(flavor domain.Flavor) domain.Flavor {
	flavor.ProfileIDs = slices.Clone(flavor.ProfileIDs)
	return flavor
}

func FlavorTarget() policy.Target { return policy.Target{} }

func (s *Service) ServiceProviders(serviceTypes, names, drivers, defaults []string) []domain.ServiceProvider {
	providers := []domain.ServiceProvider{}
	for _, provider := range serviceProviders {
		if len(serviceTypes) > 0 && !slices.Contains(serviceTypes, provider.ServiceType) ||
			len(names) > 0 && !slices.Contains(names, provider.Name) ||
			len(drivers) > 0 && !slices.Contains(drivers, provider.Driver) || len(defaults) > 0 {
			continue
		}
		providers = append(providers, provider)
	}
	return providers
}

func validateDriver(driver string) error {
	if slices.ContainsFunc(serviceProviders, func(p domain.ServiceProvider) bool { return p.Driver == driver }) {
		return nil
	}
	return &FlavorError{Kind: ErrDriverNotFound, Driver: driver}
}

func ValidFlavorServiceType(serviceType string) bool {
	return slices.Contains(flavorServiceTypes, serviceType)
}

func (s *Service) CreateFlavor(flavor domain.Flavor) (domain.Flavor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := s.allocateID(s.unusedFlavorID)
	if err != nil {
		return domain.Flavor{}, err
	}
	flavor.ID, flavor.ProfileIDs = id, nil
	if s.flavorState.flavors == nil {
		s.flavorState.flavors = map[string]domain.Flavor{}
	}
	s.flavorState.flavors[id] = flavor
	return flavor, nil
}

func (s *Service) unusedFlavorID(id string) bool {
	_, flavor := s.flavorState.flavors[id]
	_, profile := s.flavorState.profiles[id]
	return !flavor && !profile
}

func (s *Service) flavorLocked(id string) (domain.Flavor, error) {
	flavor, ok := s.flavorState.flavors[id]
	if !ok {
		return domain.Flavor{}, &FlavorError{Kind: ErrFlavorNotFound, FlavorID: id}
	}
	return cloneFlavor(flavor), nil
}

func (s *Service) GetFlavor(id string) (domain.Flavor, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.flavorLocked(id)
}

func (s *Service) UpdateFlavor(id string, changes FlavorUpdate, ifMatch ...*RevisionMatch) (domain.Flavor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	flavor, err := s.flavorLocked(id)
	if err != nil {
		return domain.Flavor{}, err
	}
	if changes != (FlavorUpdate{}) {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.Flavor{}, err
		}
	}
	if changes.Name != nil {
		flavor.Name = *changes.Name
	}
	if changes.Description != nil {
		flavor.Description = *changes.Description
	}
	if changes.Enabled != nil {
		flavor.Enabled = *changes.Enabled
	}
	s.flavorState.flavors[id] = flavor
	return cloneFlavor(flavor), nil
}

func (s *Service) DeleteFlavor(id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.flavorLocked(id); err != nil {
		return err
	}
	// Neutron learns from the database that a router uses the flavor, which is
	// after it refuses the constraint.
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/flavors_db.py#L120-L131
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	for _, router := range s.routers {
		if router.FlavorID != nil && *router.FlavorID == id {
			return &FlavorError{Kind: ErrFlavorInUse, FlavorID: id}
		}
	}
	delete(s.flavorState.flavors, id)
	return nil
}

func (s *Service) ListFlavors(filter FlavorListFilter, options PageOptions) Page[domain.Flavor] {
	s.mu.RLock()
	var marker *domain.Flavor
	if flavor, ok := s.flavorState.flavors[options.Marker]; ok {
		marker = &flavor
	}
	flavors := []domain.Flavor{}
	for _, flavor := range s.flavorState.flavors {
		if (len(filter.IDs) == 0 || slices.Contains(filter.IDs, flavor.ID)) &&
			(len(filter.Names) == 0 || slices.Contains(filter.Names, flavor.Name)) &&
			matchesOptional(filter.Descriptions, flavor.Description) &&
			(len(filter.ServiceTypes) == 0 || slices.Contains(filter.ServiceTypes, flavor.ServiceType)) &&
			(len(filter.Enabled) == 0 || slices.Contains(filter.Enabled, flavor.Enabled)) {
			flavors = append(flavors, cloneFlavor(flavor))
		}
	}
	s.mu.RUnlock()

	return paginate(flavors, options, marker, flavorSortFields, func(f domain.Flavor) string { return f.ID })
}

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/flavors_db.py#L171-L204
func (s *Service) CreateServiceProfile(
	profile domain.ServiceProfile, columns ProfileColumns,
) (domain.ServiceProfile, error) {
	if profile.Driver != "" {
		if err := validateDriver(profile.Driver); err != nil {
			return domain.ServiceProfile{}, err
		}
	} else if columns.BlankMetainfo || profile.Metainfo == nil || *profile.Metainfo == "" {
		return domain.ServiceProfile{}, ErrServiceProfileEmpty
	}
	if columns.Unstorable || fitsText(stringValue(profile.Metainfo), maximumMetainfo) != nil {
		return domain.ServiceProfile{}, ErrFlavorValueUnstorable
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	id, err := s.allocateID(s.unusedFlavorID)
	if err != nil {
		return domain.ServiceProfile{}, err
	}
	profile.ID = id
	if s.flavorState.profiles == nil {
		s.flavorState.profiles = map[string]domain.ServiceProfile{}
	}
	s.flavorState.profiles[id] = profile
	return profile, nil
}

func (s *Service) profileLocked(id string) (domain.ServiceProfile, error) {
	profile, ok := s.flavorState.profiles[id]
	if !ok {
		return domain.ServiceProfile{}, &FlavorError{Kind: ErrServiceProfileNotFound, ProfileID: id}
	}
	return profile, nil
}

func (s *Service) GetServiceProfile(id string) (domain.ServiceProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.profileLocked(id)
}

func (s *Service) profileInUseLocked(id string) error {
	for _, flavor := range s.flavorState.flavors {
		if slices.Contains(flavor.ProfileIDs, id) {
			return &FlavorError{Kind: ErrServiceProfileInUse, ProfileID: id}
		}
	}
	return nil
}

func (s *Service) UpdateServiceProfile(
	id string, changes ServiceProfileUpdate, ifMatch ...*RevisionMatch,
) (domain.ServiceProfile, error) {
	if changes.Driver != nil && *changes.Driver != "" {
		if err := validateDriver(*changes.Driver); err != nil {
			return domain.ServiceProfile{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.profileInUseLocked(id); err != nil {
		return domain.ServiceProfile{}, err
	}
	profile, err := s.profileLocked(id)
	if err != nil {
		return domain.ServiceProfile{}, err
	}
	if changes.Unstorable || changes.Metainfo != nil && fitsText(stringValue(*changes.Metainfo), maximumMetainfo) != nil {
		return domain.ServiceProfile{}, ErrFlavorValueUnstorable
	}
	if changes != (ServiceProfileUpdate{}) {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.ServiceProfile{}, err
		}
	}
	if changes.Description != nil {
		profile.Description = *changes.Description
	}
	if changes.Driver != nil {
		profile.Driver = *changes.Driver
	}
	if changes.Metainfo != nil {
		profile.Metainfo = *changes.Metainfo
	}
	if changes.Enabled != nil {
		profile.Enabled = *changes.Enabled
	}
	s.flavorState.profiles[id] = profile
	return profile, nil
}

func (s *Service) DeleteServiceProfile(id string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.profileInUseLocked(id); err != nil {
		return err
	}
	if _, err := s.profileLocked(id); err != nil {
		return err
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	delete(s.flavorState.profiles, id)
	return nil
}

func (s *Service) ListServiceProfiles(
	filter ServiceProfileListFilter, options PageOptions,
) Page[domain.ServiceProfile] {
	s.mu.RLock()
	var marker *domain.ServiceProfile
	if profile, ok := s.flavorState.profiles[options.Marker]; ok {
		marker = &profile
	}
	profiles := []domain.ServiceProfile{}
	for _, profile := range s.flavorState.profiles {
		if (len(filter.IDs) == 0 || slices.Contains(filter.IDs, profile.ID)) &&
			matchesOptional(filter.Descriptions, profile.Description) &&
			(len(filter.Drivers) == 0 || slices.Contains(filter.Drivers, profile.Driver)) &&
			matchesOptional(filter.Metainfos, profile.Metainfo) &&
			(len(filter.Enabled) == 0 || slices.Contains(filter.Enabled, profile.Enabled)) {
			profiles = append(profiles, profile)
		}
	}
	s.mu.RUnlock()

	return paginate(profiles, options, marker, serviceProfileSortFields,
		func(p domain.ServiceProfile) string { return p.ID })
}

func (s *Service) BindServiceProfile(flavorID, profileID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	flavor, found := s.flavorState.flavors[flavorID]
	if found && slices.Contains(flavor.ProfileIDs, profileID) {
		return &FlavorError{Kind: ErrFlavorBindingExists, FlavorID: flavorID, ProfileID: profileID}
	}
	if _, err := s.profileLocked(profileID); err != nil || !found {
		return errors.New("flavor service profile reference " + strconv.Quote(flavorID) + " is missing")
	}
	flavor.ProfileIDs = append(slices.Clone(flavor.ProfileIDs), profileID)
	slices.Sort(flavor.ProfileIDs)
	s.flavorState.flavors[flavorID] = flavor
	return nil
}

func (s *Service) FlavorBinding(flavorID, profileID string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if slices.Contains(s.flavorState.flavors[flavorID].ProfileIDs, profileID) {
		return nil
	}
	return &FlavorError{Kind: ErrFlavorBindingNotFound, FlavorID: flavorID, ProfileID: profileID}
}

func (s *Service) UnbindServiceProfile(flavorID, profileID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	flavor := s.flavorState.flavors[flavorID]
	index := slices.Index(flavor.ProfileIDs, profileID)
	if index < 0 {
		return &FlavorError{Kind: ErrFlavorBindingNotFound, FlavorID: flavorID, ProfileID: profileID}
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	flavor.ProfileIDs = slices.Delete(slices.Clone(flavor.ProfileIDs), index, index+1)
	s.flavorState.flavors[flavorID] = flavor
	return nil
}

func (s *Service) checkRouterFlavorLocked(flavorID string) error {
	flavor, err := s.flavorLocked(flavorID)
	if err != nil {
		return err
	}
	if len(flavor.ProfileIDs) == 0 {
		return &FlavorError{Kind: ErrFlavorBindingNotFound, FlavorID: flavorID}
	}
	profile, err := s.profileLocked(flavor.ProfileIDs[0])
	if err != nil {
		return err
	}
	if !profile.Enabled {
		return &FlavorError{Kind: ErrServiceProfileDisabled}
	}
	return validateDriver(profile.Driver)
}
