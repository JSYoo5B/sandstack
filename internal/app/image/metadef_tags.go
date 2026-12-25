package image

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

type MetadefTagQuery struct {
	Marker  string
	Limit   *int
	SortKey string
	SortDir string
}

type MetadefTagBatch struct {
	Names   []string
	Missing bool
	Append  bool
}

func (s *Service) ListMetadefTags(
	caller Caller, namespaceName string, query MetadefTagQuery,
) ([]domain.MetadefTag, error) {
	access := authorize(caller)
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.readableNamespace(access, namespaceName, "get_metadef_tags")
	if err != nil {
		return nil, err
	}
	marker := -1
	if query.Marker != "" {
		if marker = tagIndex(namespace, query.Marker); marker < 0 {
			return nil, tagNotFound(query.Marker)
		}
	}
	compare, known := tagOrder(query.SortKey)
	if !known {
		return nil, &MetadefError{Kind: MetadefUnavailable, Message: "invalid sort key"}
	}
	if query.SortDir == "desc" {
		ascending := compare
		compare = func(a, b domain.MetadefTag) int { return ascending(b, a) }
	}
	var listed []domain.MetadefTag
	for _, tag := range namespace.Tags {
		if marker < 0 || compare(tag, namespace.Tags[marker]) > 0 {
			listed = append(listed, tag)
		}
	}
	slices.SortFunc(listed, compare)
	if query.Limit != nil {
		listed = listed[:min(len(listed), *query.Limit)]
	}
	return listed, nil
}

func tagOrder(sortKey string) (func(a, b domain.MetadefTag) int, bool) {
	created := func(a, b domain.MetadefTag) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	}
	switch sortKey {
	case "created_at", "id", "namespace_id":
		return created, true
	case "name":
		return func(a, b domain.MetadefTag) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), created(a, b))
		}, true
	case "updated_at":
		return func(a, b domain.MetadefTag) int {
			return cmp.Or(a.UpdatedAt.Compare(b.UpdatedAt), created(a, b))
		}, true
	}
	return nil, false
}

func (s *Service) GetMetadefTag(caller Caller, namespaceName, name string) (domain.MetadefTag, error) {
	access := authorize(caller)
	var none domain.MetadefTag
	s.mu.RLock()
	defer s.mu.RUnlock()

	namespace, err := s.readableNamespace(access, namespaceName, "get_metadef_tag")
	if err != nil {
		return none, err
	}
	index := tagIndex(namespace, name)
	if index < 0 {
		return none, tagNotFound(name)
	}
	return namespace.Tags[index], nil
}

func (s *Service) CreateMetadefTag(
	caller Caller, namespaceName, name, schemaRefusal string,
) (domain.MetadefTag, error) {
	access := authorize(caller)
	var none domain.MetadefTag
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.storedNamespace(access, namespaceName)
	if err != nil {
		return none, hiddenNamespace(namespaceName)
	}
	if schemaRefusal != "" {
		return none, &MetadefError{Kind: MetadefInvalid, Message: schemaRefusal}
	}
	if err := access.enforceNamespace("add_metadef_tag", access.namespaceTarget(namespace)); err != nil {
		return none, err
	}
	taken := tagIndex(namespace, name) >= 0
	namespace.Tags = slices.Clip(namespace.Tags)
	if err := s.addTag(&namespace, name, "Couldn't create metadata tag: ", taken); err != nil {
		return none, err
	}
	s.namespaces[namespaceName] = namespace
	return namespace.Tags[len(namespace.Tags)-1], nil
}

func (s *Service) CreateMetadefTags(
	caller Caller, namespaceName string, batch MetadefTagBatch,
) ([]domain.MetadefTag, error) {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "add_metadef_tags")
	if err != nil {
		return nil, err
	}
	if batch.Missing {
		return nil, &MetadefError{Kind: MetadefUnavailable, Message: "Unable to create the metadata tags."}
	}
	if len(batch.Names) == 0 {
		return nil, nil
	}
	if !batch.Append {
		namespace.Tags = nil
	}
	existing := len(namespace.Tags)
	used := make(map[string]bool, existing+len(batch.Names))
	for _, tag := range namespace.Tags {
		used[tag.Name] = true
	}
	namespace.Tags = slices.Grow(slices.Clip(namespace.Tags), len(batch.Names))
	for _, name := range batch.Names {
		if used[name] {
			return nil, duplicateTag(namespaceName, name)
		}
		used[name] = true
		namespace.Tags = append(namespace.Tags, s.newTag(name))
	}
	s.namespaces[namespaceName] = namespace
	return slices.Clone(namespace.Tags[existing:]), nil
}

