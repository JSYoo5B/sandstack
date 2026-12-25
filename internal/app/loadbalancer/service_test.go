package loadbalancer_test

import (
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

const (
	projectID = "project"
	networkID = "network"
	subnetID  = "subnet"
)

var (
	member = app.Credentials{ProjectID: projectID, Roles: []string{"member", "reader"}}
	reader = app.Credentials{ProjectID: projectID, Roles: []string{"reader"}}
	other  = app.Credentials{ProjectID: "other", Roles: []string{"member", "reader"}}
	admin  = app.Credentials{ProjectID: "admin", Roles: []string{"admin"}}
)

// fakeNetworking has one network with one subnet and hands out its addresses.
type fakeNetworking struct {
	ports     map[string]app.Port
	createErr error
	deleteErr error
	insecure  bool
}

func (f *fakeNetworking) subnet() app.Subnet {
	return app.Subnet{
		ID: subnetID, NetworkID: networkID, CIDR: netip.MustParsePrefix("10.0.0.0/24"), FreeAddresses: 200,
	}
}

func (f *fakeNetworking) Network(_ app.Viewer, id string) (app.Network, bool) {
	return app.Network{
		ID: networkID, Subnets: []app.Subnet{f.subnet()}, PortSecurityDisabled: f.insecure,
	}, id == networkID
}

func (f *fakeNetworking) Subnet(_ app.Viewer, id string) (app.Subnet, bool) {
	return f.subnet(), id == subnetID
}

func (f *fakeNetworking) Port(_ app.Viewer, id string) (app.Port, bool) {
	port, found := f.ports[id]
	return port, found
}

func (f *fakeNetworking) HasSecurityGroup(app.Viewer, string) bool { return false }

func (f *fakeNetworking) HasQoSPolicy(app.Viewer, string) bool { return false }

func (f *fakeNetworking) CreateVIPPort(request app.VIPPortRequest) (app.Port, error) {
	if f.createErr != nil {
		return app.Port{}, f.createErr
	}
	number := len(f.ports) + 1
	port := app.Port{
		ID: fmt.Sprintf("port-%d", number), NetworkID: request.NetworkID,
		DeviceID: request.DeviceID, DeviceOwner: request.DeviceOwner,
	}
	for _, fixed := range request.FixedIPs {
		if fixed.Address == "" {
			fixed.Address = fmt.Sprintf("10.0.0.%d", number+9)
		}
		port.FixedIPs = append(port.FixedIPs, fixed)
	}
	f.ports[port.ID] = port
	return port, nil
}

func (f *fakeNetworking) UpdateVIPPort(string, string, app.VIPPortChange) error { return nil }

func (f *fakeNetworking) DeletePort(_, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.ports, id)
	return nil
}

func newService(t *testing.T) (*app.Service, *fakeNetworking) {
	t.Helper()
	return newServiceWith(t, nil)
}

func newServiceWith(t *testing.T, certificates app.Certificates) (*app.Service, *fakeNetworking) {
	t.Helper()
	policy, err := app.NewPolicy()
	require.NoError(t, err)
	networking := &fakeNetworking{ports: make(map[string]app.Port)}
	next := 0
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	service := app.New(networking, fakeHosting{}, certificates, policy, func() time.Time { return clock }, func() string {
		next++
		return fmt.Sprintf("id-%d", next)
	})
	return service, networking
}

func named(name string) app.Settings { return app.Settings{Name: name, Enabled: true} }

func createBalancer(t *testing.T, service *app.Service) app.LoadBalancerView {
	t.Helper()
	created, err := service.CreateLoadBalancer(member, app.LoadBalancerCreate{
		Settings: named("web"), VIP: app.VIPRequest{SubnetID: subnetID},
	})
	require.NoError(t, err)
	return created
}

func createPool(t *testing.T, service *app.Service, balancerID string) app.PoolView {
	t.Helper()
	created, err := service.CreatePool(member, app.PoolCreate{
		Settings: named("pool"), LoadBalancerID: balancerID,
		Protocol: domain.ProtocolHTTP, Algorithm: domain.AlgorithmRoundRobin,
	})
	require.NoError(t, err)
	return created
}

