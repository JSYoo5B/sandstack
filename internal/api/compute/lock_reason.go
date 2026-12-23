package compute

const (
	lockedReasonVersion  = 73
	maxLockedReasonChars = 255
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/lock_server.py#L22-L37
func lockSchema() schema {
	return envelopeSchema("lock", schema{
		typeRule("object", "null"),
		propertiesRule(property{"locked_reason", schema{
			typeRule("string"), minLengthRule(1), maxLengthRule(maxLockedReasonChars),
		}}),
		closedRule("locked_reason"),
	})
}

func lockedReason(reason string) *string {
	if reason == "" {
		return nil
	}
	return &reason
}
