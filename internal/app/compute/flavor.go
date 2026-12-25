package compute

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sync"
	"time"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	FixtureFlavorID      = "1"
	FixtureSmallFlavorID = "2"
)

var (
	ErrFlavorNotFound = errors.New("compute flavor not found")
	ErrFlavorConflict = errors.New("compute flavor conflict")
)

type FlavorError struct {
	kind    error
	message string
}

func (e *FlavorError) Error() string { return e.message }

func (e *FlavorError) Unwrap() error { return e.kind }

func flavorNotFound(flavorID string) error {
	return &FlavorError{kind: ErrFlavorNotFound, message: "Flavor " + flavorID + " could not be found."}
}

type FlavorAccess struct {
	ProjectID string
	Admin     bool
}

type FlavorFilter struct {
	MinRAM      int
	MinDisk     int
	Public      *bool
	EnabledOnly bool
	Name        *regexp.Regexp
}

type FlavorCreate struct {
	ID           string
	Name         string
	Description  *string
	RAMMiB       int
	VCPUs        int
	DiskGiB      int
	EphemeralGiB int
	SwapMiB      int
	RxTxFactor   float64
	Public       bool
}

type flavorRecord struct {
	flavor     domain.Flavor
	internalID int
	extraSpecs map[string]string
	projects   []string
	// updatedAt is zero until the description changes, as Nova leaves it unset.
	updatedAt time.Time
}

type flavorCatalog struct {
	mu      sync.RWMutex
	records []*flavorRecord
	nextID  int
	newID   func() string
}

func (c *flavorCatalog) restore() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.records = nil
	for _, flavor := range fixtureFlavors() {
		c.records = append(c.records, &flavorRecord{
			flavor: flavor, internalID: len(c.records) + 1, extraSpecs: map[string]string{},
		})
	}
	c.nextID = len(c.records) + 1
}

func (a FlavorAccess) sees(record *flavorRecord) bool {
	return a.Admin || record.flavor.Public || slices.Contains(record.projects, a.ProjectID)
}

func (s *Service) WithFlavorIDs(newID func() string) *Service {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	s.flavors.newID = newID
	return s
}

func (s *Service) FindFlavor(access FlavorAccess, flavorID string) (domain.Flavor, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return domain.Flavor{}, err
	}
	return cloneFlavor(record.flavor), nil
}

func (s *Service) CreateFlavor(spec FlavorCreate) (domain.Flavor, error) {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	if spec.ID == "" {
		if s.flavors.newID == nil {
			return domain.Flavor{}, errors.New("compute flavor IDs are not configured")
		}
		spec.ID = s.flavors.newID()
	}
	for _, record := range s.flavors.records {
		if record.flavor.ID == spec.ID {
			return domain.Flavor{}, &FlavorError{
				kind: ErrFlavorConflict, message: "Flavor with ID " + spec.ID + " already exists.",
			}
		}
	}
	for _, record := range s.flavors.records {
		if record.flavor.Name == spec.Name {
			return domain.Flavor{}, &FlavorError{
				kind: ErrFlavorConflict, message: "Flavor with name " + spec.Name + " already exists.",
			}
		}
	}
	flavor := domain.Flavor{
		ID:           spec.ID,
		Name:         spec.Name,
		Description:  cloneText(spec.Description),
		RAMMiB:       spec.RAMMiB,
		DiskGiB:      spec.DiskGiB,
		VCPUs:        spec.VCPUs,
		EphemeralGiB: spec.EphemeralGiB,
		SwapMiB:      spec.SwapMiB,
		Public:       spec.Public,
		RxTxFactor:   spec.RxTxFactor,
	}
	s.flavors.records = append(s.flavors.records, &flavorRecord{
		flavor: flavor, internalID: s.flavors.nextID, extraSpecs: map[string]string{},
	})
	s.flavors.nextID++
	return cloneFlavor(flavor), nil
}

func (s *Service) UpdateFlavorDescription(
	access FlavorAccess, flavorID string, description *string,
) (domain.Flavor, error) {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return domain.Flavor{}, err
	}
	if !sameText(record.flavor.Description, description) {
		record.updatedAt = s.now().UTC().Truncate(time.Second)
	}
	record.flavor.Description = cloneText(description)
	return cloneFlavor(record.flavor), nil
}

func (s *Service) DeleteFlavor(flavorID string) error {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	index := slices.IndexFunc(s.flavors.records, func(record *flavorRecord) bool {
		return record.flavor.ID == flavorID
	})
	if index < 0 {
		return flavorNotFound(flavorID)
	}
	s.flavors.records = slices.Delete(s.flavors.records, index, index+1)
	return nil
}

func (s *Service) FlavorProjects(access FlavorAccess, flavorID string) ([]string, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return nil, err
	}
	if record.flavor.Public {
		return nil, &FlavorError{kind: ErrFlavorNotFound, message: "Access list not available for public flavors."}
	}
	return slices.Clone(record.projects), nil
}