func assertRefused(t *testing.T, err error, kind app.ErrorKind, message string) {
	t.Helper()
	var refusal *app.Error
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, kind, refusal.Kind)
	assert.Equal(t, message, refusal.Message)
}

func TestCreateReportsPendingAndTheNextReadActive(t *testing.T) {
	service, networking := newService(t)

	created := createBalancer(t, service)

	assert.Equal(t, domain.ProvisioningCreate, created.ProvisioningStatus)
	assert.Equal(t, domain.OperatingOffline, created.OperatingStatus)
	assert.Equal(t, "10.0.0.10", created.VIP.Address)
	assert.Contains(t, networking.ports, created.VIP.PortID)
	read, err := service.GetLoadBalancer(member, created.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningActive, read.ProvisioningStatus)
	assert.Equal(t, domain.OperatingOnline, read.OperatingStatus)
}

func TestHeldOperationRefusesChangesUntilItFinishes(t *testing.T) {
	service, _ := newService(t)
	service.SetHoldOperations(true)
	balancer := createBalancer(t, service)
	name := "renamed"
	rename := app.LoadBalancerUpdate{SettingsUpdate: app.SettingsUpdate{Name: &name}}

	_, updateErr := service.UpdateLoadBalancer(member, balancer.ID, rename)
	_, poolErr := service.CreatePool(member, app.PoolCreate{
		LoadBalancerID: balancer.ID, Protocol: domain.ProtocolHTTP, Algorithm: domain.AlgorithmRoundRobin,
	})
	deleteErr := service.DeleteLoadBalancer(member, balancer.ID, false)

	state := "Invalid state PENDING_CREATE of loadbalancer resource " + balancer.ID
	assertRefused(t, updateErr, app.KindConflict, state)
	assertRefused(t, deleteErr, app.KindConflict, state)
	assertRefused(t, poolErr, app.KindConflict,
		"Load Balancer "+balancer.ID+" is immutable and cannot be updated.")

	require.NoError(t, service.FinishOperation(balancer.ID, false))
	updated, err := service.UpdateLoadBalancer(member, balancer.ID, rename)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningUpdate, updated.ProvisioningStatus)
	assert.Equal(t, name, updated.Name)
}

func TestFailedBalancerOperationAllowsOnlyDeletionAndFailover(t *testing.T) {
	service, networking := newService(t)
	service.SetHoldOperations(true)
	balancer := createBalancer(t, service)
	require.NoError(t, service.FinishOperation(balancer.ID, true))

	failed, err := service.GetLoadBalancer(member, balancer.ID)
	require.NoError(t, err)
	_, updateErr := service.UpdateLoadBalancer(member, balancer.ID, app.LoadBalancerUpdate{})
	memberFailover := service.FailoverLoadBalancer(member, balancer.ID)
	adminFailover := service.FailoverLoadBalancer(admin, balancer.ID)

	assert.Equal(t, domain.ProvisioningError, failed.ProvisioningStatus)
	assertRefused(t, updateErr, app.KindConflict, "Invalid state ERROR of loadbalancer resource "+balancer.ID)
	assertRefused(t, memberFailover, app.KindForbidden, "Policy does not allow this request to be performed.")
	require.NoError(t, adminFailover)
	require.NoError(t, service.FinishOperation(balancer.ID, true))

	require.NoError(t, service.DeleteLoadBalancer(member, balancer.ID, false))
	require.NoError(t, service.FinishOperation(balancer.ID, false))
	assert.Empty(t, networking.ports)
	assert.ErrorIs(t, service.FinishOperation(balancer.ID, false), app.ErrLoadBalancerNotFound)
}

