package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitCreateRequiresExactlyOneOwnerKeyIncludingNull(t *testing.T) {
	for _, tc := range []struct {
		owners string
		valid  bool
	}{
		{`"project_id":"project",`, true},
		{`"domain_id":"default",`, true},
		{`"project_id":null,`, true},
		{`"domain_id":null,`, true},
		{``, false},
		{`"project_id":"project","domain_id":null,`, false},
		{`"project_id":null,"domain_id":null,`, false},
	} {
		body, err := decodeOrdered([]byte(`{` + tc.owners + `"service_id":"00000000000000000000000000000001","resource_name":"resource","resource_limit":1}`))
		require.NoError(t, err)
		message, valid := limitCreateItem.validate(body)
		assert.Equal(t, tc.valid, valid, "%s: %s", tc.owners, message)
	}
}

func TestLimitOwnerChoiceReportsLaterMatchingBranchFirst(t *testing.T) {
	body, err := decodeOrdered([]byte(`{"service_id":"00000000000000000000000000000001","resource_name":"cores","resource_limit":1,"domain_id":null,"project_id":null}`))
	require.NoError(t, err)

	message, valid := limitCreateItem.validate(body)

	assert.False(t, valid)
	assert.Contains(t, message, "is valid under each of "+
		"{'required': ['service_id', 'resource_name', 'resource_limit', 'project_id']}, "+
		"{'required': ['service_id', 'resource_name', 'resource_limit', 'domain_id']}")
}
