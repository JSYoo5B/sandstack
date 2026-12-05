package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestFormatEndpointURL(t *testing.T) {
	values := map[string]string{"project_id": "p", "tenant_id": "p", "user_id": "u", "public_endpoint": "None"}
	unscoped := map[string]string{"user_id": "u"}
	optional := []string{"tenant_id", "project_id"}

	for name, test := range map[string]struct {
		url      string
		unscoped bool
		want     string
		err      error
	}{
		"plain":                {url: "http://host/v1", want: "http://host/v1"},
		"project":              {url: "http://host/$(project_id)s/$(user_id)s", want: "http://host/p/u"},
		"percent form":         {url: "http://host/%(tenant_id)s", want: "http://host/p"},
		"escaped percent":      {url: "http://host/a%%b", want: "http://host/a%b"},
		"absent project":       {url: "http://host/$(project_id)s", unscoped: true, err: domain.ErrOmittedEndpoint},
		"unknown key":          {url: "http://host/$(domain_id)s", err: domain.ErrMalformedEndpoint},
		"unsupplied whitelist": {url: "http://host/$(compute_host)s", err: domain.ErrMalformedEndpoint},
		"bare percent":         {url: "http://host/%20", err: domain.ErrMalformedEndpoint},
		"trailing percent":     {url: "http://host/%", err: domain.ErrMalformedEndpoint},
		"unclosed key":         {url: "http://host/$(project_id", err: domain.ErrMalformedEndpoint},
		"other conversion":     {url: "http://host/$(project_id)d", err: domain.ErrMalformedEndpoint},
	} {
		t.Run(name, func(t *testing.T) {
			given, absent := values, []string(nil)
			if test.unscoped {
				given, absent = unscoped, optional
			}

			got, err := domain.FormatEndpointURL(test.url, given, absent)

			assert.ErrorIs(t, err, test.err)
			assert.Equal(t, test.want, got)
		})
	}
}
