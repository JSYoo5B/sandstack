package image

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type MetadefErrorKind int

const (
	MetadefNotFound MetadefErrorKind = iota + 1
	MetadefForbidden
	MetadefConflict
	MetadefInvalid
	MetadefUnavailable
)

type MetadefError struct {
	Kind    MetadefErrorKind
	Message string
}

func (e *MetadefError) Error() string { return e.Message }

type MetadefNamespaceFields struct {
	Namespace   string
	DisplayName *string
	Description *string
	Visibility  *string
	Protected   *bool
	Owner       *string
}

type MetadefNamespaceQuery struct {
	Marker        *string
	Limit         int
	SortKey       string
	SortDir       string
	Visibility    *string
	ResourceTypes []string
}

type MetadefNamespacePage struct {
	Namespaces []domain.MetadefNamespace
	NextMarker string
}

func (a access) enforceNamespace(action string, target policy.Target) error {
	if a.allowed(action, target) {
		return nil
	}
	if action == "get_metadef_namespace" || !a.allowed("get_metadef_namespace", target) {
		return ErrImageConcealed
	}
	return &ForbiddenError{Action: action}
}

func (a access) namespaceTarget(namespace domain.MetadefNamespace) policy.Target {
	return policy.Target{"project_id": namespace.Owner, "visibility": namespace.Visibility}
}

func (a access) seesNamespace(namespace domain.MetadefNamespace) bool {
	return a.admin || namespace.Visibility == domain.VisibilityPublic || namespace.Owner == a.projectID
}

func (s *Service) storedNamespace(access access, name string) (domain.MetadefNamespace, error) {
	namespace, found := s.namespaces[name]
	if !found {
		return namespace, &MetadefError{
			Kind: MetadefNotFound, Message: "Metadata definition namespace=" + name + " was not found.",
		}
	}
	if !access.seesNamespace(namespace) {
		return namespace, &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Forbidding request, metadata definition namespace=" + name + " is not visible.",
		}
	}
	return namespace, nil
}

