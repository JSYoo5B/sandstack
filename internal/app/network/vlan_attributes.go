package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrVLANTransparentWithQinQ     = errors.New("vlan_transparent and qinq are exclusive")
	ErrVLANTransparencyUnsupported = errors.New("backend does not support VLAN transparency")
	ErrVLANQinQUnsupported         = errors.New("backend does not support VLAN QinQ")
)

// checkVLANAttributes applies the OVN driver's network type limits.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L219-L236
func checkVLANAttributes(transparent, qinq bool, segments []domain.Segment) error {
	networkType := ""
	switch len(segments) {
	case 0:
		networkType = domain.NetworkTypeGeneve
	case 1:
		networkType = segments[0].NetworkType
	}
	supported := []string{domain.NetworkTypeLocal, domain.NetworkTypeGeneve, "vxlan", domain.NetworkTypeVLAN}
	switch {
	case transparent && qinq:
		return ErrVLANTransparentWithQinQ
	case transparent && !slices.Contains(supported, networkType):
		return ErrVLANTransparencyUnsupported
	case qinq && networkType != domain.NetworkTypeVLAN:
		return ErrVLANQinQUnsupported
	}
	return nil
}
