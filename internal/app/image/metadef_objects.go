package image

import (
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type MetadefObjectFields struct {
	Name            string
	Description     *string
	Required        []string
	Properties      []MetadefPropertyFields
	Unconstructible bool
}

func (s *Service) objectNamespace(access access, name, action string) (domain.MetadefNamespace, error) {
	namespace, err := s.storedNamespace(access, name)
	if refusal, ok := err.(*MetadefError); ok && refusal.Kind == MetadefForbidden {
		return namespace, hiddenNamespace(name)
	}
	if err != nil {
		return namespace, err
	}
	return namespace, access.enforceNamespace(action, access.namespaceTarget(namespace))
}

func (s *Service) ListMetadefObjects(caller Caller, namespaceName string) ([]domain.MetadefObject, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.objectNamespace(access, namespaceName, "get_metadef_objects")
	if err != nil || !access.allowed("get_metadef_object", access.namespaceTarget(namespace)) {
		return nil, err
	}
	return slices.Clone(namespace.Objects), nil
}

func (s *Service) GetMetadefObject(caller Caller, namespaceName, name string) (domain.MetadefObject, error) {
	access := authorize(caller)
	var none domain.MetadefObject
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.objectNamespace(access, namespaceName, "get_metadef_object")
	if err != nil {
		return none, err
	}
	index := objectIndex(namespace, name)
	if index < 0 {
		return none, objectNotFound(name)
	}
	return namespace.Objects[index], nil
}

func (s *Service) CreateMetadefObject(
	caller Caller, namespaceName string, fields MetadefObjectFields,
) (domain.MetadefObject, error) {
	access := authorize(caller)
	var none domain.MetadefObject
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.objectNamespace(access, namespaceName, "add_metadef_object")
	if err != nil {
		return none, err
	}
	taken := objectIndex(namespace, fields.Name) >= 0
	namespace.Objects = slices.Clip(namespace.Objects)
	if err := s.addObject(&namespace, fields, "Couldn't create metadata object: ", taken); err != nil {
		return none, err
	}
	s.namespaces[namespaceName] = namespace
	return namespace.Objects[len(namespace.Objects)-1], nil
}

func (s *Service) UpdateMetadefObject(
	caller Caller, namespaceName, name string, fields MetadefObjectFields,
) (domain.MetadefObject, error) {
	access := authorize(caller)
	var none domain.MetadefObject
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.objectNamespace(access, namespaceName, "modify_metadef_object")
	if err != nil {
		return none, err
	}
	index := objectIndex(namespace, name)
	if index < 0 {
		return none, objectNotFound(name)
	}
	if err := checkObjectText(fields, "Couldn't update metadata object: "); err != nil {
		return none, err
	}
	if other := objectIndex(namespace, fields.Name); other >= 0 && other != index {
		return none, &MetadefError{
			Kind: MetadefConflict,
			Message: "Invalid update. It would result in a duplicate metadata definition object with the " +
				"same name=" + fields.Name + " in namespace=" + namespaceName + ".",
		}
	}
	current := namespace.Objects[index]
	updated := objectFrom(fields)
	updated.ID, updated.CreatedAt, updated.UpdatedAt = current.ID, current.CreatedAt, current.UpdatedAt
	response := updated
	if !sameObject(current, updated) {
		updated.UpdatedAt = s.now().UTC().Truncate(time.Second)
	}
	namespace.Objects = slices.Clone(namespace.Objects)
	namespace.Objects[index] = updated
	s.namespaces[namespaceName] = namespace
	return response, nil
}

func (s *Service) DeleteMetadefObject(caller Caller, namespaceName, name string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.objectNamespace(access, namespaceName, "delete_metadef_object")
	if err != nil {
		return err
	}
	index := objectIndex(namespace, name)
	if index < 0 {
		return objectNotFound(name)
	}
	if namespace.Protected {
		return &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Metadata definition object " + name + " is protected and cannot be deleted.",
		}
	}
	namespace.Objects = slices.Delete(slices.Clone(namespace.Objects), index, index+1)
	s.namespaces[namespaceName] = namespace
	return nil
}

func (s *Service) DeleteMetadefObjects(caller Caller, namespaceName string) error {
	return s.deleteMetadefContent(caller, namespaceName,
		func(namespace *domain.MetadefNamespace) { namespace.Objects = nil })
}

// addObject appends in place. taken tells whether the namespace has the name.
func (s *Service) addObject(
	namespace *domain.MetadefNamespace, fields MetadefObjectFields, refusal string, taken bool,
) error {
	if fields.Unconstructible {
		return &MetadefError{Kind: MetadefUnavailable, Message: "Unable to create the metadata object."}
	}
	if err := checkObjectText(fields, refusal); err != nil {
		return err
	}
	if taken {
		return &MetadefError{
			Kind: MetadefConflict,
			Message: "A metadata definition object with name=" + fields.Name +
				" already exists in namespace=" + namespace.Namespace + ".",
		}
	}
	object := objectFrom(fields)
	s.metadefSequence++
	object.ID = s.metadefSequence
	object.CreatedAt = s.now().UTC().Truncate(time.Second)
	object.UpdatedAt = object.CreatedAt
	namespace.Objects = append(namespace.Objects, object)
	return nil
}

func objectFrom(fields MetadefObjectFields) domain.MetadefObject {
	object := domain.MetadefObject{Name: fields.Name, Description: fields.Description}
	if joined := strings.Join(fields.Required, ","); joined != "" {
		object.Required = strings.Split(joined, ",")
	}
	for _, property := range fields.Properties {
		object.Properties = append(object.Properties,
			domain.MetadefProperty{Name: property.Name, Schema: property.Schema})
	}
	return object
}

func sameObject(a, b domain.MetadefObject) bool {
	return a.Name == b.Name && compareNullable(a.Description, b.Description) == 0 &&
		slices.Equal(a.Required, b.Required) &&
		slices.EqualFunc(a.Properties, b.Properties, func(x, y domain.MetadefProperty) bool {
			return x.Name == y.Name && reflect.DeepEqual(x.Schema, y.Schema)
		})
}

func checkObjectText(fields MetadefObjectFields, refusal string) error {
	refuse := func(message string) error {
		return &MetadefError{Kind: MetadefInvalid, Message: message}
	}
	if slices.ContainsFunc(fields.Properties, func(property MetadefPropertyFields) bool {
		return property.Undecodable
	}) {
		return refuse(UndecodableRequest)
	}
	required := strings.Join(fields.Required, ",")
	for _, text := range []struct {
		field string
		value *string
	}{{"Name", &fields.Name}, {"Required", &required}, {"Description", fields.Description}} {
		if text.value != nil && strings.ContainsFunc(*text.value, func(r rune) bool {
			return utf8.RuneLen(r) == 4
		}) {
			return refuse(refusal + fourByteError{field: text.field}.Error())
		}
	}
	for _, property := range fields.Properties {
		property.Name = ""
		if err := checkPropertyText(property, refusal); err != nil {
			return err
		}
	}
	return nil
}

func objectIndex(namespace domain.MetadefNamespace, name string) int {
	return slices.IndexFunc(namespace.Objects, func(object domain.MetadefObject) bool {
		return object.Name == name
	})
}

func objectNotFound(name string) error {
	return &MetadefError{Kind: MetadefNotFound, Message: "Could not find metadata object " + name}
}