func (s *Service) AddFlavorAccess(
	access FlavorAccess, flavorID, projectID string, refusePublic bool,
) ([]string, error) {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return nil, err
	}
	if refusePublic && record.flavor.Public {
		return nil, &FlavorError{kind: ErrFlavorConflict, message: "Can not add access to a public flavor."}
	}
	if slices.Contains(record.projects, projectID) {
		return nil, &FlavorError{kind: ErrFlavorConflict, message: fmt.Sprintf(
			"Flavor access already exists for flavor %d and project %s combination.", record.internalID, projectID)}
	}
	record.projects = append(record.projects, projectID)
	return slices.Clone(record.projects), nil
}

func (s *Service) RemoveFlavorAccess(access FlavorAccess, flavorID, projectID string) ([]string, error) {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return nil, err
	}
	index := slices.Index(record.projects, projectID)
	if index < 0 {
		return nil, &FlavorError{kind: ErrFlavorNotFound, message: fmt.Sprintf(
			"Flavor access not found for %d / %s combination.", record.internalID, projectID)}
	}
	record.projects = slices.Delete(record.projects, index, index+1)
	return slices.Clone(record.projects), nil
}

func (s *Service) FlavorExtraSpecs(access FlavorAccess, flavorID string) (map[string]string, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return nil, err
	}
	return maps.Clone(record.extraSpecs), nil
}

func (s *Service) MergeFlavorExtraSpecs(access FlavorAccess, flavorID string, specs map[string]string) error {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return err
	}
	maps.Copy(record.extraSpecs, specs)
	return nil
}

func (s *Service) DeleteFlavorExtraSpec(access FlavorAccess, flavorID, key string) error {
	s.flavors.mu.Lock()
	defer s.flavors.mu.Unlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return err
	}
	if _, ok := record.extraSpecs[key]; !ok {
		return &FlavorError{kind: ErrFlavorNotFound, message: fmt.Sprintf(
			"Flavor %s has no extra specs with key %s.", flavorID, key)}
	}
	delete(record.extraSpecs, key)
	return nil
}

// findInstanceFlavor copies what a server keeps of its flavor. A request reads
// it once, because the flavor may be deleted before a held action finishes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4631-L4637
func (s *Service) findInstanceFlavor(access FlavorAccess, flavorID string) (domain.InstanceFlavor, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	record, err := s.flavors.visible(access, flavorID)
	if err != nil {
		return domain.InstanceFlavor{}, err
	}
	return domain.InstanceFlavor{
		Flavor: cloneFlavor(record.flavor), InternalID: record.internalID, ExtraSpecs: maps.Clone(record.extraSpecs),
	}, nil
}

func cloneInstanceFlavor(flavor domain.InstanceFlavor) domain.InstanceFlavor {
	flavor.Flavor = cloneFlavor(flavor.Flavor)
	flavor.ExtraSpecs = maps.Clone(flavor.ExtraSpecs)
	return flavor
}

func (s *Service) flavorExists(flavorID string) bool {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	return s.flavors.find(flavorID) != nil
}

func (c *flavorCatalog) find(flavorID string) *flavorRecord {
	for _, record := range c.records {
		if record.flavor.ID == flavorID {
			return record
		}
	}
	return nil
}

func (c *flavorCatalog) visible(access FlavorAccess, flavorID string) (*flavorRecord, error) {
	record := c.find(flavorID)
	if record == nil || !access.sees(record) {
		return nil, flavorNotFound(flavorID)
	}
	return record, nil
}

func cloneFlavor(flavor domain.Flavor) domain.Flavor {
	flavor.Description = cloneText(flavor.Description)
	return flavor
}

func cloneText(text *string) *string {
	if text == nil {
		return nil
	}
	copied := *text
	return &copied
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// fixtureFlavors lists the flavors that DevStack creates.
//
// https://github.com/openstack/devstack/blob/42fbe37595cf9f2a2f8d16b4ec02cd44e54c1f61/lib/nova
func fixtureFlavors() []domain.Flavor {
	flavors := []domain.Flavor{
		{ID: FixtureFlavorID, Name: "m1.tiny", RAMMiB: 512, DiskGiB: 1, VCPUs: 1},
		{ID: FixtureSmallFlavorID, Name: "m1.small", RAMMiB: 2048, DiskGiB: 20, VCPUs: 1},
		{ID: "3", Name: "m1.medium", RAMMiB: 4096, DiskGiB: 40, VCPUs: 2},
		{ID: "4", Name: "m1.large", RAMMiB: 8192, DiskGiB: 80, VCPUs: 4},
		{ID: "5", Name: "m1.xlarge", RAMMiB: 16384, DiskGiB: 160, VCPUs: 8},
		{ID: "c1", Name: "cirros256", RAMMiB: 256, DiskGiB: 1, VCPUs: 1},
		{ID: "d1", Name: "ds512M", RAMMiB: 512, DiskGiB: 5, VCPUs: 1},
		{ID: "d2", Name: "ds1G", RAMMiB: 1024, DiskGiB: 10, VCPUs: 1},
		{ID: "d3", Name: "ds2G", RAMMiB: 2048, DiskGiB: 10, VCPUs: 2},
		{ID: "d4", Name: "ds4G", RAMMiB: 4096, DiskGiB: 20, VCPUs: 4},
	}
	for i := range flavors {
		flavors[i].Public = true
		flavors[i].RxTxFactor = 1
	}
	return flavors
}
