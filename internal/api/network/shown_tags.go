package network

const (
	networkTagsRule = "get_network:tags"
	subnetTagsRule  = "get_subnet:tags"
	portTagsRule    = "get_port:tags"
)

// describeShownTags leaves the attribute out for a caller its policy refuses.
// These rules lack the service role that reads the resources. A list decides
// once, by its first entry before policy filtering.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/pecan_wsgi/hooks/policy_enforcement.py#L179-L198
func describeShownTags(tags []string, shown bool) *[]string {
	if !shown {
		return nil
	}
	described := describeTags(tags)
	return &described
}
