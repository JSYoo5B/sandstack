package image

import (
	"slices"
	"strings"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type MetadefContent struct {
	Associations []MetadefAssociationFields
	Properties   []MetadefPropertyFields
	Objects      []MetadefObjectFields
	Tags         []string
}

type MetadefPropertyFields struct {
	Name        string
	Schema      map[string]any
	Undecodable bool
}

const UndecodableRequest = "Error decoding your request. Either the URL or the request body " +
	"contained characters that could not be decoded by Glance"

var metadefPropertyTextOrder = []string{"name", "type", "title", "description", "default", "pattern"}

func (s *Service) readableNamespace(
	access access, name, action string,
) (domain.MetadefNamespace, error) {
	namespace, err := s.storedNamespace(access, name)
	if err != nil {
		return namespace, hiddenNamespace(name)
	}
	return namespace, access.enforceNamespace(action, access.namespaceTarget(namespace))
}

func (s *Service) ListMetadefProperties(caller Caller, namespaceName string) ([]domain.MetadefProperty, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.readableNamespace(access, namespaceName, "get_metadef_properties")
	if err != nil {
		return nil, err
	}
	return slices.Clone(namespace.Properties), nil
}

type MetadefPropertyLookup struct {
	ResourceType  string
	UnusableQuery bool
}

func (s *Service) GetMetadefProperty(
	caller Caller, namespaceName, name string, lookup MetadefPropertyLookup,
) (domain.MetadefProperty, error) {
	access := authorize(caller)
	var none domain.MetadefProperty
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.readableNamespace(access, namespaceName, "get_metadef_property")
	if err != nil {
		return none, err
	}
	if lookup.UnusableQuery {
		return none, &MetadefError{Kind: MetadefUnavailable, Message: "Unable to show the metadata property."}
	}
	if lookup.ResourceType != "" {
		name, err = s.unprefixed(access, namespace, name, lookup.ResourceType)
		if err != nil {
			return none, err
		}
	}
	index := propertyIndex(namespace, name)
	if index < 0 {
		return none, propertyNotFound(name)
	}
	return namespace.Properties[index], nil
}

func (s *Service) unprefixed(
	access access, namespace domain.MetadefNamespace, name, resourceType string,
) (string, error) {
	target := access.namespaceTarget(namespace)
	if err := access.enforceNamespace("get_metadef_resource_type", target); err != nil {
		return "", err
	}
	missing := func(message string) (string, error) {
		return "", &MetadefError{Kind: MetadefNotFound, Message: message}
	}
	known := func(candidate domain.MetadefResourceType) bool { return candidate.Name == resourceType }
	if !slices.ContainsFunc(s.resourceTypes, known) {
		return missing("The metadata definition resource-type with name=" + resourceType + ", was not found.")
	}
	index := associationIndex(namespace, resourceType)
	if index < 0 {
		return missing("The metadata definition resource-type association of resource-type=" + resourceType +
			" to namespace=" + namespace.Namespace + ", was not found.")
	}
	prefix, shown := "", "None"
	if stored := namespace.Associations[index].Prefix; stored != nil {
		prefix, shown = *stored, *stored
	}
	if prefix == "" || !strings.HasPrefix(name, prefix) {
		return missing("Property " + name + " does not start with the expected resource type association " +
			"prefix of '" + shown + "'.")
	}
	return name[len(prefix):], nil
}

func (s *Service) CreateMetadefProperty(
	caller Caller, namespaceName string, fields MetadefPropertyFields,
) (domain.MetadefProperty, error) {
	access := authorize(caller)
	var none domain.MetadefProperty
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "add_metadef_property")
	if err != nil {
		return none, err
	}
	taken := propertyIndex(namespace, fields.Name) >= 0
	namespace.Properties = slices.Clip(namespace.Properties)
	if err := addProperty(&namespace, fields, "Couldn't create metadata property: ", taken); err != nil {
		return none, err
	}
	s.namespaces[namespaceName] = namespace
	return namespace.Properties[len(namespace.Properties)-1], nil
}

