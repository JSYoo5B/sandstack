package compute

// ServerUpdate lists the server fields a PUT request changes. A nil Name
// keeps the name; SetDescription replaces the description with Description.
type ServerUpdate struct {
	Name           *string
	SetDescription bool
	Description    *string
	Hostname       *string
	AccessIPv4     *string
	AccessIPv6     *string
}

// UpdateName changes only the server name and returns its current live detail.
func (s *Service) UpdateName(projectID, serverID string, name *string) (ServerDetail, error) {
	return s.Update(projectID, serverID, ServerUpdate{Name: name})
}

// Update changes the requested fields and returns the current live detail.
func (s *Service) Update(projectID, serverID string, update ServerUpdate) (ServerDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.find(projectID, serverID)
	if !ok {
		return ServerDetail{}, ErrServerNotFound
	}
	changed := false
	if update.Name != nil && record.server.Name != *update.Name {
		record.server.Name = *update.Name
		changed = true
	}
	if update.SetDescription && !sameString(record.server.Description, update.Description) {
		record.server.Description = cloneString(update.Description)
		changed = true
	}
	if update.Hostname != nil && record.server.Hostname != *update.Hostname {
		record.server.Hostname = *update.Hostname
		changed = true
	}
	for _, field := range []struct{ current, requested *string }{
		{&record.server.AccessIPv4, update.AccessIPv4},
		{&record.server.AccessIPv6, update.AccessIPv6},
	} {
		if field.requested != nil && *field.current != *field.requested {
			*field.current = *field.requested
			changed = true
		}
	}
	if changed {
		record.server.UpdatedAt = s.now().UTC()
	}
	return s.liveDetail(record), nil
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