func (s *Service) ListMetadefNamespaces(
	caller Caller, query MetadefNamespaceQuery,
) (MetadefNamespacePage, error) {
	access := authorize(caller)
	var page MetadefNamespacePage
	own := policy.Target{"project_id": access.projectID}
	for _, action := range []string{"get_metadef_namespaces", "list_metadef_resource_types"} {
		if err := access.enforceNamespace(action, own); err != nil {
			return page, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var marker *domain.MetadefNamespace
	if query.Marker != nil && *query.Marker != "" {
		namespace, err := s.storedNamespace(access, *query.Marker)
		if err != nil {
			return page, err
		}
		marker = &namespace
	}
	if query.ResourceTypes != nil && !s.anyAssociated(query.ResourceTypes) {
		return page, nil
	}
	if query.Marker != nil && *query.Marker == "" {
		return page, &MetadefError{
			Kind: MetadefNotFound, Message: "Metadata definition namespace not found for id=",
		}
	}
	compare, known := namespaceOrder(query.SortKey)
	if !known {
		return page, &MetadefError{Kind: MetadefUnavailable, Message: "invalid sort key"}
	}
	if query.SortDir == "desc" {
		ascending := compare
		compare = func(a, b domain.MetadefNamespace) int { return ascending(b, a) }
	}
	var listed []domain.MetadefNamespace
	for _, namespace := range s.namespaces {
		if !access.seesNamespace(namespace) ||
			query.Visibility != nil && namespace.Visibility != *query.Visibility ||
			query.ResourceTypes != nil && !associated(namespace, query.ResourceTypes) ||
			marker != nil && compare(namespace, *marker) <= 0 {
			continue
		}
		listed = append(listed, namespaceSnapshot(namespace))
	}
	slices.SortFunc(listed, compare)
	listed = listed[:min(len(listed), query.Limit)]
	if len(listed) != 0 && len(listed) == query.Limit {
		page.NextMarker = listed[len(listed)-1].Namespace
	}
	page.Namespaces = listed
	return page, nil
}

type namespaceComparison = func(a, b domain.MetadefNamespace) int

func namespaceOrder(sortKey string) (namespaceComparison, bool) {
	created := func(a, b domain.MetadefNamespace) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	}
	var primary namespaceComparison
	switch sortKey {
	case "created_at", "id":
		return created, true
	case "namespace":
		primary = func(a, b domain.MetadefNamespace) int { return strings.Compare(a.Namespace, b.Namespace) }
	case "display_name":
		primary = func(a, b domain.MetadefNamespace) int { return compareNullable(a.DisplayName, b.DisplayName) }
	case "description":
		primary = func(a, b domain.MetadefNamespace) int { return compareNullable(a.Description, b.Description) }
	case "visibility":
		primary = func(a, b domain.MetadefNamespace) int { return strings.Compare(a.Visibility, b.Visibility) }
	case "protected":
		primary = func(a, b domain.MetadefNamespace) int {
			return strings.Compare(strconv.FormatBool(a.Protected), strconv.FormatBool(b.Protected))
		}
	case "owner":
		primary = func(a, b domain.MetadefNamespace) int { return strings.Compare(a.Owner, b.Owner) }
	case "updated_at":
		primary = func(a, b domain.MetadefNamespace) int { return a.UpdatedAt.Compare(b.UpdatedAt) }
	default:
		return nil, false
	}
	return func(a, b domain.MetadefNamespace) int { return cmp.Or(primary(a, b), created(a, b)) }, true
}

func compareNullable(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return strings.Compare(*a, *b)
}

func (s *Service) GetMetadefNamespace(caller Caller, name string) (domain.MetadefNamespace, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.storedNamespace(access, name)
	if refusal, ok := err.(*MetadefError); ok && refusal.Kind == MetadefForbidden {
		return namespace, ErrImageConcealed
	}
	if err != nil {
		return namespace, err
	}
	target := access.namespaceTarget(namespace)
	for _, action := range []string{"get_metadef_namespace", "list_metadef_resource_types",
		"get_metadef_objects", "get_metadef_properties",
		"get_metadef_tags"} {
		if err := access.enforceNamespace(action, target); err != nil {
			return domain.MetadefNamespace{}, err
		}
	}
	return namespaceSnapshot(namespace), nil
}

func (s *Service) CreateMetadefNamespace(
	caller Caller, fields MetadefNamespaceFields, content MetadefContent,
) (domain.MetadefNamespace, error) {
	access := authorize(caller)
	var none domain.MetadefNamespace
	own := policy.Target{"project_id": access.projectID}
	if err := access.enforceNamespace("add_metadef_namespace", own); err != nil {
		return none, err
	}
	if len(content.Associations) != 0 {
		if err := access.enforceNamespace("add_metadef_resource_type_association", own); err != nil {
			return none, err
		}
	}
	if len(content.Objects) != 0 {
		if err := access.enforceNamespace("add_metadef_object", own); err != nil {
			return none, err
		}
	}
	if len(content.Properties) != 0 {
		if err := access.enforceNamespace("add_metadef_property", own); err != nil {
			return none, err
		}
	}
	if len(content.Tags) != 0 {
		if err := access.enforceNamespace("add_metadef_tag", own); err != nil {
			return none, err
		}
	}
	owner := access.projectID
	if fields.Owner != nil {
		owner = *fields.Owner
	}
	if err := checkNamespaceText(fields, owner); err != nil {
		return none, &MetadefError{
			Kind: MetadefInvalid, Message: "Couldn't create metadata namespace: " + err.Error(),
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, found := s.namespaces[fields.Namespace]; found {
		return none, &MetadefError{
			Kind:    MetadefConflict,
			Message: "The metadata definition namespace=" + fields.Namespace + " already exists.",
		}
	}
	created := s.now().UTC().Truncate(time.Second)
	s.metadefSequence++
	namespace := namespaceFrom(fields, owner)
	namespace.ID = s.metadefSequence
	namespace.CreatedAt = created
	namespace.UpdatedAt = created
	known := make(map[string]bool, len(s.resourceTypes))
	for _, resourceType := range s.resourceTypes {
		known[resourceType.Name] = true
	}
	taken := map[string]bool{}
	for _, association := range content.Associations {
		err := s.associate(&namespace, association, known[association.Name], taken[association.Name])
		known[association.Name], taken[association.Name] = true, true
		if err != nil {
			if namespace.Protected {
				s.namespaces[namespace.Namespace] = namespace
			}
			return none, err
		}
	}
	taken = map[string]bool{}
	for _, object := range content.Objects {
		err := s.addObject(&namespace, object, "Couldn't create metadata namespace: ", taken[object.Name])
		taken[object.Name] = true
		if err != nil {
			refusal, refused := err.(*MetadefError)
			if !refused || refusal.Kind != MetadefConflict || namespace.Protected {
				s.namespaces[namespace.Namespace] = namespace
			}
			return none, err
		}
	}
	taken = map[string]bool{}
	for _, tag := range content.Tags {
		err := s.addTag(&namespace, tag, "Couldn't create metadata namespace: ", taken[tag])
		taken[tag] = true
		if err != nil {
			refusal, refused := err.(*MetadefError)
			if !refused || refusal.Kind != MetadefConflict || namespace.Protected {
				s.namespaces[namespace.Namespace] = namespace
			}
			return none, err
		}
	}
	taken = map[string]bool{}
	for _, property := range content.Properties {
		err := addProperty(&namespace, property, "Couldn't create metadata namespace: ", taken[property.Name])
		taken[property.Name] = true
		if err != nil {
			s.namespaces[namespace.Namespace] = namespace
			return none, err
		}
	}
	s.namespaces[namespace.Namespace] = namespace
	return namespaceSnapshot(namespace), nil
}

func (s *Service) UpdateMetadefNamespace(
	caller Caller, name string, fields MetadefNamespaceFields,
) (domain.MetadefNamespace, error) {
	access := authorize(caller)
	var none domain.MetadefNamespace
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.storedNamespace(access, name)
	if err != nil {
		return none, hiddenNamespace(name)
	}
	if err := access.enforceNamespace("modify_metadef_namespace", access.namespaceTarget(current)); err != nil {
		return none, err
	}
	owner := access.projectID
	if fields.Owner != nil && *fields.Owner != "" {
		owner = *fields.Owner
	}
	if err := checkNamespaceText(fields, owner); err != nil {
		return none, &MetadefError{
			Kind: MetadefInvalid, Message: "Couldn't update metadata namespace: " + err.Error(),
		}
	}
	if _, found := s.namespaces[fields.Namespace]; found && fields.Namespace != name {
		return none, &MetadefError{
			Kind: MetadefConflict,
			Message: "Invalid update. It would result in a duplicate metadata definition namespace " +
				"with the same name of " + fields.Namespace,
		}
	}
	updated := namespaceFrom(fields, owner)
	updated.ID = current.ID
	updated.CreatedAt = current.CreatedAt
	updated.UpdatedAt = current.UpdatedAt
	updated.Associations = current.Associations
	updated.Properties = current.Properties
	updated.Objects = current.Objects
	updated.Tags = current.Tags
	response := updated
	response.Associations = nil
	if !sameNamespace(current, updated) {
		updated.UpdatedAt = s.now().UTC().Truncate(time.Second)
	}
	delete(s.namespaces, name)
	s.namespaces[updated.Namespace] = updated
	return response, nil
}

func (s *Service) DeleteMetadefNamespace(caller Caller, name string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.storedNamespace(access, name)
	if err != nil {
		return hiddenNamespace(name)
	}
	if err := access.enforceNamespace("delete_metadef_namespace", access.namespaceTarget(namespace)); err != nil {
		return err
	}
	if namespace.Protected {
		return &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Metadata definition namespace " + name + " is protected and cannot be deleted.",
		}
	}
	delete(s.namespaces, name)
	return nil
}

func hiddenNamespace(name string) error {
	return &MetadefError{Kind: MetadefNotFound, Message: "Namespace " + name + " not found"}
}

func namespaceFrom(fields MetadefNamespaceFields, owner string) domain.MetadefNamespace {
	namespace := domain.MetadefNamespace{
		Namespace:   fields.Namespace,
		DisplayName: fields.DisplayName,
		Description: fields.Description,
		Visibility:  domain.VisibilityPrivate,
		Owner:       owner,
	}
	if fields.Visibility != nil {
		namespace.Visibility = *fields.Visibility
	}
	if fields.Protected != nil {
		namespace.Protected = *fields.Protected
	}
	return namespace
}

func sameNamespace(a, b domain.MetadefNamespace) bool {
	return a.Namespace == b.Namespace && compareNullable(a.DisplayName, b.DisplayName) == 0 &&
		compareNullable(a.Description, b.Description) == 0 && a.Visibility == b.Visibility &&
		a.Protected == b.Protected && a.Owner == b.Owner
}

type fourByteError struct{ field string }

func (e fourByteError) Error() string {
	return e.field + " can't contain 4 byte unicode characters."
}

func checkNamespaceText(fields MetadefNamespaceFields, owner string) error {
	for _, text := range []struct {
		field string
		value *string
	}{
		{"Namespace", &fields.Namespace},
		{"Display_Name", fields.DisplayName},
		{"Description", fields.Description},
		{"Owner", &owner},
	} {
		if text.value != nil && strings.ContainsFunc(*text.value, func(r rune) bool {
			return utf8.RuneLen(r) == 4
		}) {
			return fourByteError{field: text.field}
		}
	}
	return nil
}
