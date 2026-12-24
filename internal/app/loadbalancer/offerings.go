package loadbalancer

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// OfferingKind selects flavors or availability zones. Octavia treats the two
// alike: an administrator puts provider settings into a profile, and projects
// pick an offering made from it.
type OfferingKind int

const (
	Flavors OfferingKind = iota
	AvailabilityZones
)

// offeringText holds the names that Octavia uses for one kind.
type offeringText struct {
	policy           string
	profilePolicy    string
	capabilityPolicy string
	settings         []setting

	resource string
	// profile names a profile that a lookup misses, and usedProfile one that a
	// deletion misses or that is still in use.
	profile     string
	usedProfile string
	duplicate   string
	dataOption  string
	profileKey  string
	nameKey     string
}

func (k OfferingKind) describe() offeringText {
	if k == AvailabilityZones {
		return offeringText{
			policy: zonePolicy, profilePolicy: zoneProfilePolicy, capabilityPolicy: providerZonePolicy,
			settings: zoneSettings,
			resource: "Availability Zone",
			profile:  "Availability Zone Profile", usedProfile: "Availability Zone Profile",
			duplicate: "availability zone", dataOption: "availability_zone_data",
			profileKey: "availability_zone_profile_id", nameKey: "PRIMARY",
		}
	}
	return offeringText{
		policy: flavorPolicy, profilePolicy: flavorProfilePolicy, capabilityPolicy: providerFlavorPolicy,
		settings: flavorSettings,
		resource: "Flavor", profile: "Flavor Profile", usedProfile: "Flavor profile",
		duplicate: "flavor", dataOption: "flavor_data",
		profileKey: "flavor_profile_id", nameKey: "uq_flavor_name",
	}
}

// catalog holds the offerings and the profiles of one kind.
type catalog struct {
	offerings map[string]*domain.Offering
	profiles  map[string]*domain.Profile
}

func newCatalog() *catalog {
	return &catalog{offerings: make(map[string]*domain.Offering), profiles: make(map[string]*domain.Profile)}
}

func (s *Service) catalogOf(kind OfferingKind) *catalog {
	if kind == AvailabilityZones {
		return s.zones
	}
	return s.flavors
}

func (c *catalog) named(name string) bool {
	for _, known := range c.offerings {
		if known.Name == name {
			return true
		}
	}
	return false
}

func (c *catalog) uses(profileID string) bool {
	for _, known := range c.offerings {
		if known.ProfileID == profileID {
			return true
		}
	}
	return false
}

// Field is an attribute that a request may leave out or set to null, where
// Octavia answers both differently. Value is nil for null.
type Field[T any] struct {
	Given bool
	Value *T
}

func (f Field[T]) null() bool { return f.Given && f.Value == nil }

type OfferingCreate struct {
	Name        *string
	Description string
	Enabled     *bool
	ProfileID   *string
}

type OfferingUpdate struct {
	Name        Field[string]
	Description Field[string]
	Enabled     Field[bool]
}

type ProfileCreate struct {
	Name     *string
	Provider *string
	Data     *string
}

type ProfileUpdate struct {
	Name     Field[string]
	Provider Field[string]
	Data     Field[string]
}

// nullColumn is the database error that Octavia passes on for a null value it
// does not check for.
func nullColumn(name string) error {
	return refuse(KindInternal, "Column '%s' cannot be null", name)
}

func sorted[T any](items map[string]*T) []T {
	values := []T{}
	for _, id := range slices.SortedFunc(maps.Keys(items), strings.Compare) {
		values = append(values, *items[id])
	}
	return values
}

func (s *Service) allowOffering(caller Credentials, policy, action string) error {
	return s.policy.authorize(caller, policy+action, caller.ProjectID)
}

func (s *Service) ListOfferings(caller Credentials, kind OfferingKind) ([]domain.Offering, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.allowOffering(caller, kind.describe().policy, actionGetAll); err != nil {
		return nil, err
	}
	return sorted(s.catalogOf(kind).offerings), nil
}

