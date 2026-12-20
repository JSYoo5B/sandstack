package volume_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func spec(value string) domain.NullableText { return domain.NullableText{Value: value, Valid: true} }

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/qos_specs.py#L36-L148
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/objects/qos_specs.py#L42-L66
func TestQoSSpecsLifecycle(t *testing.T) {
	service := newBackupFixture(domain.Volume{ID: fixtureID, ProjectID: "project", Size: 1}).service

	gold, err := service.CreateQoSSpecs("gold", map[string]domain.NullableText{
		"consumer": spec("front-end"), "total_iops_sec": spec("500"),
	})
	require.NoError(t, err)
	silver, err := service.CreateQoSSpecs("silver", map[string]domain.NullableText{"consumer": {}})
	require.NoError(t, err)
	_, duplicateErr := service.CreateQoSSpecs("gold", nil)
	_, emptyConsumerErr := service.CreateQoSSpecs("bronze", map[string]domain.NullableText{"consumer": spec("")})
	updateErr := service.UpdateQoSSpecs(gold.ID, map[string]domain.NullableText{
		"consumer": spec("both"), "read_iops_sec": {},
	})
	invalidUpdateErr := service.UpdateQoSSpecs(gold.ID, map[string]domain.NullableText{"consumer": spec("edge")})
	keysErr := service.DeleteQoSSpecsKeys(gold.ID, []string{"total_iops_sec", "absent", "read_iops_sec"})
	updated, err := service.GetQoSSpecs(gold.ID)
	require.NoError(t, err)
	page, err := service.ListQoSSpecs(app.QoSSpecsListOptions{Limit: 1})
	require.NoError(t, err)
	byName, err := service.ListQoSSpecs(app.QoSSpecsListOptions{Limit: 10, Filters: map[string]string{"value": "gold"}})
	require.NoError(t, err)
	byConsumer, err := service.ListQoSSpecs(app.QoSSpecsListOptions{
		Limit: 10, Filters: map[string]string{"consumer": "both"},
	})
	require.NoError(t, err)
	require.NoError(t, service.DeleteQoSSpecs(silver.ID))
	_, deletedErr := service.GetQoSSpecs(silver.ID)

	assert.Equal(t, "front-end", gold.Consumer)
	assert.Equal(t, map[string]domain.NullableText{"total_iops_sec": spec("500")}, gold.Specs)
	assert.Equal(t, "back-end", silver.Consumer)
	assert.Empty(t, silver.Specs)
	assert.Equal(t, app.QoSSpecsExistsError{Name: "gold"}, duplicateErr)
	assert.ErrorIs(t, emptyConsumerErr, app.ErrInvalidQoSConsumer)
	assert.NoError(t, updateErr)
	assert.ErrorIs(t, invalidUpdateErr, app.ErrInvalidQoSConsumer)
	assert.Equal(t, app.QoSSpecsKeyNotFoundError{ID: gold.ID, Key: "absent"}, keysErr)
	assert.Equal(t, "both", updated.Consumer)
	assert.Equal(t, map[string]domain.NullableText{"read_iops_sec": {}}, updated.Specs)
	assert.Equal(t, []string{silver.ID}, qosIDs(page.Specs))
	assert.Equal(t, silver.ID, page.NextMarker)
	assert.Equal(t, []string{gold.ID}, qosIDs(byName.Specs))
	assert.Empty(t, byConsumer.Specs)
	assert.ErrorIs(t, deletedErr, app.ErrQoSSpecsNotFound)
}

func qosIDs(specs []domain.QoSSpecs) []string {
	ids := make([]string, len(specs))
	for i, spec := range specs {
		ids[i] = spec.ID
	}
	return ids
}
