// Package share describes the shared file systems Compute can attach.
package share

const (
	ProtocolNFS    = "NFS"
	ProtocolCephFS = "CEPHFS"

	StatusAvailable = "available"

	AccessActive = "active"
	AccessError  = "error"

	AccessLevelReadWrite = "rw"
)

// Share holds the fields Nova reads from a Manila share. A nil export location
// means the share has none. AccessState is the state new access rules reach.
type Share struct {
	ID             string
	ProjectID      string
	Status         string
	Protocol       string
	ExportLocation *string
	Public         bool
	AccessState    string
	AccessRules    []AccessRule
}

// AccessRule is a locked grant of the share to one client.
type AccessRule struct {
	Type       string
	To         string
	Level      string
	State      string
	LockReason string
}
