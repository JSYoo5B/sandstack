package compute_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/utils.py#L307-L340
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2134-L2143
func TestHostnameFollowsNovaSanitization(t *testing.T) {
	for _, test := range []struct {
		name     string
		hostname string
		want     string
	}{
		{name: "Web Server_1.example", want: "web-server-1-example"},
		{name: "--Leading.and.trailing--", want: "leading-and-trailing"},
		{name: "café+bar!", want: "cafébar"},
		{name: "서버", want: "Server-id"},
		{name: strings.Repeat("a", 70), want: strings.Repeat("a", 63)},
		{name: "renamed", hostname: "kept", want: "kept"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := app.Hostname(domain.Server{ID: "id", Name: test.name, Hostname: test.hostname})

			assert.Equal(t, test.want, got)
		})
	}
}
