package dns

// find looks up a resource that only administrators manage.
func find[T any](s *Service, caller Caller, action string, stored map[string]*T, id string, missing error) (*T, error) {
	if err := s.check(caller, action, nil); err != nil {
		return nil, err
	}
	item, ok := stored[canonicalID(id)]
	if !ok {
		return nil, missing
	}
	return item, nil
}

func list[T any](
	s *Service, caller Caller, action string, stored map[string]*T, query ListQuery, read column[*T],
) (Page[T], error) {
	if err := s.check(caller, action, nil); err != nil {
		return Page[T]{}, err
	}
	var visible []*T
	for _, item := range stored {
		if matchesAll(item, query.Filters, read) {
			visible = append(visible, item)
		}
	}
	return copyPage(stored, visible, len(visible), query, read)
}

// nameTaken applies a unique column.
func nameTaken[T any](stored map[string]*T, id, value string, read func(*T) (string, string)) bool {
	for _, item := range stored {
		if otherID, other := read(item); otherID != id && sameName(other, value) {
			return true
		}
	}
	return false
}