func TestFailedChildLeavesTheRestActive(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	pool := createPool(t, service, balancer.ID)
	service.SetHoldOperations(true)
	created, err := service.CreateMember(member, pool.ID, app.MemberCreate{
		Settings: named("a"), Address: "10.0.0.50", ProtocolPort: 80, Weight: 1,
	})
	require.NoError(t, err)

	_, busyErr := service.CreateMember(member, pool.ID, app.MemberCreate{Address: "10.0.0.51", ProtocolPort: 80})
	require.NoError(t, service.FinishOperation(balancer.ID, true))

	assertRefused(t, busyErr, app.KindConflict, "Pool "+pool.ID+" is immutable and cannot be updated.")
	read, err := service.GetLoadBalancer(member, balancer.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningActive, read.ProvisioningStatus)
	assert.Equal(t, domain.ProvisioningActive, read.Pools[0].ProvisioningStatus)
	failed, err := service.GetMember(member, pool.ID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningError, failed.ProvisioningStatus)
	assert.ErrorIs(t, service.FinishOperation(balancer.ID, false), app.ErrOperationNotPending)
}

func populatedRequest() app.LoadBalancerCreate {
	return app.LoadBalancerCreate{
		Settings: named("web"), VIP: app.VIPRequest{NetworkID: networkID},
		Listeners: []app.ListenerCreate{{
			Settings: named("http"), Protocol: domain.ProtocolHTTP, ProtocolPort: 80,
			DefaultPool: &app.PoolCreate{Settings: app.Settings{Name: "pool"}, Reference: true},
		}},
		Pools: []app.PoolCreate{{
			Settings: named("pool"), Protocol: domain.ProtocolHTTP, Algorithm: domain.AlgorithmRoundRobin,
			Members: []app.MemberCreate{
				{Settings: named("a"), Address: "10.0.0.50", ProtocolPort: 80, Weight: 1, SubnetID: subnetID},
			},
			Monitor: &app.MonitorCreate{
				Settings: named("check"), Type: domain.MonitorHTTP, Delay: pointer(5), Timeout: pointer(3), MaxRetries: 3, MaxRetriesDown: 3,
			},
		}},
	}
}

func TestPopulatedCreateBuildsTheWholeTree(t *testing.T) {
	service, networking := newService(t)

	created, err := service.CreateLoadBalancer(member, populatedRequest())

	require.NoError(t, err)
	read, err := service.LoadBalancerStatus(member, created.ID)
	require.NoError(t, err)
	require.Len(t, read.Listeners, 1)
	require.Len(t, read.Pools, 1)
	pool := read.Pools[0]
	assert.Equal(t, pool.ID, read.Listeners[0].DefaultPoolID)
	assert.Equal(t, domain.OperatingOnline, pool.OperatingStatus)
	require.NotNil(t, pool.Monitor)
	assert.Equal(t, "/", pool.Monitor.URLPath)
	assert.Equal(t, domain.OperatingOnline, pool.Monitor.OperatingStatus)
	require.Len(t, pool.Members, 1)
	assert.Equal(t, domain.OperatingOnline, pool.Members[0].OperatingStatus)

	childrenErr := service.DeleteLoadBalancer(member, created.ID, false)
	require.NoError(t, service.DeleteLoadBalancer(member, created.ID, true))

	assertRefused(t, childrenErr, app.KindInvalid,
		"Validation failure: Cannot delete Load Balancer "+created.ID+" - it has children")
	assert.Empty(t, networking.ports)
	_, err = service.GetPool(member, pool.ID)
	assertRefused(t, err, app.KindNotFound, "Pool "+pool.ID+" not found.")
}

func TestRefusedPopulatedCreateLeavesNothingBehind(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*app.LoadBalancerCreate)
		message string
	}{
		"missing pool": {
			change:  func(r *app.LoadBalancerCreate) { r.Pools[0].Name = "another" },
			message: "Validation failure: Pool 'pool' was referenced but no full definition was found.",
		},
		"duplicate pools": {
			change:  func(r *app.LoadBalancerCreate) { r.Pools = append(r.Pools, r.Pools[0]) },
			message: "Validation failure: Pool names must be unique when creating a fully populated loadbalancer.",
		},
		"incomplete pool": {
			change:  func(r *app.LoadBalancerCreate) { r.Pools[0].Algorithm = "" },
			message: "Validation failure: Pool definition for 'pool' missing required attribute: lb_algorithm",
		},
		"protocol mismatch": {
			change: func(r *app.LoadBalancerCreate) { r.Listeners[0].Protocol = domain.ProtocolUDP },
			message: "Validation failure: The pool protocol 'HTTP' is invalid while " +
				"the listener protocol is 'UDP'.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, networking := newService(t)
			request := populatedRequest()
			test.change(&request)

			_, err := service.CreateLoadBalancer(member, request)

			assertRefused(t, err, app.KindInvalid, test.message)
			assert.Empty(t, networking.ports)
			pools, err := service.ListPools(member, "")
			require.NoError(t, err)
			assert.Empty(t, pools)
		})
	}
}

