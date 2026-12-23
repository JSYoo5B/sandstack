package network

// ParentSecurityGroup is the template remote group standing for the group being created.
const ParentSecurityGroup = "PARENT"

type SecurityGroupDefaultRule struct {
	Rule             SecurityGroupRule
	UsedInDefault    bool
	UsedInNonDefault bool
}
