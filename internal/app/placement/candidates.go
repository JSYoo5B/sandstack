package placement

import (
	"errors"
	"math/big"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/placement"
)

// RequestGroup is a set of resources to find together. A group with a suffix
// takes all of them from one provider.
type RequestGroup struct {
	Suffix              string
	Resources           []ResourceAmount
	Required            [][]string
	ForbiddenTraits     []string
	MemberOf            [][]string
	ForbiddenAggregates []string
	InTree              string
}

// CandidateQuery asks for the sets of providers that satisfy every group.
type CandidateQuery struct {
	Groups []RequestGroup
	// Isolate keeps two suffixed groups off the same provider.
	Isolate       bool
	Limit         int
	RootRequired  []string
	RootForbidden []string
	SameSubtrees  [][]string
	// NestedAware is false for clients that cannot take resources from more
	// than one provider of a tree.
	NestedAware bool
}

// Candidate is one way to satisfy a query.
type Candidate struct {
	Allocations []ProviderResources
	Mappings    []GroupMapping
}

// GroupMapping names the providers that satisfy a group.
type GroupMapping struct {
	Suffix    string
	Providers []string
}

// ProviderSummary describes a provider in the trees of the candidates.
type ProviderSummary struct {
	Provider  domain.ResourceProvider
	Resources []SummaryResource
	Traits    []string
}

type SummaryResource struct {
	Class    string
	Capacity *big.Int
	Used     int
}

// grant takes an amount of a class from a provider.
type grant struct {
	provider *provider
	class    string
	amount   int
}

// partial satisfies one group, seen from the tree of the anchor.
type partial struct {
	anchor    *provider
	suffix    string
	grants    []grant
	providers []*provider
}

// A query with many groups has more combinations than a server can hold. The
// search returns what it found when it reaches one of these bounds, as Placement
// does with max_allocation_candidates.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/conf/placement.py#L66-L88
const (
	maxCandidates  = 100_000
	maxSearchSteps = 1_000_000
)

// errNoCandidates ends a search that cannot have a result.
var errNoCandidates = errors.New("no allocation candidates")

// AllocationCandidates finds the ways to satisfy a query in creation order of
// the providers, so that a limit keeps the same ones every time.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L31-L176
func (s *Service) AllocationCandidates(query CandidateQuery) ([]Candidate, []ProviderSummary, error) {
	// Other requests go on during a long search.
	s = s.copyForSearch()

	search := candidateSearch{service: s, query: query, usage: map[inventoryKey]int{}}
	merged, err := search.run()
	if errors.Is(err, errNoCandidates) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	merged, summarized := search.excludeNested(merged)
	if query.Limit > 0 && query.Limit < len(merged) {
		merged = merged[:query.Limit]
		roots := rootsOf(merged)
		summarized = slices.DeleteFunc(summarized, func(p *provider) bool { return !slices.Contains(roots, p.root()) })
	}
	return candidateViews(merged), s.summaries(summarized), nil
}

// copyForSearch copies what a search reads.
func (s *Service) copyForSearch() *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	taken := &Service{classes: slices.Clone(s.classes), traits: slices.Clone(s.traits)}
	copies := make(map[*provider]*provider, len(s.providers))
	for _, p := range s.providers {
		copied := *p
		copied.inventories = slices.Clone(p.inventories)
		copied.traits = slices.Clone(p.traits)
		copied.aggregates = slices.Clone(p.aggregates)
		copies[p] = &copied
		taken.providers = append(taken.providers, &copied)
	}
	for _, copied := range taken.providers {
		copied.parent = copies[copied.parent]
	}
	for _, owner := range s.consumers {
		copied := &consumer{Consumer: owner.Consumer, allocations: slices.Clone(owner.allocations)}
		for i := range copied.allocations {
			copied.allocations[i].provider = copies[copied.allocations[i].provider]
		}
		taken.consumers = append(taken.consumers, copied)
	}
	return taken
}

