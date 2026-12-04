package identity

type ActorKind string

const (
	ActorUser  ActorKind = "user"
	ActorGroup ActorKind = "group"
)

type TargetKind string

const (
	TargetProject TargetKind = "project"
	TargetDomain  TargetKind = "domain"
	TargetSystem  TargetKind = "system"
)

const SystemAll = "all"

type Assignment struct {
	RoleID     string
	ActorKind  ActorKind
	ActorID    string
	TargetKind TargetKind
	TargetID   string
	Inherited  bool
}

func (a Assignment) System() bool {
	return a.TargetKind == TargetSystem
}

type Indirect struct {
	GroupID   string
	ProjectID string
	DomainID  string
	RoleID    string
}

type EffectiveAssignment struct {
	Assignment
	Indirect Indirect
}

type AssignmentFilter struct {
	RoleID          string
	UserID          string
	GroupID         string
	System          bool
	DomainID        string
	ProjectID       string
	IncludeSubtree  bool
	Inherited       *bool
	SourceGroupIDs  []string
	KeepDomainRoles bool
}
