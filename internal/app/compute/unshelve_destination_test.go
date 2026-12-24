package compute_test

import (
	"testing"
	"time"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	"github.com/stretchr/testify/assert"
)

func TestUnshelveDestinationRefusalTexts(t *testing.T) {
	allow := func() bool { return true }
	for _, test := range []struct {
		name        string
		state       domain.Status
		destination app.ServerUnshelve
		want        string
	}{
		{
			name: "zone on a shelved server", state: domain.StatusShelved,
			destination: app.ServerUnshelve{SetZone: true},
			want: `Specifying an availability zone or a host when unshelving server "server" ` +
				`with status "shelved" is not supported. The server status must be SHELVED_OFFLOADED.`,
		},
		{
			name: "host outside the pinned zone", state: domain.StatusShelvedOffloaded,
			destination: app.ServerUnshelve{Host: app.ComputeHost, AuthorizeHost: allow},
			want:        `Host "` + app.ComputeHost + `" is not in the availability zone "a\b".`,
		},
		{
			name: "host with an empty zone name", state: domain.StatusShelvedOffloaded,
			destination: app.ServerUnshelve{
				SetZone: true, EmptyZone: true, Host: app.ComputeHost, AuthorizeHost: allow,
			},
			want: `Host "` + app.ComputeHost + `" is not in the availability zone "".`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			compute := app.New(domain.Server{
				ID: "server", ProjectID: "project", State: test.state, RequestedZone: `a\b`,
			}, time.Now, nil)
			servers := app.NewServers(compute, nil, nil, nil, nil, nil, nil)

			err := servers.UnshelveTo(app.ActionRequest{ProjectID: "project"}, "server", test.destination)

			assert.EqualError(t, err, test.want)
		})
	}
}