func TestVIPPlacementRefusals(t *testing.T) {
	for name, test := range map[string]struct {
		vip     app.VIPRequest
		prepare func(*fakeNetworking)
		kind    app.ErrorKind
		message string
	}{
		"nothing": {
			message: "Validation failure: VIP must contain one of: vip_port_id, vip_network_id, vip_subnet_id.",
		},
		"unknown subnet": {
			vip: app.VIPRequest{SubnetID: "missing"}, message: "Subnet missing not found.",
		},
		"port in use": {
			vip: app.VIPRequest{PortID: "taken"},
			prepare: func(f *fakeNetworking) {
				f.ports["taken"] = app.Port{ID: "taken", NetworkID: networkID, DeviceID: "server"}
			},
			message: "Validation failure: Port taken is already used by device server ",
		},
		"address conflict": {
			vip:     app.VIPRequest{SubnetID: subnetID, Address: "10.0.0.10"},
			prepare: func(f *fakeNetworking) { f.createErr = app.ErrVIPConflict },
			kind:    app.KindConflict,
			message: "The VIP IP address is already in use: " + app.ErrVIPConflict.Error(),
		},
		"driver failure": {
			vip:     app.VIPRequest{SubnetID: subnetID},
			prepare: func(f *fakeNetworking) { f.createErr = errors.New("no luck") },
			kind:    app.KindDriver, message: "Provider 'amphora' reports error: no luck",
		},
		"port security": {
			vip:     app.VIPRequest{SubnetID: subnetID},
			prepare: func(f *fakeNetworking) { f.insecure = true },
			kind:    app.KindDriver,
			message: "Provider 'amphora' reports error: Port security must be enabled on the VIP network.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, networking := newService(t)
			if test.prepare != nil {
				test.prepare(networking)
			}

			_, err := service.CreateLoadBalancer(member, app.LoadBalancerCreate{VIP: test.vip})

			assertRefused(t, err, test.kind, test.message)
			listed, err := service.ListLoadBalancers(member, "")
			require.NoError(t, err)
			assert.Empty(t, listed)
		})
	}
}

func TestDeletionKeepsAPortTheClientSupplied(t *testing.T) {
	service, networking := newService(t)
	networking.ports["mine"] = app.Port{
		ID: "mine", NetworkID: networkID, FixedIPs: []app.FixedIP{{SubnetID: subnetID, Address: "10.0.0.77"}},
	}
	created, err := service.CreateLoadBalancer(member, app.LoadBalancerCreate{VIP: app.VIPRequest{PortID: "mine"}})
	require.NoError(t, err)

	require.NoError(t, service.DeleteLoadBalancer(member, created.ID, false))

	assert.Equal(t, "10.0.0.77", created.VIP.Address)
	assert.Contains(t, networking.ports, "mine")
}

