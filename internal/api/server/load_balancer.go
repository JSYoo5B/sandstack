package server

import (
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/go-chi/chi/v5"

	apiloadbalancer "github.com/JSYoo5B/sandstack/internal/api/loadbalancer"
	apploadbalancer "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	appnetwork "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/domain/network"
)

func loadBalancerCatalog(config Config) []identity.CatalogEntry {
	if !config.LoadBalancer {
		return nil
	}
	return []identity.CatalogEntry{{
		ServiceID:  "5a0c1f7de2b84f3c9d6e7b1a42f08c35",
		EndpointID: "c47e92d1b0a64e58837f5d2c19ab60e4",
		Type:       "load-balancer",
		Name:       "octavia",
		Path:       apiloadbalancer.CatalogPath,
	}}
}

func newLoadBalancers(
	networks *appnetwork.Service, hosting amphoraHosting, keys keyManager, now func() time.Time,
) (*apploadbalancer.Service, error) {
	policy, err := apploadbalancer.NewPolicy()
	if err != nil {
		return nil, err
	}
	certificates, err := keys.certificates()
	if err != nil {
		return nil, err
	}
	return apploadbalancer.New(
		vipNetworking{networks: networks}, hosting, certificates, policy, now, randomUUID), nil
}

func registerLoadBalancerControls(router chi.Router, service *apploadbalancer.Service) {
	const holdPath = "/load-balancer/hold-operations"
	hold := func(w http.ResponseWriter, r *http.Request) {
		service.SetHoldOperations(r.Method == http.MethodPut)
		noContent(w, r)
	}
	router.Put(holdPath, hold)
	router.Delete(holdPath, hold)
	finish := func(failed bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			err := service.FinishOperation(controlPathParam(r, "resourceID"), failed)
			switch {
			case errors.Is(err, apploadbalancer.ErrLoadBalancerNotFound):
				http.Error(w, "Load balancer not found", http.StatusNotFound)
			case errors.Is(err, apploadbalancer.ErrOperationNotPending):
				http.Error(w, "Load balancer has no pending operation", http.StatusConflict)
			case err != nil:
				http.Error(w, "Unable to finish the load balancer operation", http.StatusInternalServerError)
			default:
				noContent(w, r)
			}
		}
	}
	const balancerPath = "/load-balancer/loadbalancers/{resourceID}"
	router.Put(balancerPath+"/complete-operation", finish(false))
	router.Put(balancerPath+"/fail-operation", finish(true))
	registerLoadBalancerHealthControls(router, service)
}

// vipNetworking gives load balancers the part of Networking they use.
type vipNetworking struct {
	networks *appnetwork.Service
}

func (n vipNetworking) Network(viewer apploadbalancer.Viewer, id string) (apploadbalancer.Network, bool) {
	found, err := n.networks.VisibleNetwork(appnetwork.Caller(viewer), id)
	if err != nil {
		return apploadbalancer.Network{}, false
	}
	result := apploadbalancer.Network{ID: found.ID, PortSecurityDisabled: found.PortSecurityDisabled}
	for _, subnetID := range found.SubnetIDs {
		if subnet, ok := n.Subnet(viewer, subnetID); ok {
			result.Subnets = append(result.Subnets, subnet)
		}
	}
	return result, true
}

func (n vipNetworking) Subnet(viewer apploadbalancer.Viewer, id string) (apploadbalancer.Subnet, bool) {
	filter := appnetwork.SubnetListFilter{IDs: []string{id}, AllProjects: viewer.Admin}
	subnets := n.networks.ListSubnets(viewer.ProjectID, filter)
	if len(subnets) != 1 {
		return apploadbalancer.Subnet{}, false
	}
	subnet := subnets[0]
	return apploadbalancer.Subnet{
		ID: subnet.ID, NetworkID: subnet.NetworkID, CIDR: subnet.CIDR,
		FreeAddresses: n.freeAddresses(subnet.NetworkID, subnet.ID),
	}, true
}

func (n vipNetworking) freeAddresses(networkID, subnetID string) int {
	filter := appnetwork.IPAvailabilityFilter{NetworkIDs: []string{networkID}}
	for _, availability := range n.networks.ListIPAvailabilities(filter) {
		for _, subnet := range availability.Subnets {
			if subnet.SubnetID != subnetID {
				continue
			}
			if !subnet.TotalIPs.IsInt64() {
				return 1 << 30
			}
			return int(subnet.TotalIPs.Int64()) - subnet.UsedIPs
		}
	}
	return 0
}

