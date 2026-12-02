package network

// Native network RBAC filtering selects with the first shared value, but the
// query converter validates every value before the collection is queried.
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L253-L288
func parseSharedFilter(values []string) (*bool, error) {
	states, err := parseNativeBooleanFilters(values)
	if err != nil {
		return nil, err
	}
	if len(states) == 0 {
		return nil, nil
	}
	first := states[0]
	return &first, nil
}