func TestQuotaLimitsEachResource(t *testing.T) {
	service, _ := newService(t)
	one := 1
	_, err := service.UpdateQuota(admin, projectID, app.QuotaUpdate{LoadBalancer: &one, Member: &one})
	require.NoError(t, err)
	balancer := createBalancer(t, service)
	pool := createPool(t, service, balancer.ID)

	_, balancerErr := service.CreateLoadBalancer(member, app.LoadBalancerCreate{VIP: app.VIPRequest{SubnetID: subnetID}})
	batchErr := service.ReplaceMembers(member, pool.ID, []app.MemberCreate{
		{Address: "10.0.0.50", ProtocolPort: 80}, {Address: "10.0.0.51", ProtocolPort: 80},
	}, false)
	_, memberErr := service.UpdateQuota(member, projectID, app.QuotaUpdate{})

	assertRefused(t, balancerErr, app.KindForbidden, "Quota has been met for resources: Load Balancer")
	assertRefused(t, batchErr, app.KindForbidden, "Quota has been met for resources: Member")
	assertRefused(t, memberErr, app.KindForbidden, "Policy does not allow this request to be performed.")
	require.NoError(t, service.DeleteQuota(admin, projectID))
	assertRefused(t, service.DeleteQuota(admin, "unseen"), app.KindNotFound, "Quotas unseen not found.")
	restored, err := service.GetQuota(member, projectID)
	require.NoError(t, err)
	assert.Equal(t, domain.DefaultQuota(), restored.Quota)
}

func TestReplaceMembersMatchesByAddressAndPort(t *testing.T) {
	service, _ := newService(t)
	pool := createPool(t, service, createBalancer(t, service).ID)
	batch := func(additive bool, addresses ...string) {
		t.Helper()
		requests := []app.MemberCreate{}
		for _, address := range addresses {
			requests = append(requests, app.MemberCreate{
				Settings: named(""), Address: address, ProtocolPort: 80, Weight: len(addresses),
			})
		}
		require.NoError(t, service.ReplaceMembers(member, pool.ID, requests, additive))
	}
	read := func() map[string]domain.Member {
		t.Helper()
		listed, err := service.ListMembers(member, pool.ID)
		require.NoError(t, err)
		found := make(map[string]domain.Member)
		for _, item := range listed {
			found[item.Address] = item
		}
		return found
	}

	batch(false, "10.0.0.50", "10.0.0.51")
	first := read()
	batch(false, "10.0.0.51")
	second := read()
	batch(true, "10.0.0.52")
	third := read()

	require.Len(t, first, 2)
	require.Len(t, second, 1)
	assert.Equal(t, first["10.0.0.51"].ID, second["10.0.0.51"].ID)
	assert.Equal(t, 1, second["10.0.0.51"].Weight)
	assert.Len(t, third, 2)
}

func TestMonitorTypeFollowsThePoolProtocol(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	pool := createPool(t, service, balancer.ID)
	create := func(kind, method string) error {
		_, err := service.CreateMonitor(member, app.MonitorCreate{
			Settings: named("check"), PoolID: pool.ID, Type: kind, HTTPMethod: method, Delay: pointer(5), Timeout: pointer(3), MaxRetries: 3, MaxRetriesDown: 3,
		})
		return err
	}

	datagramErr := create(domain.MonitorUDPConnect, "")
	optionErr := create(domain.MonitorTCP, "GET")
	created := create(domain.MonitorTCP, "")
	duplicateErr := create(domain.MonitorTCP, "")

	assertRefused(t, datagramErr, app.KindInvalid,
		"Validation failure: The UDP-CONNECT type is only supported for pools of type UDP/SCTP.")
	assertRefused(t, optionErr, app.KindInvalid,
		"http_method is not a valid option for health monitors of type TCP")
	require.NoError(t, created)
	assertRefused(t, duplicateErr, app.KindConflict, "This pool already has a health monitor")
}

