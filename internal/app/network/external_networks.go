package network

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrRBACExternalInUse = fmt.Errorf("routers depend on the external network policy: %w", ErrRBACPolicyInUse)

var ErrRBACDefaultExternal = fmt.Errorf("default external network policy must be shared to everyone: %w", ErrRBACPolicyInUse)

type ExternalNetworkInUseError struct{ NetworkID string }

func (e *ExternalNetworkInUseError) Error() string {
	return "external network " + e.NetworkID + " has gateway ports"
}

func (s *Service) setExternalLocked(network *domain.Network, external, allowAll bool) error {
	if network.External == external {
		return nil
	}
	if !external && s.hasGatewayPortLocked(network.ID) {
		return &ExternalNetworkInUseError{NetworkID: network.ID}
	}
	network.External = external
	for _, subnetID := range network.SubnetIDs {
		subnet := s.subnets[subnetID]
		subnet.External = external
		s.subnets[subnetID] = subnet
	}
	if !external {
		network.IsDefault = false
		for id, policy := range s.rbacPolicies {
			if policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == network.ID &&
				policy.Action == domain.RBACActionAccessExternal {
				delete(s.rbacPolicies, id)
			}
		}
		return nil
	}
	if allowAll {
		return s.addExternalPolicyLocked(network.ProjectID, network.ID)
	}
	return nil
}

func (s *Service) addExternalPolicyLocked(projectID, networkID string) error {
	id, err := s.allocateID(nil)
	if err != nil {
		return err
	}
	s.rbacPolicies[id] = domain.RBACPolicy{
		ID: id, ProjectID: projectID, ObjectType: domain.RBACObjectNetwork, ObjectID: networkID,
		TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessExternal,
	}
	return nil
}

func (s *Service) hasGatewayPortLocked(networkID string) bool {
	for _, port := range s.ports {
		if port.NetworkID == networkID && port.DeviceOwner == domain.DeviceOwnerRouterGateway {
			return true
		}
	}
	return false
}

func (s *Service) gatewayRouterProjectsLocked(networkID string) []string {
	var projects []string
	for _, router := range s.routers {
		if _, found := gatewayOnNetwork(router, networkID); found {
			projects = append(projects, router.ProjectID)
		}
	}
	return projects
}

func (s *Service) externalPolicyTargetsLocked(networkID, exceptID string) []string {
	var targets []string
	for _, policy := range s.rbacPolicies {
		if policy.ID != exceptID && policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == networkID &&
			policy.Action == domain.RBACActionAccessExternal {
			targets = append(targets, policy.TargetProject)
		}
	}
	return targets
}

func (s *Service) networkExternalTo(network domain.Network, projectID string) bool {
	if !network.External {
		return false
	}
	targets := s.externalPolicyTargetsLocked(network.ID, "")
	return slices.Contains(targets, domain.RBACTargetAllProjects) || slices.Contains(targets, projectID)
}

func (s *Service) ensureExternalTargetReleasable(policy domain.RBACPolicy, newTarget string) error {
	routerProjects := s.gatewayRouterProjectsLocked(policy.ObjectID)
	others := s.externalPolicyTargetsLocked(policy.ObjectID, policy.ID)
	if policy.TargetProject != domain.RBACTargetAllProjects {
		if slices.Contains(others, domain.RBACTargetAllProjects) {
			return nil
		}
		if slices.Contains(routerProjects, policy.TargetProject) {
			return ErrRBACExternalInUse
		}
		return nil
	}
	if s.networks[policy.ObjectID].IsDefault {
		return ErrRBACDefaultExternal
	}
	if newTarget != "" {
		others = append(others, newTarget)
	}
	for _, project := range routerProjects {
		if !slices.Contains(others, project) {
			return ErrRBACExternalInUse
		}
	}
	return nil
}

func (s *Service) restoreExternalPolicy() {
	if !s.external.External {
		return
	}
	id := fixturePolicyID(domain.RBACActionAccessExternal, s.external.ID)
	s.rbacPolicies[id] = domain.RBACPolicy{
		ID: id, ProjectID: s.external.ProjectID, ObjectType: domain.RBACObjectNetwork,
		ObjectID: s.external.ID, TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessExternal,
	}
}

func fixturePolicyID(action, objectID string) string {
	sum := sha1.Sum([]byte(action + ":" + objectID))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	text := hex.EncodeToString(sum[:16])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}