type candidateSearch struct {
	service *Service
	query   CandidateQuery
	nested  bool
	sharing []*provider
	usage   map[inventoryKey]int
	steps   int
}

// proceed counts a step and reports whether the search may take it.
func (c *candidateSearch) proceed() bool {
	c.steps++
	return c.steps <= maxSearchSteps
}

func (c *candidateSearch) used(key inventoryKey) int {
	used, known := c.usage[key]
	if !known {
		used, _ = c.service.used(key.provider, key.class)
		c.usage[key] = used
	}
	return used
}

// combination is one partial for every group with their amounts added up.
type combination struct {
	parts  []partial
	grants []grant
}

func (c *candidateSearch) run() ([]combination, error) {
	c.nested = slices.ContainsFunc(c.service.providers, func(p *provider) bool { return p.parent != nil })
	for _, p := range c.service.providers {
		if slices.Contains(p.traits, domain.TraitSharesViaAggregate) {
			c.sharing = append(c.sharing, p)
		}
	}
	if err := c.service.checkTraits(slices.Concat(c.query.RootRequired, c.query.RootForbidden)); err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(c.service.providers, func(p *provider) bool { return p.parent == nil && c.anchors(p) }) {
		return nil, errNoCandidates
	}
	groups := make([][]partial, len(c.query.Groups))
	for i, group := range c.query.Groups {
		partials, err := c.satisfyGroup(group)
		if err != nil {
			return nil, err
		}
		if len(partials) == 0 {
			return nil, errNoCandidates
		}
		groups[i] = partials
	}
	return c.merge(groups), nil
}

// anchors reports whether the root may be the anchor of a candidate.
func (c *candidateSearch) anchors(root *provider) bool {
	return !intersects(root.traits, c.query.RootForbidden) &&
		!slices.ContainsFunc(c.query.RootRequired, func(trait string) bool { return !slices.Contains(root.traits, trait) })
}

func (c *candidateSearch) satisfyGroup(group RequestGroup) ([]partial, error) {
	for _, wanted := range group.Resources {
		if err := c.service.checkClass(wanted.Class); err != nil {
			return nil, err
		}
	}
	if len(group.MemberOf) > 0 && !slices.ContainsFunc(c.service.providers, inAllOf(group.MemberOf)) {
		return nil, errNoCandidates
	}
	if err := c.service.checkTraits(slices.Concat(slices.Concat(group.Required...), group.ForbiddenTraits)); err != nil {
		return nil, err
	}
	var tree *provider
	if group.InTree != "" {
		member, ok := c.service.find(group.InTree)
		if !ok {
			return nil, errNoCandidates
		}
		tree = member.root()
	}
	if len(group.Resources) == 0 {
		// Placement starts such a group from the providers that match its
		// required traits or aggregates, and does not apply in_tree to it.
		//
		// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/research_context.py#L603-L613
		if len(group.Required) == 0 && len(group.MemberOf) == 0 {
			return nil, nil
		}
		tree = nil
	}
	if group.Suffix == "" && (c.nested || len(c.sharing) > 0) {
		return c.acrossProviders(group, tree), nil
	}
	return c.fromOneProvider(group, tree), nil
}