func TestListenerRules(t *testing.T) {
	for name, test := range map[string]struct {
		request app.ListenerCreate
		kind    app.ErrorKind
		message string
	}{
		"port in use": {
			request: app.ListenerCreate{Protocol: domain.ProtocolTCP, ProtocolPort: 80},
			kind:    app.KindConflict,
			message: "Another Listener on this Load Balancer is already using protocol HTTP and protocol_port 80",
		},
		"missing certificate": {
			request: app.ListenerCreate{Protocol: domain.ProtocolTerminatedHTTPS, ProtocolPort: 443},
			message: "Validation failure: An SNI or default certificate container reference must " +
				"be provided for TERMINATED_HTTPS protocol listeners.",
		},
		"certificate on HTTP": {
			request: app.ListenerCreate{
				Protocol: domain.ProtocolHTTP, ProtocolPort: 8080, DefaultTLSContainerRef: "ref",
			},
			message: "Validation failure: Certificate container references are not allowed on HTTP protocol listeners.",
		},
		"unknown pool": {
			request: app.ListenerCreate{Protocol: domain.ProtocolHTTP, ProtocolPort: 8080, DefaultPoolID: "missing"},
			kind:    app.KindNotFound, message: "Pool missing not found.",
		},
		"foreign CIDR family": {
			request: app.ListenerCreate{
				Protocol: domain.ProtocolHTTP, ProtocolPort: 8080, AllowedCIDRs: []string{"2001:db8::/64"},
			},
			message: "Validation failure: CIDR 2001:db8::/64 IP version incompatible with all VIPs " +
				"['10.0.0.10'] IP version.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, _ := newService(t)
			balancer := createBalancer(t, service)
			_, err := service.CreateListener(member, app.ListenerCreate{
				LoadBalancerID: balancer.ID, Protocol: domain.ProtocolHTTP, ProtocolPort: 80,
			})
			require.NoError(t, err)
			test.request.LoadBalancerID = balancer.ID

			_, err = service.CreateListener(member, test.request)

			assertRefused(t, err, test.kind, test.message)
		})
	}
}

func TestTLSListenerKeepsOpaqueReferences(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)

	created, err := service.CreateListener(member, app.ListenerCreate{
		LoadBalancerID: balancer.ID, Protocol: domain.ProtocolTerminatedHTTPS, ProtocolPort: 443,
		DefaultTLSContainerRef: "http://keys/v1/containers/none",
	})

	require.NoError(t, err)
	assert.Equal(t, "http://keys/v1/containers/none", created.DefaultTLSContainerRef)
	assert.Equal(t, []string{"TLSv1.2", "TLSv1.3"}, created.Versions)
}

func TestPoolDeletionClearsTheListener(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	listener, err := service.CreateListener(member, app.ListenerCreate{
		Settings: named("http"), LoadBalancerID: balancer.ID, Protocol: domain.ProtocolHTTP, ProtocolPort: 80,
	})
	require.NoError(t, err)
	request := app.PoolCreate{
		ListenerID: listener.ID, Protocol: domain.ProtocolHTTP, Algorithm: domain.AlgorithmRoundRobin,
	}
	pool, err := service.CreatePool(member, request)
	require.NoError(t, err)

	_, secondErr := service.CreatePool(member, request)
	require.NoError(t, service.DeletePool(member, pool.ID))

	assertRefused(t, secondErr, app.KindConflict, "This listener already has a default pool")
	read, err := service.GetListener(member, listener.ID)
	require.NoError(t, err)
	assert.Empty(t, read.DefaultPoolID)
}

func TestProjectsAndRolesLimitAccess(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)

	_, readerErr := service.GetLoadBalancer(reader, balancer.ID)
	_, otherErr := service.GetLoadBalancer(other, balancer.ID)
	writeErr := service.DeleteLoadBalancer(reader, balancer.ID, false)
	otherList, listErr := service.ListLoadBalancers(other, "")
	_, foreignErr := service.ListLoadBalancers(other, projectID)
	adminList, adminErr := service.ListLoadBalancers(admin, "")

	const forbidden = "Policy does not allow this request to be performed."
	assert.NoError(t, readerErr)
	assertRefused(t, otherErr, app.KindForbidden, forbidden)
	assertRefused(t, writeErr, app.KindForbidden, forbidden)
	require.NoError(t, listErr)
	assert.Empty(t, otherList)
	assertRefused(t, foreignErr, app.KindForbidden, forbidden)
	require.NoError(t, adminErr)
	assert.Len(t, adminList, 1)
}

func TestResetForgetsEverything(t *testing.T) {
	service, _ := newService(t)
	service.SetHoldOperations(true)
	createBalancer(t, service)

	service.Reset()

	listed, err := service.ListLoadBalancers(member, "")
	require.NoError(t, err)
	assert.Empty(t, listed)
	created := createBalancer(t, service)
	read, err := service.GetLoadBalancer(member, created.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningActive, read.ProvisioningStatus)
}
