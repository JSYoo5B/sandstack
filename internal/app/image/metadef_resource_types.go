package image

import (
	"slices"
	"time"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type MetadefAssociationFields struct {
	Name             string
	Prefix           *string
	PropertiesTarget *string
}

func (s *Service) ListMetadefResourceTypes(caller Caller) ([]domain.MetadefResourceType, error) {
	access := authorize(caller)
	own := policy.Target{"project_id": access.projectID}
	if err := access.enforceNamespace("list_metadef_resource_types", own); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	return slices.Clone(s.resourceTypes), nil
}

func (s *Service) ListMetadefAssociations(
	caller Caller, name string,
) ([]domain.MetadefResourceTypeAssociation, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.storedNamespace(access, name)
	if err != nil {
		return nil, hiddenNamespace(name)
	}
	target := access.namespaceTarget(namespace)
	if err := access.enforceNamespace("list_metadef_resource_types", target); err != nil {
		return nil, err
	}
	if !access.allowed("get_metadef_resource_type", target) {
		return nil, nil
	}
	return slices.Clone(namespace.Associations), nil
}

func (s *Service) CreateMetadefAssociation(
	caller Caller, name string, fields MetadefAssociationFields,
) (domain.MetadefResourceTypeAssociation, error) {
	access := authorize(caller)
	var none domain.MetadefResourceTypeAssociation
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.storedNamespace(access, name)
	if err != nil {
		return none, hiddenNamespace(name)
	}
	target := access.namespaceTarget(namespace)
	if err := access.enforceNamespace("add_metadef_resource_type_association", target); err != nil {
		return none, err
	}
	known := slices.ContainsFunc(s.resourceTypes, func(resourceType domain.MetadefResourceType) bool {
		return resourceType.Name == fields.Name
	})
	taken := associationIndex(namespace, fields.Name) >= 0
	namespace.Associations = slices.Clip(namespace.Associations)
	if err := s.associate(&namespace, fields, known, taken); err != nil {
		return none, err
	}
	s.namespaces[name] = namespace
	return namespace.Associations[len(namespace.Associations)-1], nil
}

func (s *Service) DeleteMetadefAssociation(caller Caller, name, resourceType string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.storedNamespace(access, name)
	if err != nil {
		return hiddenNamespace(name)
	}
	target := access.namespaceTarget(namespace)
	if err := access.enforceNamespace("remove_metadef_resource_type_association", target); err != nil {
		return err
	}
	index := associationIndex(namespace, resourceType)
	if index < 0 {
		return &MetadefError{
			Kind: MetadefNotFound, Message: "Failed to find resource type " + resourceType + " to delete",
		}
	}
	if namespace.Protected {
		return &MetadefError{
			Kind: MetadefForbidden,
			Message: "Metadata definition resource-type-association " + resourceType +
				" is protected and cannot be deleted.",
		}
	}
	namespace.Associations = slices.Delete(slices.Clone(namespace.Associations), index, index+1)
	s.namespaces[name] = namespace
	return nil
}

// associate appends in place. known tells whether the resource type exists, and
// taken whether the namespace has it already.
func (s *Service) associate(
	namespace *domain.MetadefNamespace, fields MetadefAssociationFields, known, taken bool,
) error {
	created := s.now().UTC().Truncate(time.Second)
	if !known {
		s.resourceTypes = append(s.resourceTypes, domain.MetadefResourceType{
			Name: fields.Name, CreatedAt: created, UpdatedAt: created,
		})
	}
	if taken {
		return &MetadefError{
			Kind: MetadefConflict,
			Message: "The metadata definition resource-type association of resource-type=" + fields.Name +
				" to namespace=" + namespace.Namespace + " already exists.",
		}
	}
	namespace.Associations = append(namespace.Associations, domain.MetadefResourceTypeAssociation{
		Name:             fields.Name,
		Prefix:           fields.Prefix,
		PropertiesTarget: fields.PropertiesTarget,
		CreatedAt:        created,
		UpdatedAt:        created,
	})
	return nil
}

func associationIndex(namespace domain.MetadefNamespace, resourceType string) int {
	return slices.IndexFunc(namespace.Associations, func(association domain.MetadefResourceTypeAssociation) bool {
		return association.Name == resourceType
	})
}

func associated(namespace domain.MetadefNamespace, resourceTypes []string) bool {
	return slices.ContainsFunc(resourceTypes, func(resourceType string) bool {
		return associationIndex(namespace, resourceType) >= 0
	})
}

func (s *Service) anyAssociated(resourceTypes []string) bool {
	for _, namespace := range s.namespaces {
		if associated(namespace, resourceTypes) {
			return true
		}
	}
	return false
}

func namespaceSnapshot(namespace domain.MetadefNamespace) domain.MetadefNamespace {
	namespace.Associations = slices.Clone(namespace.Associations)
	namespace.Properties = slices.Clone(namespace.Properties)
	namespace.Objects = slices.Clone(namespace.Objects)
	namespace.Tags = slices.Clone(namespace.Tags)
	return namespace
}
