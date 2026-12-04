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

type RoleRecord struct {
	ID          string
	Name        string
	DomainID    string
	Description *string
	Options     Attributes
	Extra       Attributes
}

func (r RoleRecord) Clone() RoleRecord {
	r.Description = cloneString(r.Description)
	r.Options = r.Options.Clone()
	r.Extra = r.Extra.Clone()
	return r
}

func (r RoleRecord) Immutable() bool {
	return r.Options.Flag(ImmutableOption)
}

func (r RoleRecord) Global() bool {
	return r.DomainID == ""
}

func (r RoleRecord) Reference() Role {
	return Role{ID: r.ID, Name: r.Name}
}

func (r RoleRecord) Node() RoleNode {
	return RoleNode{ID: r.ID, DomainID: r.DomainID}
}

type RoleNode struct {
	ID       string
	DomainID string
}

type ImpliedRole struct {
	PriorRoleID   string
	ImpliedRoleID string
}
