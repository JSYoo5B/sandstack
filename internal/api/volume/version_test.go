package volume

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionAtLeastComparesMajorThenMinor(t *testing.T) {
	version := Version{Major: 3, Minor: 27}

	assert.True(t, version.AtLeast(3, 0))
	assert.True(t, version.AtLeast(3, 27))
	assert.False(t, version.AtLeast(3, 28))
	assert.True(t, version.AtLeast(2, 99))
	assert.False(t, version.AtLeast(4, 0))
	assert.Equal(t, "3.27", version.String())
}

func TestNegotiateVersionSelectsRequestedVolumeVersion(t *testing.T) {
	maximum := Version{Major: 3, Minor: 44}

	for _, test := range []struct {
		name   string
		values []string
		want   Version
	}{
		{"absent header", nil, Version{Major: 3, Minor: 0}},
		{"explicit minimum", []string{"volume 3.0"}, Version{Major: 3, Minor: 0}},
		{"explicit middle", []string{"volume 3.27"}, Version{Major: 3, Minor: 27}},
		{"explicit maximum", []string{"volume 3.44"}, maximum},
		{"latest", []string{"volume latest"}, maximum},
		{"first of several services", []string{"compute 2.22, volume 3.5, identity 3.0"}, Version{Major: 3, Minor: 5}},
		{"first volume entry", []string{"volume 3.1,volume 3.2"}, Version{Major: 3, Minor: 1}},
		{"repeated header lines", []string{"compute 2.1", "volume 3.9"}, Version{Major: 3, Minor: 9}},
		{"service substring", []string{"volumev3 3.4"}, Version{Major: 3, Minor: 4}},
		{"surrounding whitespace", []string{"  volume \t 3.3  "}, Version{Major: 3, Minor: 3}},
	} {
		t.Run(test.name, func(t *testing.T) {
			version, err := negotiateVersion(test.values, maximum)

			require.Nil(t, err)
			assert.Equal(t, test.want, version)
		})
	}
}

func TestNegotiateVersionRejectsUnsupportedRequests(t *testing.T) {
	maximum := Version{Major: 3, Minor: 44}

	for _, test := range []struct {
		name   string
		values []string
		want   versionError
	}{
		{"no volume entry", []string{"compute 2.22, identity 2.3"}, versionError{
			status: http.StatusBadRequest, kind: "badRequest", message: malformedRequestMessage,
		}},
		{"empty header", []string{""}, versionError{
			status: http.StatusBadRequest, kind: "badRequest", message: malformedRequestMessage,
		}},
		{"capitalized service", []string{"Volume 3.0"}, versionError{
			status: http.StatusBadRequest, kind: "badRequest", message: malformedRequestMessage,
		}},
		{"service without version", []string{"volume"}, versionError{
			status: http.StatusInternalServerError, kind: "computeFault", message: internalErrorMessage,
		}},
		{"extra field", []string{"volume 3.0 extra"}, versionError{
			status: http.StatusInternalServerError, kind: "computeFault", message: internalErrorMessage,
		}},
		{"three components", []string{"volume 2.0.1"}, versionError{
			status: http.StatusBadRequest, kind: "badRequest",
			message: "API Version String 2.0.1 is of invalid format. Must be of format MajorNum.MinorNum.",
		}},
		{"leading zero", []string{"volume 3.01"}, versionError{
			status: http.StatusBadRequest, kind: "badRequest",
			message: "API Version String 3.01 is of invalid format. Must be of format MajorNum.MinorNum.",
		}},
		{"capitalized latest", []string{"volume LATEST"}, versionError{
			status: http.StatusBadRequest, kind: "badRequest",
			message: "API Version String LATEST is of invalid format. Must be of format MajorNum.MinorNum.",
		}},
		{"above maximum", []string{"volume 3.45"}, versionError{
			status: http.StatusNotAcceptable, kind: "computeFault",
			message: "Version 3.45 is not supported by the API. Minimum is 3.0 and maximum is 3.44.",
			echo:    "3.45",
		}},
		{"below minimum", []string{"volume 2.0"}, versionError{
			status: http.StatusNotAcceptable, kind: "computeFault",
			message: "Version 2.0 is not supported by the API. Minimum is 3.0 and maximum is 3.44.",
			echo:    "2.0",
		}},
		{"beyond integer range", []string{"volume 3.99999999999999999999"}, versionError{
			status: http.StatusNotAcceptable, kind: "computeFault",
			message: "Version 3.99999999999999999999 is not supported by the API. " +
				"Minimum is 3.0 and maximum is 3.44.",
			echo: "3.99999999999999999999",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := negotiateVersion(test.values, maximum)

			require.NotNil(t, err)
			assert.Equal(t, test.want, *err)
		})
	}
}

func TestAcceptVersionStoresNegotiatedVersionInRequestContext(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(versionHeader, "volume 3.27")
	response := httptest.NewRecorder()

	versioned, ok := acceptVersion(response, request, Version{Major: 3, Minor: 44})

	require.True(t, ok)
	assert.Equal(t, Version{Major: 3, Minor: 27}, volumeVersion(versioned))
	assert.True(t, volumeVersion(versioned).AtLeast(3, 27))
	assert.Equal(t, "volume 3.27", response.Header().Get(versionHeader))
	assert.Equal(t, []string{versionHeader}, response.Header().Values("Vary"))
	assert.Equal(t, minVersion, volumeVersion(request))
}

func TestAcceptVersionEchoesOnlyNonLegacyRejectedVersions(t *testing.T) {
	for _, test := range []struct {
		requested string
		echoed    string
	}{
		{"volume 3.45", "volume 3.45"},
		{"volume 4.0", "volume 4.0"},
		{"volume 2.0", ""},
		{"volume 1.0", ""},
		{"volume 31.0", ""},
		{"volume 3.x", ""},
		{"compute 2.1", ""},
	} {
		t.Run(test.requested, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.Header.Set(versionHeader, test.requested)
			response := httptest.NewRecorder()

			_, ok := acceptVersion(response, request, MaxVersion)

			require.False(t, ok)
			assert.Equal(t, test.echoed, response.Header().Get(versionHeader))
			if test.echoed == "" {
				assert.Empty(t, response.Header().Values("Vary"))
			} else {
				assert.Equal(t, []string{versionHeader}, response.Header().Values("Vary"))
			}
		})
	}
}
