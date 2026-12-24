package keymanager

import "maps"

const (
	QuotaSecrets    = "secrets"
	QuotaOrders     = "orders"
	QuotaContainers = "containers"
	QuotaConsumers  = "consumers"
	QuotaCAs        = "cas"

	// UnlimitedQuota is the default of every resource. Every negative limit means the same.
	UnlimitedQuota = -1
)

// QuotaResources lists the resources that a quota can limit.
var QuotaResources = []string{QuotaSecrets, QuotaOrders, QuotaContainers, QuotaConsumers, QuotaCAs}

// ProjectQuotas holds the limits configured for a project. A resource without
// one uses the default.
type ProjectQuotas struct {
	ProjectID string
	Limits    map[string]int64
}

func (q ProjectQuotas) Clone() ProjectQuotas {
	q.Limits = maps.Clone(q.Limits)
	return q
}