func (s *Service) GetOffering(caller Credentials, kind OfferingKind, id string) (domain.Offering, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about := kind.describe()
	if err := s.allowOffering(caller, about.policy, actionGetOne); err != nil {
		return domain.Offering{}, err
	}
	found, known := s.catalogOf(kind).offerings[id]
	if !known {
		return domain.Offering{}, notFound(about.resource, id)
	}
	return *found, nil
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/flavors.py
func (s *Service) CreateOffering(
	caller Credentials, kind OfferingKind, request OfferingCreate,
) (domain.Offering, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about, catalog := kind.describe(), s.catalogOf(kind)
	if err := s.allowOffering(caller, about.policy, actionPost); err != nil {
		return domain.Offering{}, err
	}
	switch {
	case request.Name == nil:
		return domain.Offering{}, nullColumn("name")
	case request.Enabled == nil:
		return domain.Offering{}, nullColumn("enabled")
	case request.ProfileID == nil:
		return domain.Offering{}, nullColumn(about.profileKey)
	case catalog.named(*request.Name):
		return domain.Offering{}, refuse(KindConflict, "A %s of %s already exists.", about.duplicate, *request.Name)
	}
	if _, found := catalog.profiles[*request.ProfileID]; !found {
		// Octavia does not check the profile, so its database refuses the row.
		return domain.Offering{}, refuse(KindInternal,
			"Cannot add or update a child row: a foreign key constraint fails")
	}
	created := &domain.Offering{
		ID: *request.Name, Name: *request.Name, Description: request.Description,
		Enabled: *request.Enabled, ProfileID: *request.ProfileID,
	}
	if kind == Flavors {
		created.ID = s.newID()
	}
	catalog.offerings[created.ID] = created
	return *created, nil
}

func (s *Service) UpdateOffering(
	caller Credentials, kind OfferingKind, id string, update OfferingUpdate,
) (domain.Offering, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about, catalog := kind.describe(), s.catalogOf(kind)
	if err := s.allowOffering(caller, about.policy, actionPut); err != nil {
		return domain.Offering{}, err
	}
	found, known := catalog.offerings[id]
	if !known {
		return domain.Offering{}, notFound(about.resource, id)
	}
	if update.Name.null() {
		return domain.Offering{}, nullColumn("name")
	}
	if update.Enabled.null() {
		return domain.Offering{}, nullColumn("enabled")
	}
	if name := update.Name.Value; name != nil && *name != found.Name && catalog.named(*name) {
		// Octavia only expects a duplicate name on a create.
		return domain.Offering{}, refuse(KindInternal, "Duplicate entry '%s' for key '%s'", *name, about.nameKey)
	}
	set(&found.Name, update.Name.Value)
	set(&found.Enabled, update.Enabled.Value)
	if update.Description.Given {
		found.Description = ""
		set(&found.Description, update.Description.Value)
	}
	return *found, nil
}

func (s *Service) DeleteOffering(caller Credentials, kind OfferingKind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	about, catalog := kind.describe(), s.catalogOf(kind)
	if err := s.allowOffering(caller, about.policy, actionDelete); err != nil {
		return err
	}
	if _, found := catalog.offerings[id]; !found {
		return notFound(about.resource, id)
	}
	for _, balancer := range s.balancers {
		if kind == Flavors && balancer.FlavorID == id || kind == AvailabilityZones && balancer.AvailabilityZone == id {
			return inUse(about.resource, id)
		}
	}
	delete(catalog.offerings, id)
	return nil
}

func (s *Service) ListProfiles(caller Credentials, kind OfferingKind) ([]domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.allowOffering(caller, kind.describe().profilePolicy, actionGetAll); err != nil {
		return nil, err
	}
	return sorted(s.catalogOf(kind).profiles), nil
}

func (s *Service) GetProfile(caller Credentials, kind OfferingKind, id string) (domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about := kind.describe()
	if err := s.allowOffering(caller, about.profilePolicy, actionGetOne); err != nil {
		return domain.Profile{}, err
	}
	if id == domain.NilID {
		return domain.Profile{}, notFound(about.usedProfile, id)
	}
	found, known := s.catalogOf(kind).profiles[id]
	if !known {
		return domain.Profile{}, notFound(about.profile, id)
	}
	return *found, nil
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/flavor_profiles.py
func (s *Service) CreateProfile(
	caller Credentials, kind OfferingKind, request ProfileCreate,
) (domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about := kind.describe()
	if err := s.allowOffering(caller, about.profilePolicy, actionPost); err != nil {
		return domain.Profile{}, err
	}
	provider := ""
	set(&provider, request.Provider)
	if err := s.checkProfileData(kind, provider, request.Data, about.dataOption); err != nil {
		return domain.Profile{}, err
	}
	if request.Name == nil {
		return domain.Profile{}, nullColumn("name")
	}
	if request.Provider == nil {
		return domain.Profile{}, nullColumn("provider_name")
	}
	created := &domain.Profile{ID: s.newID(), Name: *request.Name, Provider: provider, Data: *request.Data}
	s.catalogOf(kind).profiles[created.ID] = created
	return *created, nil
}

func (s *Service) checkProfileData(kind OfferingKind, provider string, data *string, option string) error {
	if data == nil {
		return invalidOption("None", option)
	}
	decoded, err := decodeSettings(*data)
	if err != nil {
		return invalidOption(*data, option)
	}
	driver, err := enabledProvider(provider)
	if err != nil {
		return err
	}
	return s.checkSettings(driver, kind, decoded)
}

func (s *Service) UpdateProfile(
	caller Credentials, kind OfferingKind, id string, update ProfileUpdate,
) (domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	about, catalog := kind.describe(), s.catalogOf(kind)
	if err := s.allowOffering(caller, about.profilePolicy, actionPut); err != nil {
		return domain.Profile{}, err
	}
	for _, field := range []struct {
		option string
		null   bool
	}{
		{"name", update.Name.null()},
		{"provider_name", update.Provider.null()},
		{about.dataOption, update.Data.null()},
	} {
		if field.null {
			return domain.Profile{}, invalidOption("None", field.option)
		}
	}
	if (update.Data.Given || update.Provider.Given) && catalog.uses(id) {
		return domain.Profile{}, inUse(about.usedProfile, id)
	}
	if id == domain.NilID {
		return domain.Profile{}, notFound(about.usedProfile, id)
	}
	found, known := catalog.profiles[id]
	// Octavia checks the provider only together with new data, and looks the
	// profile up before that only to learn its provider.
	// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/flavor_profiles.py#L162-L191
	if update.Data.Given {
		// An availability zone profile is refused with the flavor's option name.
		option := Flavors.describe().dataOption
		if _, err := decodeSettings(*update.Data.Value); err != nil {
			return domain.Profile{}, invalidOption(*update.Data.Value, option)
		}
		provider := update.Provider.Value
		if !update.Provider.Given {
			if !known {
				return domain.Profile{}, notFound(about.profile, id)
			}
			provider = &found.Provider
		}
		if err := s.checkProfileData(kind, *provider, update.Data.Value, option); err != nil {
			return domain.Profile{}, err
		}
	}
	if !known {
		return domain.Profile{}, notFound(about.profile, id)
	}
	set(&found.Name, update.Name.Value)
	set(&found.Provider, update.Provider.Value)
	set(&found.Data, update.Data.Value)
	return *found, nil
}

func (s *Service) DeleteProfile(caller Credentials, kind OfferingKind, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	about, catalog := kind.describe(), s.catalogOf(kind)
	if err := s.allowOffering(caller, about.profilePolicy, actionDelete); err != nil {
		return err
	}
	if catalog.uses(id) {
		return inUse(about.usedProfile, id)
	}
	if _, found := catalog.profiles[id]; !found {
		return notFound(about.usedProfile, id)
	}
	delete(catalog.profiles, id)
	return nil
}

// selectProvider checks the flavor and the availability zone that a create
// names and returns the provider that serves it.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/load_balancer.py#L388-L497
func (s *Service) selectProvider(request LoadBalancerCreate) (string, error) {
	if err := s.checkOffering(Flavors, request.FlavorID, "flavor", "Invalid flavor_id."); err != nil {
		return "", err
	}
	err := s.checkOffering(
		AvailabilityZones, request.AvailabilityZone, "availability_zone", "Invalid availability zone.")
	if err != nil {
		return "", err
	}
	wanted, offered := "", ""
	set(&wanted, request.Provider.Value)
	if request.FlavorID.Given {
		flavor := s.flavors.offerings[*request.FlavorID.Value]
		offered = s.flavors.profiles[flavor.ProfileID].Provider
	}
	if request.Provider.Given && offered != "" && offered != wanted {
		if request.Provider.null() {
			wanted = "None"
		}
		return "", refuse(KindInvalid, "Flavor '%s' is not compatible with provider '%s'",
			*request.FlavorID.Value, wanted)
	}
	return enabledProvider(cmp.Or(offered, wanted))
}

func (s *Service) checkOffering(kind OfferingKind, id Field[string], option, complaint string) error {
	if !id.Given {
		return nil
	}
	if id.Value == nil {
		return invalid("%s", complaint)
	}
	found, known := s.catalogOf(kind).offerings[*id.Value]
	switch {
	case known && found.Enabled:
		return nil
	case known, *id.Value == domain.NilID:
		return refuse(KindInvalid, "The selected %s is not allowed in this deployment: %s", option, *id.Value)
	default:
		return invalid("%s", complaint)
	}
}

// applyOfferings checks the settings behind the selected flavor and zone again
// and reports whether the VIP uses an SR-IOV port.
func (s *Service) applyOfferings(provider string, request LoadBalancerCreate, vip domain.VIP) (bool, error) {
	flavor, err := s.acceptedSettings(provider, Flavors, request.FlavorID.Value)
	if err != nil {
		return false, err
	}
	zone, err := s.acceptedSettings(provider, AvailabilityZones, request.AvailabilityZone.Value)
	if err != nil {
		return false, err
	}
	networks, limited := zone[settingVIPNetworks].([]any)
	// The driver adds the management network to the list while it checks the
	// zone, so the list allows that network too and is no longer empty.
	// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py#L601-L606
	if management, _ := zone[settingManagementNetwork].(string); limited && management != "" {
		networks = append(networks, management)
	}
	if len(networks) > 0 && !slices.ContainsFunc(networks, func(network any) bool {
		allowed, _ := network.(string)
		return strings.EqualFold(allowed, vip.NetworkID)
	}) {
		return false, invalid("Supplied VIP network_id is not allowed by the configuration of this deployment.")
	}
	direct, _ := flavor[settingDirectVIP].(bool)
	if direct && len(request.VIP.SecurityGroupIDs) > 0 {
		return false, directSecurityGroups()
	}
	return direct, nil
}

func directSecurityGroups() error {
	return invalid("VIP Security Groups are not allowed with VNIC direct type")
}

func (s *Service) acceptedSettings(provider string, kind OfferingKind, id *string) (map[string]any, error) {
	if id == nil {
		return nil, nil
	}
	settings := s.settingsOf(kind, *id)
	if len(settings) == 0 {
		return nil, nil
	}
	return settings, s.checkSettings(provider, kind, settings)
}

// settingsOf returns the decoded profile data behind an offering, or nil
// without one.
func (s *Service) settingsOf(kind OfferingKind, id string) map[string]any {
	catalog := s.catalogOf(kind)
	offering, found := catalog.offerings[id]
	if !found {
		return nil
	}
	decoded, _ := decodeSettings(catalog.profiles[offering.ProfileID].Data)
	settings, _ := decoded.(map[string]any)
	return settings
}

// checkDirectMember refuses an SR-IOV member unless the flavor allows it.
func (s *Service) checkDirectMember(pool *domain.Pool, request MemberCreate) error {
	settings := s.settingsOf(Flavors, s.balancers[pool.LoadBalancerID].FlavorID)
	if allowed, _ := settings[settingDirectMembers].(bool); request.RequestSRIOV && !allowed {
		return refuse(KindInvalid, "The load balancer flavor does not allow SR-IOV member ports.")
	}
	return nil
}