func (s *Service) UpdateMetadefTag(
	caller Caller, namespaceName, name, newName string,
) (domain.MetadefTag, error) {
	access := authorize(caller)
	var none domain.MetadefTag
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "modify_metadef_tag")
	if err != nil {
		return none, err
	}
	index := tagIndex(namespace, name)
	if index < 0 {
		return none, tagNotFound(name)
	}
	if err := checkTagName(newName, "Couldn't update metadata tag: "); err != nil {
		return none, err
	}
	if other := tagIndex(namespace, newName); other >= 0 && other != index {
		return none, duplicateTag(namespaceName, newName)
	}
	response := namespace.Tags[index]
	response.Name = newName
	updated := response
	if newName != name {
		updated.UpdatedAt = s.now().UTC().Truncate(time.Second)
	}
	namespace.Tags = slices.Clone(namespace.Tags)
	namespace.Tags[index] = updated
	s.namespaces[namespaceName] = namespace
	return response, nil
}

func (s *Service) DeleteMetadefTag(caller Caller, namespaceName, name string) error {
	access := authorize(caller)
	s.mu.Lock()
	defer s.mu.Unlock()

	namespace, err := s.readableNamespace(access, namespaceName, "delete_metadef_tag")
	if err != nil {
		return err
	}
	index := tagIndex(namespace, name)
	if index < 0 {
		return tagNotFound(name)
	}
	if namespace.Protected {
		return &MetadefError{
			Kind:    MetadefForbidden,
			Message: "Metadata definition tag " + name + " is protected and cannot be deleted.",
		}
	}
	namespace.Tags = slices.Delete(slices.Clone(namespace.Tags), index, index+1)
	s.namespaces[namespaceName] = namespace
	return nil
}

func (s *Service) DeleteMetadefTags(caller Caller, namespaceName string) error {
	return s.deleteMetadefContent(caller, namespaceName,
		func(namespace *domain.MetadefNamespace) { namespace.Tags = nil }, "delete_metadef_tags")
}

// addTag appends in place. taken tells whether the namespace has the name.
func (s *Service) addTag(namespace *domain.MetadefNamespace, name, refusal string, taken bool) error {
	if err := checkTagName(name, refusal); err != nil {
		return err
	}
	if taken {
		return duplicateTag(namespace.Namespace, name)
	}
	namespace.Tags = append(namespace.Tags, s.newTag(name))
	return nil
}

func (s *Service) newTag(name string) domain.MetadefTag {
	s.metadefSequence++
	created := s.now().UTC().Truncate(time.Second)
	return domain.MetadefTag{ID: s.metadefSequence, Name: name, CreatedAt: created, UpdatedAt: created}
}

func checkTagName(name, refusal string) error {
	if strings.ContainsFunc(name, func(r rune) bool { return utf8.RuneLen(r) == 4 }) {
		return &MetadefError{Kind: MetadefInvalid, Message: refusal + fourByteError{field: "Name"}.Error()}
	}
	return nil
}

func tagIndex(namespace domain.MetadefNamespace, name string) int {
	return slices.IndexFunc(namespace.Tags, func(tag domain.MetadefTag) bool { return tag.Name == name })
}

func tagNotFound(name string) error {
	return &MetadefError{Kind: MetadefNotFound, Message: "Could not find metadata tag " + name}
}

func duplicateTag(namespace, name string) error {
	return &MetadefError{
		Kind: MetadefConflict,
		Message: "A metadata tag with name=" + name + " already exists in namespace=" + namespace +
			". (Please note that metadata tag names are case insensitive).",
	}
}
