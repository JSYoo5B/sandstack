package volume

import (
	"errors"
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/uuids"
)

const (
	// DefaultCGSnapshotGroupTypeName is the group type Cinder's initial
	// migration creates and reserves for consistency group migration.
	DefaultCGSnapshotGroupTypeName = "default_cgsnapshot_type"
	defaultCGSnapshotGroupTypeID   = "8a3f5c2e-6b1d-4e9a-b7c4-2d5e8f1a9c63"
)

var (
	ErrGroupTypeNotFound = errors.New("group type not found")
	ErrGroupNotFound     = errors.New("group not found")
)

var fixtureGroupTypes = []domain.GroupType{
	{
		ID:          defaultCGSnapshotGroupTypeID,
		Name:        DefaultCGSnapshotGroupTypeName,
		Description: "Default group type for migrating cgsnapshot",
		Public:      true,
		Specs:       map[string]string{"consistent_group_snapshot_enabled": "<is> True"},
	},
}

// GroupTypeNotFoundError names the missing group type as the request did.
type GroupTypeNotFoundError struct {
	Selector string
	ByName   bool
}

func (e GroupTypeNotFoundError) Error() string { return ErrGroupTypeNotFound.Error() }

func (e GroupTypeNotFoundError) Is(target error) bool { return target == ErrGroupTypeNotFound }

// VolumeTypeNotFoundError names the missing volume type as the request did.
type VolumeTypeNotFoundError struct {
	Selector string
	ByName   bool
}

func (e VolumeTypeNotFoundError) Error() string { return ErrVolumeTypeNotFound.Error() }

func (e VolumeTypeNotFoundError) Is(target error) bool { return target == ErrVolumeTypeNotFound }

// ReservedGroupTypeError reports a group type kept for consistency group migration.
type ReservedGroupTypeError struct {
	ID string
}

func (e ReservedGroupTypeError) Error() string { return "group type is reserved" }

// DefaultCGSnapshotGroupTypeID is the type of every consistency group.
func (s *Service) DefaultCGSnapshotGroupTypeID() string { return defaultCGSnapshotGroupTypeID }

// ListGroupTypes returns the public group types visible to project members.
func (s *Service) ListGroupTypes() []domain.GroupType {
	types := make([]domain.GroupType, len(fixtureGroupTypes))
	for i, groupType := range fixtureGroupTypes {
		types[i] = cloneGroupType(groupType)
	}
	return types
}

// GetGroupType resolves a group type by ID.
func (s *Service) GetGroupType(id string) (domain.GroupType, error) {
	for _, groupType := range fixtureGroupTypes {
		if groupType.ID == id {
			return cloneGroupType(groupType), nil
		}
	}
	return domain.GroupType{}, GroupTypeNotFoundError{Selector: id}
}

// ValidateGroupCreate returns the error Cinder reports for a group create request.
func (s *Service) ValidateGroupCreate(groupType string, volumeTypes []string) error {
	typeID := groupType
	if !uuids.IsLike(groupType) {
		found, ok := findGroupTypeByName(groupType)
		if !ok {
			return GroupTypeNotFoundError{Selector: groupType, ByName: true}
		}
		typeID = found.ID
	}
	if typeID == defaultCGSnapshotGroupTypeID {
		return ReservedGroupTypeError{ID: typeID}
	}
	for _, selector := range volumeTypes {
		if _, ok := s.findVolumeType(selector); !ok {
			return VolumeTypeNotFoundError{Selector: selector, ByName: !uuids.IsLike(selector)}
		}
	}
	return GroupTypeNotFoundError{Selector: typeID}
}

func findGroupTypeByName(name string) (domain.GroupType, bool) {
	for _, groupType := range fixtureGroupTypes {
		if groupType.Name == name {
			return groupType, true
		}
	}
	return domain.GroupType{}, false
}

func cloneGroupType(groupType domain.GroupType) domain.GroupType {
	groupType.Specs = maps.Clone(groupType.Specs)
	return groupType
}
