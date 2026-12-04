package identity

// RoleImplications maps a prior role ID to the roles it implies.
type RoleImplications map[string][]Role

// Effective returns the assigned roles followed by every role they imply,
// directly or transitively, without duplicates.
func (implications RoleImplications) Effective(assigned ...Role) []Role {
	effective := make([]Role, 0, len(assigned))
	seen := map[string]bool{}
	pending := append([]Role(nil), assigned...)
	for len(pending) > 0 {
		role := pending[0]
		pending = pending[1:]
		if role.ID == "" || seen[role.ID] {
			continue
		}
		seen[role.ID] = true
		effective = append(effective, role)
		pending = append(pending, implications[role.ID]...)
	}
	return effective
}
