package identity

type RegisteredLimit struct {
	ID           string
	ServiceID    string
	RegionID     *string
	ResourceName string
	DefaultLimit int64
	Description  *string
}

func (r RegisteredLimit) Clone() RegisteredLimit {
	if r.RegionID != nil {
		value := *r.RegionID
		r.RegionID = &value
	}
	if r.Description != nil {
		value := *r.Description
		r.Description = &value
	}
	return r
}

func (r RegisteredLimit) SameResource(other RegisteredLimit) bool {
	return r.ServiceID == other.ServiceID && r.ResourceName == other.ResourceName &&
		((r.RegionID == nil && other.RegionID == nil) ||
			(r.RegionID != nil && other.RegionID != nil && *r.RegionID == *other.RegionID))
}
