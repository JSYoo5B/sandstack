package network

const (
	RBACObjectNetwork       = "network"
	RBACObjectSecurityGroup = "security_group"
	RBACObjectAddressGroup  = "address_group"
	RBACObjectAddressScope  = "address_scope"
	RBACObjectSubnetPool    = "subnetpool"
	RBACObjectQoSPolicy     = "qos_policy"

	RBACActionAccessShared   = "access_as_shared"
	RBACActionAccessExternal = "access_as_external"

	RBACTargetAllProjects = "*"
)

type RBACPolicy struct {
	ID            string
	ProjectID     string
	ObjectType    string
	ObjectID      string
	TargetProject string
	Action        string
}

func (p RBACPolicy) SharesWith(projectID string) bool {
	return p.Action == RBACActionAccessShared &&
		(p.TargetProject == RBACTargetAllProjects || (projectID != "" && p.TargetProject == projectID))
}
