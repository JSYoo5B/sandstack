package loadbalancer

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// children lists resources by their parent in creation order. A request reads
// the children of many parents, so it must not scan every resource for each.
type children[T any] map[string][]*T

func (c children[T]) add(parentID string, child *T) {
	c[parentID] = append(c[parentID], child)
}

// of returns a copy, so that callers can remove children while they walk it.
func (c children[T]) of(parentID string) []*T {
	return append([]*T{}, c[parentID]...)
}

func (c children[T]) remove(parentID string, removed func(*T) bool) {
	kept := slices.DeleteFunc(c[parentID], removed)
	if len(kept) == 0 {
		delete(c, parentID)
		return
	}
	c[parentID] = kept
}

// childIndex repeats the resource maps of the service by parent: listeners and
// pools by load balancer, L7 policies by listener, L7 rules by policy, and
// members and health monitors by pool. It also lists L7 policies by
// their redirect pool.
type childIndex struct {
	listeners  children[domain.Listener]
	pools      children[domain.Pool]
	l7Policies children[domain.L7Policy]
	l7Rules    children[domain.L7Rule]
	members    children[domain.Member]
	monitors   children[domain.HealthMonitor]
	redirects  children[domain.L7Policy]
}

func newChildIndex() childIndex {
	return childIndex{
		listeners:  make(children[domain.Listener]),
		pools:      make(children[domain.Pool]),
		l7Policies: make(children[domain.L7Policy]),
		l7Rules:    make(children[domain.L7Rule]),
		members:    make(children[domain.Member]),
		monitors:   make(children[domain.HealthMonitor]),
		redirects:  make(children[domain.L7Policy]),
	}
}

// retarget applies a redirect to a policy and keeps the index of redirect pools.
func (s *Service) retarget(policy *domain.L7Policy, target redirect) {
	s.untarget(policy)
	target.apply(policy)
	if policy.RedirectPoolID != "" {
		s.children.redirects.add(policy.RedirectPoolID, policy)
	}
}

func (s *Service) untarget(policy *domain.L7Policy) {
	s.children.redirects.remove(policy.RedirectPoolID, func(p *domain.L7Policy) bool { return p == policy })
}

func (s *Service) removeMembers(poolID string, removed func(*domain.Member) bool) {
	s.children.members.remove(poolID, func(member *domain.Member) bool {
		if !removed(member) {
			return false
		}
		s.forget(member.ID)
		delete(s.members, member.ID)
		return true
	})
}