// fromOneProvider finds each provider that has everything the group asks for.
// A sharing provider is also a candidate for the trees that it serves.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L442-L509
func (c *candidateSearch) fromOneProvider(group RequestGroup, tree *provider) []partial {
	var partials []partial
	for _, p := range c.service.providers {
		if tree != nil && p.root() != tree ||
			!satisfies(p.traits, group.Required) || intersects(p.traits, group.ForbiddenTraits) ||
			!satisfies(p.aggregates, group.MemberOf) || intersects(p.aggregates, group.ForbiddenAggregates) ||
			slices.ContainsFunc(group.Resources, func(wanted ResourceAmount) bool { return !c.service.hasRoom(p, wanted) }) {
			continue
		}
		grants := make([]grant, len(group.Resources))
		for i, wanted := range group.Resources {
			grants[i] = grant{provider: p, class: wanted.Class, amount: wanted.Amount}
		}
		roots := []*provider{p.root()}
		if slices.Contains(c.sharing, p) {
			for _, root := range c.rootsServedBy(p) {
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
		}
		for _, root := range roots {
			if c.anchors(root) {
				partials = append(partials, partial{
					anchor: root, suffix: group.Suffix, grants: grants, providers: []*provider{p},
				})
			}
		}
	}
	return partials
}

// rootsServedBy returns the roots of the providers that share an aggregate with
// a provider, itself included.
func (c *candidateSearch) rootsServedBy(sharing *provider) []*provider {
	var roots []*provider
	for _, p := range c.service.providers {
		if intersects(p.aggregates, sharing.aggregates) && !slices.Contains(roots, p.root()) {
			roots = append(roots, p.root())
		}
	}
	return roots
}

// acrossProviders takes each class from any provider of a tree or from one that
// shares with the tree.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/research_context.py#L617-L758
func (c *candidateSearch) acrossProviders(group RequestGroup, tree *provider) []partial {
	options := make([]map[*provider][]grant, len(group.Resources))
	for i, wanted := range group.Resources {
		options[i] = c.providersByAnchor(group, wanted, tree)
	}
	possible := func([]grant) bool { return c.proceed() }
	var partials []partial
	for _, root := range c.service.providers {
		if root.parent != nil {
			continue
		}
		for grants := range products(len(options), func(i int) []grant { return options[i][root] }, possible) {
			var held []string
			var used []*provider
			for _, taken := range grants {
				held = append(held, taken.provider.traits...)
				if !slices.Contains(used, taken.provider) {
					used = append(used, taken.provider)
				}
			}
			if intersects(held, group.ForbiddenTraits) || !satisfies(held, group.Required) {
				continue
			}
			partials = append(partials, partial{
				anchor: root, suffix: group.Suffix, grants: slices.Clone(grants), providers: used,
			})
			if len(partials) == maxCandidates {
				return partials
			}
		}
	}
	return partials
}

func (c *candidateSearch) providersByAnchor(
	group RequestGroup, wanted ResourceAmount, tree *provider,
) map[*provider][]grant {
	byAnchor := map[*provider][]grant{}
	for _, p := range c.service.providers {
		if tree != nil && p.root() != tree || !c.service.hasRoom(p, wanted) {
			continue
		}
		roots := []*provider{p.root()}
		if tree == nil && slices.Contains(c.sharing, p) && satisfies(p.aggregates, group.MemberOf) {
			for _, root := range c.rootsServedBy(p) {
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
		}
		for _, root := range roots {
			// An aggregate of the root spans its whole tree.
			if !c.anchors(root) ||
				!satisfies(p.aggregates, group.MemberOf) && !satisfies(root.aggregates, group.MemberOf) ||
				intersects(p.aggregates, group.ForbiddenAggregates) ||
				intersects(root.aggregates, group.ForbiddenAggregates) {
				continue
			}
			byAnchor[root] = append(byAnchor[root], grant{provider: p, class: wanted.Class, amount: wanted.Amount})
		}
	}
	return byAnchor
}

// merge combines the partials of every group that have the same anchor.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L857-L974
func (c *candidateSearch) merge(groups [][]partial) []combination {
	enough := maxCandidates
	if c.query.Limit > 0 && (c.query.NestedAware || !c.nested) {
		// Otherwise excludeNested still drops some of them.
		enough = min(enough, c.query.Limit)
	}
	possible := func(parts []partial) bool { return c.proceed() && c.isolated(parts) && c.fits(parts) }
	var merged []combination
	seen := map[string]bool{}
	for _, root := range c.service.providers {
		if root.parent != nil {
			continue
		}
		options := make([][]partial, len(groups))
		for i, partials := range groups {
			for _, candidate := range partials {
				if candidate.anchor == root {
					options[i] = append(options[i], candidate)
				}
			}
		}
		if !c.hasRoomForAll(options) {
			continue
		}
		for parts := range products(len(options), func(i int) []partial { return options[i] }, possible) {
			if !c.sharesSubtrees(parts) {
				continue
			}
			found := combination{parts: slices.Clone(parts), grants: consolidate(parts)}
			if key := found.key(); !seen[key] {
				seen[key] = true
				merged = append(merged, found)
			}
			if len(merged) == enough {
				return merged
			}
		}
	}
	return merged
}

// hasRoomForAll reports whether the providers of the options have room for all
// the groups together. It spares a search that cannot succeed.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L794-L844
func (c *candidateSearch) hasRoomForAll(options [][]partial) bool {
	free, needed := map[string]*big.Int{}, map[string]*big.Int{}
	counted := map[inventoryKey]bool{}
	for _, partials := range options {
		if len(partials) == 0 {
			return false
		}
		for i, option := range partials {
			for _, taken := range option.grants {
				class := taken.class
				if free[class] == nil {
					free[class], needed[class] = new(big.Int), new(big.Int)
				}
				if i == 0 {
					needed[class].Add(needed[class], big.NewInt(int64(taken.amount)))
				}
				key := inventoryKey{provider: taken.provider, class: class}
				if counted[key] {
					continue
				}
				counted[key] = true
				inventory, _ := taken.provider.inventory(class)
				free[class].Add(free[class], inventory.Capacity())
				free[class].Sub(free[class], big.NewInt(int64(c.used(key))))
			}
		}
	}
	for class, amount := range needed {
		if amount.Cmp(free[class]) > 0 {
			return false
		}
	}
	return true
}

// products yields every choice of one option per position. It gives up on a
// beginning that keep refuses. The yielded slice is reused.
func products[T any](count int, options func(int) []T, keep func([]T) bool) func(func([]T) bool) {
	return func(yield func([]T) bool) {
		for i := range count {
			if len(options(i)) == 0 {
				return
			}
		}
		chosen := make([]T, 0, count)
		var extend func() bool
		extend = func() bool {
			if len(chosen) == count {
				return yield(chosen)
			}
			for _, option := range options(len(chosen)) {
				chosen = append(chosen, option)
				if keep(chosen) && !extend() {
					return false
				}
				chosen = chosen[:len(chosen)-1]
			}
			return true
		}
		extend()
	}
}

func consolidate(parts []partial) []grant {
	var grants []grant
	for _, part := range parts {
		for _, taken := range part.grants {
			index := slices.IndexFunc(grants, func(existing grant) bool {
				return existing.provider == taken.provider && existing.class == taken.class
			})
			if index < 0 {
				grants = append(grants, taken)
			} else {
				grants[index].amount += taken.amount
			}
		}
	}
	return grants
}

// fits reports whether the groups together stay within each inventory.
func (c *candidateSearch) fits(parts []partial) bool {
	for _, taken := range consolidate(parts) {
		inventory, _ := taken.provider.inventory(taken.class)
		used := c.used(inventoryKey{provider: taken.provider, class: taken.class})
		if taken.amount > inventory.MaxUnit ||
			big.NewInt(int64(used)+int64(taken.amount)).Cmp(inventory.Capacity()) > 0 {
			return false
		}
	}
	return true
}

func (c *candidateSearch) isolated(parts []partial) bool {
	if !c.query.Isolate {
		return true
	}
	var used []*provider
	for _, part := range parts {
		if part.suffix == "" {
			continue
		}
		if slices.Contains(used, part.providers[0]) {
			return false
		}
		used = append(used, part.providers[0])
	}
	return true
}

// sharesSubtrees requires that one provider of the listed groups is the same as
// or above all the others.
func (c *candidateSearch) sharesSubtrees(parts []partial) bool {
	for _, suffixes := range c.query.SameSubtrees {
		var used []*provider
		for _, part := range parts {
			if slices.Contains(suffixes, part.suffix) {
				used = append(used, part.providers...)
			}
		}
		if len(used) > 0 && !slices.ContainsFunc(used, func(top *provider) bool {
			return !slices.ContainsFunc(used, func(p *provider) bool { return !isWithin(p, top) })
		}) {
			return false
		}
	}
	return true
}

func isWithin(p, top *provider) bool {
	for ; p != nil; p = p.parent {
		if p == top {
			return true
		}
	}
	return false
}

// key is equal for combinations that Placement takes for the same request.
func (c combination) key() string {
	var lines []string
	for _, taken := range c.grants {
		lines = append(lines, taken.provider.UUID+" "+taken.class)
	}
	for _, part := range c.parts {
		for _, p := range part.providers {
			lines = append(lines, part.suffix+"="+p.UUID)
		}
	}
	slices.Sort(lines)
	key := ""
	for _, line := range lines {
		key += line + "\n"
	}
	return key
}

func rootsOf(merged []combination) []*provider {
	var roots []*provider
	for _, candidate := range merged {
		for _, taken := range candidate.grants {
			if root := taken.provider.root(); !slices.Contains(roots, root) {
				roots = append(roots, root)
			}
		}
	}
	return roots
}

// excludeNested returns the combinations that the client understands and the
// providers to describe with them.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/research_context.py#L262-L292
func (c *candidateSearch) excludeNested(merged []combination) ([]combination, []*provider) {
	roots := rootsOf(merged)
	summarized := slices.DeleteFunc(slices.Clone(c.service.providers), func(p *provider) bool {
		return !slices.Contains(roots, p.root())
	})
	if c.query.NestedAware || !c.nested {
		return merged, summarized
	}
	var used []*provider
	merged = slices.DeleteFunc(merged, func(candidate combination) bool {
		byRoot := map[*provider]*provider{}
		for _, taken := range candidate.grants {
			if other, ok := byRoot[taken.provider.root()]; ok && other != taken.provider {
				return true
			}
			byRoot[taken.provider.root()] = taken.provider
		}
		for _, p := range byRoot {
			used = append(used, p)
		}
		return false
	})
	return merged, slices.DeleteFunc(summarized, func(p *provider) bool { return !slices.Contains(used, p) })
}

func candidateViews(merged []combination) []Candidate {
	views := make([]Candidate, len(merged))
	for i, candidate := range merged {
		for _, taken := range candidate.grants {
			views[i].allocate(taken)
		}
		for _, part := range candidate.parts {
			mapping := GroupMapping{Suffix: part.suffix}
			for _, p := range part.providers {
				mapping.Providers = append(mapping.Providers, p.UUID)
			}
			views[i].Mappings = append(views[i].Mappings, mapping)
		}
	}
	return views
}

func (c *Candidate) allocate(taken grant) {
	index := slices.IndexFunc(c.Allocations, func(held ProviderResources) bool {
		return held.ProviderUUID == taken.provider.UUID
	})
	if index < 0 {
		index = len(c.Allocations)
		c.Allocations = append(c.Allocations, ProviderResources{ProviderUUID: taken.provider.UUID})
	}
	c.Allocations[index].Resources = append(c.Allocations[index].Resources,
		ResourceAmount{Class: taken.class, Amount: taken.amount})
}

func (s *Service) summaries(providers []*provider) []ProviderSummary {
	summaries := make([]ProviderSummary, len(providers))
	for i, p := range providers {
		summaries[i] = ProviderSummary{Provider: p.view()}
		for _, trait := range s.namedTraits(p.traits) {
			summaries[i].Traits = append(summaries[i].Traits, trait.Name)
		}
		for _, inventory := range p.inventories {
			used, _ := s.used(p, inventory.ResourceClass)
			summaries[i].Resources = append(summaries[i].Resources, SummaryResource{
				Class: inventory.ResourceClass, Capacity: inventory.Capacity(), Used: used,
			})
		}
	}
	return summaries
}
