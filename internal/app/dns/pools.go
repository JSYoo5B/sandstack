package dns

import domain "github.com/JSYoo5B/sandstack/internal/domain/dns"

// PoolSortKeys are the sort keys of a pool list.
var PoolSortKeys = []string{"created_at", "id", "updated_at", "name"}

// defaultPool is the pool of Designate's database migrations, which leave
// its times empty.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/alembic/versions/c9f427f7180a_liberty.py#L64-L85
func defaultPool() *domain.Pool {
	return &domain.Pool{ID: DefaultPoolID, Name: "default", NameServers: nameServers()}
}

func (s *Service) ListPools(caller Caller, query ListQuery) ([]domain.Pool, error) {
	if err := s.check(caller, "find_pools", nil); err != nil {
		return nil, err
	}
	pool := defaultPool()
	var visible []*domain.Pool
	if matchesAll(pool, query.Filters, poolColumn) {
		visible = append(visible, pool)
	}
	found, err := paginate(map[string]*domain.Pool{pool.ID: pool}, visible, query, poolColumn)
	if err != nil {
		return nil, err
	}
	pools := make([]domain.Pool, len(found))
	for i, pool := range found {
		pools[i] = *pool
	}
	return pools, nil
}

func (s *Service) GetPool(caller Caller, poolID string) (domain.Pool, error) {
	if err := s.check(caller, "get_pool", nil); err != nil {
		return domain.Pool{}, err
	}
	if canonicalID(poolID) != DefaultPoolID {
		return domain.Pool{}, errPoolNotFound
	}
	return *defaultPool(), nil
}

func poolColumn(pool *domain.Pool, name string) any {
	switch name {
	case "id":
		return pool.ID
	case "name":
		return pool.Name
	default:
		return nil
	}
}
