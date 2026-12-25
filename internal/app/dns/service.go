// Package dns implements Designate's central service in memory. It keeps the
// records of a zone and never sends or answers a DNS message.
package dns

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/dns"
)

// DefaultPoolID is the pool Designate's database migrations create.
const DefaultPoolID = "794ccc2c-d751-44fe-b57f-8894c9f5c842"

const (
	refreshMinimum = 3500
	refreshSpread  = 100
	transferKeyLen = 8
)

const transferKeyCharacters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

type Service struct {
	mu         sync.Mutex
	policy     *policy.Enforcer
	networking Networking
	now        func() time.Time
	newID      func() string
	// random returns an integer from zero up to but excluding its argument.
	random func(int) int

	holdChanges bool
	zones       map[string]*domain.Zone
	// deletedZones still serve as list markers.
	deletedZones map[string]*deletedZone
	recordSets   map[string]*domain.RecordSet
	requests     map[string]*domain.TransferRequest
	accepts      map[string]*domain.TransferAccept
	quotas       map[string]domain.Quotas
	shares       map[string]*domain.Share
	imports      map[string]*domain.Task
	exports      map[string]*domain.Task
	// jobs holds the work of imports and exports that are still pending.
	jobs       map[string]func()
	tlds       map[string]*domain.TLD
	blacklists map[string]*domain.Blacklist
	tsigKeys   map[string]*domain.TSIGKey
}

func New(
	networking Networking, now func() time.Time, newID func() string, random func(int) int,
) (*Service, error) {
	enforcer, err := policy.NewEnforcer(policyRules)
	if err != nil {
		return nil, err
	}
	service := &Service{policy: enforcer, networking: networking, now: now, newID: newID, random: random}
	service.Reset()
	return service, nil
}

func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holdChanges = false
	s.zones = make(map[string]*domain.Zone)
	s.deletedZones = make(map[string]*deletedZone)
	s.recordSets = make(map[string]*domain.RecordSet)
	s.requests = make(map[string]*domain.TransferRequest)
	s.accepts = make(map[string]*domain.TransferAccept)
	s.quotas = make(map[string]domain.Quotas)
	s.shares = make(map[string]*domain.Share)
	s.imports = make(map[string]*domain.Task)
	s.exports = make(map[string]*domain.Task)
	s.jobs = make(map[string]func())
	s.tlds = make(map[string]*domain.TLD)
	s.blacklists = make(map[string]*domain.Blacklist)
	s.tsigKeys = make(map[string]*domain.TSIGKey)
}

// nameServers are the ns_records of the default pool. The hostname is a
// reserved example name because SandStack serves no DNS.
func nameServers() []domain.NameServer {
	return []domain.NameServer{{Hostname: "ns1.example.org.", Priority: 1}}
}

// timestamp has the resolution of Designate's DATETIME columns.
func (s *Service) timestamp() time.Time {
	return s.now().UTC().Truncate(time.Second)
}

func (s *Service) newTransferKey() string {
	key := make([]byte, transferKeyLen)
	for i := range key {
		key[i] = transferKeyCharacters[s.random(len(transferKeyCharacters))]
	}
	return string(key)
}

// canonicalID maps every spelling of a UUID to the stored one.
func canonicalID(id string) string {
	id = strings.NewReplacer("urn:", "", "uuid:", "", "{", "", "}", "", "-", "").Replace(id)
	if len(id) != 32 {
		return id
	}
	id = strings.ToLower(id)
	return strings.Join([]string{id[:8], id[8:12], id[12:16], id[16:20], id[20:]}, "-")
}

// sortedZones orders zones by age so that checks report the same zone each
// time.
func (s *Service) sortedZones() []*domain.Zone {
	zones := make([]*domain.Zone, 0, len(s.zones))
	for _, zone := range s.zones {
		zones = append(zones, zone)
	}
	slices.SortFunc(zones, func(a, b *domain.Zone) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return zones
}

func (s *Service) zoneRecordSets(zoneID string) []*domain.RecordSet {
	var sets []*domain.RecordSet
	for _, set := range s.recordSets {
		if set.ZoneID == zoneID {
			sets = append(sets, set)
		}
	}
	return sets
}
