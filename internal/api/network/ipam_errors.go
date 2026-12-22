package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func writeIPAMError(w http.ResponseWriter, err error) bool {
	var exhausted *app.PortIPExhaustedError
	var networkIP *app.PortInvalidIPForNetworkError
	var subnetIP *app.PortInvalidIPForSubnetError
	var floatingIP *app.FloatingIPInvalidIPForSubnetError
	var noServiceSubnet *app.NoServiceSubnetError
	var automatic *app.AutoAddressSubnetError
	switch {
	case errors.As(err, &noServiceSubnet):
		writeError(w, http.StatusConflict, "IpAddressGenerationFailureNoMatchingSubnet", noServiceSubnet.Error())
	case errors.As(err, &automatic):
		writeError(w, http.StatusBadRequest, "AllocationOnAutoAddressSubnet", automatic.Error())
	case errors.As(err, &exhausted):
		writeError(w, http.StatusConflict, "IpAddressGenerationFailure",
			fmt.Sprintf("No more IP addresses available on network %s.", exhausted.NetworkID))
	case errors.As(err, &networkIP):
		writeError(w, http.StatusBadRequest, "InvalidIpForNetwork", fmt.Sprintf(
			"IP address %s is not a valid IP for any of the subnets on the specified network.", networkIP.Address))
	case errors.As(err, &subnetIP):
		writeError(w, http.StatusBadRequest, "InvalidIpForSubnet",
			fmt.Sprintf("IP address %s is not a valid IP for the specified subnet.", subnetIP.Address))
	case errors.As(err, &floatingIP):
		writeError(w, http.StatusBadRequest, "InvalidIpForSubnet",
			fmt.Sprintf("IP address %s is not a valid IP for the specified subnet.", floatingIP.Address))
	default:
		return false
	}
	return true
}
