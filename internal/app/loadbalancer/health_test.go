package loadbalancer_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

// The members are listed as up, down, drained, or disabled.
func TestMemberHealthReachesThePoolAndTheLoadBalancer(t *testing.T) {
	const (
		online   = domain.OperatingOnline
		offline  = domain.OperatingOffline
		degraded = domain.OperatingDegraded
		draining = domain.OperatingDraining
		failed   = domain.OperatingError
		ignored  = domain.OperatingNoMonitor
	)
	for name, test := range map[string]struct {
		protocol  string
		unchecked bool
		members   []string
		statuses  []domain.OperatingStatus
		pool      domain.OperatingStatus
	}{
		"all up": {
			members: []string{"up", "up"}, statuses: []domain.OperatingStatus{online, online}, pool: online,
		},
		"no members": {statuses: []domain.OperatingStatus{}, pool: online},
		"one down": {
			members: []string{"up", "down"}, statuses: []domain.OperatingStatus{online, failed}, pool: degraded,
		},
		"all down": {
			members: []string{"down", "down"}, statuses: []domain.OperatingStatus{failed, failed}, pool: failed,
		},
		"none has weight": {
			members: []string{"drained"}, statuses: []domain.OperatingStatus{draining}, pool: failed,
		},
		"all disabled": {
			members: []string{"disabled"}, statuses: []domain.OperatingStatus{offline}, pool: failed,
		},
		"without a monitor": {
			unchecked: true, members: []string{"up", "drained"},
			statuses: []domain.OperatingStatus{ignored, ignored}, pool: online,
		},
		"UDP without weight": {
			protocol: domain.ProtocolUDP, members: []string{"drained"},
			statuses: []domain.OperatingStatus{draining}, pool: online,
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := newService(t)
			protocol, check := domain.ProtocolHTTP, domain.MonitorTCP
			if test.protocol != "" {
				protocol, check = test.protocol, domain.MonitorUDPConnect
			}
			balancer := createBalancer(t, service)
			listener := createListener(t, service, balancer.ID, protocol, 80)
			pool, err := service.CreatePool(member, app.PoolCreate{
				Settings: named("pool"), ListenerID: listener.ID, Protocol: protocol,
				Algorithm: domain.AlgorithmRoundRobin,
			})
			require.NoError(t, err)
			if !test.unchecked {
				_, err := service.CreateMonitor(member, app.MonitorCreate{
					Settings: named("check"), PoolID: pool.ID, Type: check, Delay: pointer(5), Timeout: pointer(3), MaxRetries: 3, MaxRetriesDown: 3,
				})
				require.NoError(t, err)
			}
			ids := []string{}
			for i, state := range test.members {
				request := app.MemberCreate{
					Settings: named(state), Address: "10.0.0.50", ProtocolPort: 8080 + i, Weight: 1,
				}
				request.Enabled = state != "disabled"
				if state == "drained" {
					request.Weight = 0
				}
				created, err := service.CreateMember(member, pool.ID, request)
				require.NoError(t, err)
				ids = append(ids, created.ID)
			}

			for i, state := range test.members {
				if state == "down" {
					require.NoError(t, service.SetMemberFailing(ids[i], true))
				}
			}

			read, err := service.GetLoadBalancer(member, balancer.ID)
			require.NoError(t, err)
			statuses := []domain.OperatingStatus{}
			for _, item := range read.Pools[0].Members {
				statuses = append(statuses, item.OperatingStatus)
			}
			assert.Equal(t, test.statuses, statuses)
			assert.Equal(t, test.pool, read.Pools[0].OperatingStatus)
			assert.Equal(t, test.pool, read.OperatingStatus)
			assert.Equal(t, online, read.Listeners[0].OperatingStatus)
		})
	}
}

func TestMemberHealthNeedsAWorkingMonitor(t *testing.T) {
	service, _ := newService(t)
	created, err := service.CreateLoadBalancer(member, populatedRequest())
	require.NoError(t, err)
	target := created.Pools[0].Members[0]

	require.NoError(t, service.SetMemberFailing(target.ID, true))
	require.NoError(t, service.SetMemberFailing(target.ID, false))
	recovered, err := service.GetLoadBalancer(member, created.ID)
	require.NoError(t, err)
	service.SetHoldOperations(true)
	require.NoError(t, service.DeleteMonitor(member, created.Pools[0].Monitor.ID))
	busy := service.SetMemberFailing(target.ID, true)
	require.NoError(t, service.FinishOperation(created.ID, false))
	unchecked := service.SetMemberFailing(target.ID, true)

	assert.Equal(t, domain.OperatingOnline, recovered.OperatingStatus)
	assert.ErrorIs(t, busy, app.ErrLoadBalancerBusy)
	assert.ErrorIs(t, unchecked, app.ErrMemberNotMonitored)
	assert.ErrorIs(t, service.SetMemberFailing("none", true), app.ErrMemberNotFound)
}

func TestLoadBalancerAddsUpListenerStatistics(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	first := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 80)
	second := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 81)
	counters := domain.Statistics{
		BytesIn: 1, BytesOut: 2, ActiveConnections: 3, TotalConnections: 4, RequestErrors: 5,
	}

	require.NoError(t, service.SetListenerStatistics(first.ID, counters))
	require.NoError(t, service.SetListenerStatistics(second.ID, counters))
	one, err := service.ListenerStats(reader, first.ID)
	require.NoError(t, err)
	total, err := service.LoadBalancerStats(reader, balancer.ID)
	require.NoError(t, err)
	_, foreign := service.LoadBalancerStats(other, balancer.ID)

	assert.Equal(t, counters, one)
	assert.Equal(t, counters.Plus(counters), total)
	assertRefused(t, foreign, app.KindForbidden, "Policy does not allow this request to be performed.")
	assert.ErrorIs(t, service.SetListenerStatistics("none", counters), app.ErrListenerNotFound)
}

func TestTooManyInlineL7RulesAreRefusedFirst(t *testing.T) {
	service, _ := newService(t)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	request := rejecting(listener.ID, "crowded")
	for range domain.MaxL7Rules + 1 {
		request.Rules = append(request.Rules, pathRule("/"))
	}

	_, err := service.CreateL7Policy(member, request)

	var refusal *app.Error
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, app.KindConflict, refusal.Kind)
}

func TestNullL7PolicyPositionIsAnEmptyUpdate(t *testing.T) {
	service, _ := newService(t)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	createL7Policy(t, service, rejecting(listener.ID, "first"))
	second := createL7Policy(t, service, rejecting(listener.ID, "second"))

	updated, err := service.UpdateL7Policy(member, second.ID, app.L7PolicyUpdate{
		Position: app.Field[int]{Given: true},
	})

	require.NoError(t, err)
	assert.Equal(t, 2, updated.Position)
	assert.Equal(t, domain.ProvisioningUpdate, updated.ProvisioningStatus)
}