func (s *Service) UpdateMetadefProperty(
	caller Caller, namespaceName, name string, fields MetadefPropertyFields,
) (domain.MetadefProperty, error) {
	access := authorize(caller)
	var none domain.MetadefProperty
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "modify_metadef_property")
	if err != nil {
		return none, err
	}
	index := propertyIndex(namespace, name)
	if index < 0 {
		return none, propertyNotFound(name)
	}
	if err := checkPropertyText(fields, "Couldn't update metadata property: "); err != nil {
		return none, err
	}
	if other := propertyIndex(namespace, fields.Name); other >= 0 && other != index {
		return none, &MetadefError{
			Kind: MetadefConflict,
			Message: "Invalid update. It would result in a duplicate metadata definition property with the " +
				"same name=" + fields.Name + " in namespace=" + namespaceName + ".",
		}
	}
	namespace.Properties = slices.Clone(namespace.Properties)
	namespace.Properties[index] = domain.MetadefProperty{Name: fields.Name, Schema: fields.Schema}
	s.namespaces[namespaceName] = namespace
	return namespace.Properties[index], nil
}

func (s *Service) DeleteMetadefProperty(caller Caller, namespaceName, name string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "remove_metadef_property")
	if err != nil {
		return err
	}
	index := propertyIndex(namespace, name)
	if index < 0 {
		return propertyNotFound(name)
	}
	if namespace.Protected {
		return &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Metadata definition property " + name + " is protected and cannot be deleted.",
		}
	}
	namespace.Properties = slices.Delete(slices.Clone(namespace.Properties), index, index+1)
	s.namespaces[namespaceName] = namespace
	return nil
}

func (s *Service) DeleteMetadefProperties(caller Caller, namespaceName string) error {
	return s.deleteMetadefContent(caller, namespaceName,
		func(namespace *domain.MetadefNamespace) { namespace.Properties = nil })
}

func (s *Service) deleteMetadefContent(
	caller Caller, namespaceName string, remove func(*domain.MetadefNamespace), extraRules ...string,
) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "delete_metadef_namespace")
	if err != nil {
		return err
	}
	for _, action := range extraRules {
		if err := access.enforceNamespace(action, access.namespaceTarget(namespace)); err != nil {
			return err
		}
	}
	if namespace.Protected {
		return &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Metadata definition namespace " + namespaceName + " is protected and cannot be deleted.",
		}
	}
	remove(&namespace)
	s.namespaces[namespaceName] = namespace
	return nil
}

// addProperty appends in place. taken tells whether the namespace has the name.
func addProperty(
	namespace *domain.MetadefNamespace, fields MetadefPropertyFields, refusal string, taken bool,
) error {
	if err := checkPropertyText(fields, refusal); err != nil {
		return err
	}
	if taken {
		return &MetadefError{
			Kind: MetadefConflict,
			Message: "A metadata definition property with name=" + fields.Name +
				" already exists in namespace=" + namespace.Namespace + ".",
		}
	}
	namespace.Properties = append(namespace.Properties,
		domain.MetadefProperty{Name: fields.Name, Schema: fields.Schema})
	return nil
}

func checkPropertyText(fields MetadefPropertyFields, refusal string) error {
	refuse := func(message string) error {
		return &MetadefError{Kind: MetadefInvalid, Message: message}
	}
	if fields.Undecodable {
		return refuse(UndecodableRequest)
	}
	fourBytes := func(value any) bool {
		text, ok := value.(string)
		return ok && strings.ContainsFunc(text, func(r rune) bool { return utf8.RuneLen(r) == 4 })
	}
	if fourBytes(fields.Name) {
		return refuse(refusal + fourByteError{field: "Name"}.Error())
	}
	for _, key := range metadefPropertyTextOrder {
		if fourBytes(fields.Schema[key]) {
			title := strings.ToUpper(key[:1]) + key[1:]
			return refuse(refusal + fourByteError{field: title}.Error())
		}
	}
	if items, ok := fields.Schema["items"].(map[string]any); ok && fourBytes(items["type"]) {
		return refuse(refusal + fourByteError{field: "Type"}.Error())
	}
	return nil
}

func propertyIndex(namespace domain.MetadefNamespace, name string) int {
	return slices.IndexFunc(namespace.Properties, func(property domain.MetadefProperty) bool {
		return property.Name == name
	})
}

func propertyNotFound(name string) error {
	return &MetadefError{Kind: MetadefNotFound, Message: "Could not find property " + name}
}
