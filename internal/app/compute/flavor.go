package compute

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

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
}

type flavorCatalog struct {
	mu      sync.RWMutex
	records []*flavorRecord
	retired map[string]*flavorRecord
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
	c.retired = map[string]*flavorRecord{}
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

func (s *Service) GetFlavor(flavorID string) (domain.Flavor, error) {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	if record := s.flavors.find(flavorID); record != nil {
		return cloneFlavor(record.flavor), nil
	}
	if record, ok := s.flavors.retired[flavorID]; ok {
		return cloneFlavor(record.flavor), nil
	}
	return domain.Flavor{}, flavorNotFound(flavorID)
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

func (s *Service) ListFlavors(access FlavorAccess, filter FlavorFilter) []domain.Flavor {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	flavors := []domain.Flavor{}
	for _, record := range s.flavors.sorted() {
		flavor := record.flavor
		if !access.sees(record) || flavor.RAMMiB < filter.MinRAM || flavor.DiskGiB < filter.MinDisk ||
			(filter.EnabledOnly && flavor.Disabled) {
			continue
		}
		if filter.Public != nil {
			granted := access.ProjectID != "" && slices.Contains(record.projects, access.ProjectID)
			if (*filter.Public && !flavor.Public && !granted) || (!*filter.Public && flavor.Public) {
				continue
			}
		}
		flavors = append(flavors, cloneFlavor(flavor))
	}
	return flavors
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
	s.flavors.retired[flavorID] = s.flavors.records[index]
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

func (s *Service) instanceFlavor(flavorID string) domain.InstanceFlavor {
	s.flavors.mu.RLock()
	defer s.flavors.mu.RUnlock()

	if record := s.flavors.find(flavorID); record != nil {
		return domain.InstanceFlavor{
			Flavor: cloneFlavor(record.flavor), InternalID: record.internalID, ExtraSpecs: maps.Clone(record.extraSpecs),
		}
	}
	if record, ok := s.flavors.retired[flavorID]; ok {
		return domain.InstanceFlavor{Flavor: cloneFlavor(record.flavor), InternalID: record.internalID}
	}
	return domain.InstanceFlavor{}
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

func (c *flavorCatalog) sorted() []*flavorRecord {
	return slices.SortedFunc(slices.Values(c.records), func(a, b *flavorRecord) int {
		return cmp.Or(strings.Compare(a.flavor.ID, b.flavor.ID), cmp.Compare(a.internalID, b.internalID))
	})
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

func fixtureFlavors() []domain.Flavor {
	return []domain.Flavor{
		{
			ID:         FixtureFlavorID,
			Name:       "m1.tiny",
			RAMMiB:     512,
			DiskGiB:    1,
			VCPUs:      1,
			Public:     true,
			RxTxFactor: 1,
		},
		{
			ID:         FixtureSmallFlavorID,
			Name:       "m1.small",
			RAMMiB:     2048,
			DiskGiB:    20,
			VCPUs:      1,
			Public:     true,
			RxTxFactor: 1,
		},
	}
}
