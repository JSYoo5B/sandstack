package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFormatEndpointURL(t *testing.T) {
	values := map[string]any{"project_id": "p", "tenant_id": "p", "user_id": "u", "public_endpoint": nil}
	unscoped := map[string]any{"user_id": "u"}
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
		"absent project":       {url: "http://host/$(project_id)s", unscoped: true, err: errOmittedEndpoint},
		"unknown key":          {url: "http://host/$(domain_id)s", err: errMalformedEndpoint},
		"unsupplied whitelist": {url: "http://host/$(compute_host)s", err: errMalformedEndpoint},
		"bare percent":         {url: "http://host/%20", err: errMalformedEndpoint},
		"trailing percent":     {url: "http://host/%", err: errMalformedEndpoint},
		"unclosed key":         {url: "http://host/$(project_id", err: errMalformedEndpoint},
		"padding":              {url: "http://host/$(project_id)3s$(user_id)-3s.", want: "http://host/  pu  ."},
		"zero flag":            {url: "http://host/$(project_id)03s", want: "http://host/  p"},
		"precision":            {url: "http://host/$(public_endpoint).2s", want: "http://host/No"},
		"representation":       {url: "http://host/$(project_id)5r$(public_endpoint)a", want: "http://host/  'p'None"},
		"length modifier":      {url: "http://host/$(project_id)ls", want: "http://host/p"},
		"huge width":           {url: "http://host/$(project_id)99999999999999999999s", err: errMalformedEndpoint},
		"huge precision":       {url: "http://host/$(project_id).2147483648s", err: errMalformedEndpoint},
		"longest precision":    {url: "http://host/$(project_id).2147483647s", want: "http://host/p"},
		"empty precision":      {url: "http://host/$(project_id).s", want: "http://host/"},
		"numeric conversion":   {url: "http://host/$(project_id)d", err: errMalformedEndpoint},
	} {
		t.Run(name, func(t *testing.T) {
			given, absent := values, []string(nil)
			if test.unscoped {
				given, absent = unscoped, optional
			}

			got, err := formatEndpointURL(test.url, given, absent)

			assert.ErrorIs(t, err, test.err)
			assert.Equal(t, test.want, got)
		})
	}
}