func (n vipNetworking) Port(viewer apploadbalancer.Viewer, id string) (apploadbalancer.Port, bool) {
	port, err := n.networks.VisiblePort(appnetwork.Caller(viewer), id)
	return describeVIPPort(port), err == nil
}

func describeVIPPort(port network.Port) apploadbalancer.Port {
	described := apploadbalancer.Port{
		ID: port.ID, NetworkID: port.NetworkID, ProjectID: port.ProjectID,
		DeviceID: port.DeviceID, DeviceOwner: port.DeviceOwner, QoSPolicyID: port.QoSPolicyID,
	}
	for _, fixed := range port.FixedIPs() {
		described.FixedIPs = append(described.FixedIPs, apploadbalancer.FixedIP{
			SubnetID: fixed.SubnetID, Address: fixed.Address.String(),
		})
	}
	return described
}

func (n vipNetworking) HasSecurityGroup(viewer apploadbalancer.Viewer, id string) bool {
	if viewer.Admin {
		_, found := n.networks.SecurityGroupTarget(viewer.ProjectID, id)
		return found
	}
	_, err := n.networks.GetSecurityGroup(viewer.ProjectID, id)
	return err == nil
}

func (n vipNetworking) HasQoSPolicy(viewer apploadbalancer.Viewer, id string) bool {
	if viewer.Admin {
		_, found := n.networks.QoSPolicyTarget(viewer.ProjectID, id)
		return found
	}
	_, err := n.networks.GetQoSPolicy(viewer.ProjectID, id)
	return err == nil
}

func (n vipNetworking) CreateVIPPort(request apploadbalancer.VIPPortRequest) (apploadbalancer.Port, error) {
	fixedIPs := []appnetwork.FixedIPRequest{}
	for _, fixed := range request.FixedIPs {
		wanted := appnetwork.FixedIPRequest{SubnetID: fixed.SubnetID}
		if fixed.Address != "" {
			address, err := netip.ParseAddr(fixed.Address)
			if err != nil {
				return apploadbalancer.Port{}, err
			}
			wanted.Address = address
		}
		fixedIPs = append(fixedIPs, wanted)
	}
	create := appnetwork.PortCreate{
		Name: request.Name, AdminDown: true, FixedIPs: &fixedIPs,
		DeviceID: request.DeviceID, DeviceOwner: request.DeviceOwner,
		// Octavia creates the port as its own service user.
		Admin: true, AnyNetwork: true,
	}
	if len(request.SecurityGroupIDs) > 0 {
		create.SecurityGroups = &request.SecurityGroupIDs
	}
	if request.QoSPolicyID != "" {
		create.QoS = &appnetwork.QoSAttachment{
			PolicyID: request.QoSPolicyID, ProjectID: request.ProjectID, AllProjects: true, Admin: true,
		}
	}
	port, err := n.networks.CreatePortWithRequest(request.ProjectID, request.NetworkID, create)
	switch {
	case errors.Is(err, appnetwork.ErrPortIPAlreadyAllocated):
		return apploadbalancer.Port{}, vipConflict(err.Error())
	case errors.Is(err, appnetwork.ErrPortIPExhausted):
		return apploadbalancer.Port{}, vipConflict(
			"No more IP addresses available on network " + request.NetworkID + ".")
	case errors.Is(err, appnetwork.ErrPortOverQuota):
		return apploadbalancer.Port{}, vipConflict("Quota exceeded for resources: ['port'].")
	}
	return describeVIPPort(port), err
}

// vipConflict is a port refusal that Neutron answers with 409.
type vipConflict string

func (e vipConflict) Error() string { return string(e) }

func (e vipConflict) Is(target error) bool { return target == apploadbalancer.ErrVIPConflict }

func (n vipNetworking) UpdateVIPPort(projectID, portID string, change apploadbalancer.VIPPortChange) error {
	port, err := n.networks.VisiblePort(appnetwork.Caller{Admin: true}, portID)
	if err != nil {
		return err
	}
	update := appnetwork.PortUpdate{SecurityGroups: change.SecurityGroupIDs, Admin: true, AnyProject: true}
	if change.QoSPolicyID != nil {
		update.QoS = &appnetwork.QoSAttachment{
			PolicyID: *change.QoSPolicyID, ProjectID: projectID, AllProjects: true, Admin: true,
		}
	}
	_, err = n.networks.UpdatePort(port.ProjectID, portID, update)
	return err
}

func (n vipNetworking) DeletePort(projectID, portID string) error {
	err := n.networks.DeletePort(projectID, portID)
	if errors.Is(err, appnetwork.ErrPortNotFound) {
		return nil
	}
	return err
}
