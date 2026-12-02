package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L541-L554
func TestImageCreatedAtComparisonsPrecisionAndLastQueryValue(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	clients := imageClients(t, provider, authenticateSecond(t, instance))
	var fixture []images.Image
	for _, name := range []string{"date-one", "date-two", "date-three"} {
		item, err := images.Create(t.Context(), clients[0], images.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
		_, err = images.Update(t.Context(), clients[0], item.ID, images.UpdateOpts{
			images.ReplaceImageTags{NewTags: []string{"date-poll"}},
		}).Extract()
		require.NoError(t, err)
		current, err := images.Get(t.Context(), clients[0], item.ID).Extract()
		require.NoError(t, err)
		fixture = append(fixture, *current)
	}
	foreign, err := images.Create(t.Context(), clients[1], images.CreateOpts{Name: "date-foreign"}).Extract()
	require.NoError(t, err)
	_, err = images.Update(t.Context(), clients[1], foreign.ID, images.UpdateOpts{
		images.ReplaceImageTags{NewTags: []string{"date-poll"}},
	}).Extract()
	require.NoError(t, err)
	checkpoint := fixture[1].CreatedAt.UTC().Truncate(time.Microsecond)
	require.True(t, fixture[0].CreatedAt.Truncate(time.Microsecond).Before(checkpoint))
	require.True(t, fixture[2].CreatedAt.Truncate(time.Microsecond).After(checkpoint))
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	type imagePage struct {
		Images []struct {
			ID string `json:"id"`
		} `json:"images"`
		First string `json:"first"`
		Next  string `json:"next"`
	}
	read := func(path string) imagePage {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodGet, path, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var page imagePage
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.Images)
		for _, item := range page.Images {
			assert.NotEqual(t, foreign.ID, item.ID)
		}
		return page
	}
	ids := func(page imagePage) []string {
		result := make([]string, 0, len(page.Images))
		for _, item := range page.Images {
			result = append(result, item.ID)
		}
		return result
	}
	// Both stored time and checkpoint compare at native microsecond precision.
	date := checkpoint.Add(999 * time.Nanosecond).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		operator string
		want     []string
	}{
		{"", []string{fixture[1].ID}}, {"eq:", []string{fixture[1].ID}},
		{"neq:", []string{fixture[2].ID, fixture[0].ID}}, {"gt:", []string{fixture[2].ID}},
		{"gte:", []string{fixture[2].ID, fixture[1].ID}}, {"lt:", []string{fixture[0].ID}},
		{"lte:", []string{fixture[1].ID, fixture[0].ID}},
	} {
		query := url.Values{"tag": {"date-poll"}, "created_at": {tc.operator + date}}
		assert.Equal(t, tc.want, ids(read(imagesPath+"?"+query.Encode())), tc.operator)
	}
	offset := checkpoint.Add(999 * time.Nanosecond).In(time.FixedZone("offset", 9*60*60)).Format(time.RFC3339Nano)
	operand := "gte:" + offset
	query := url.Values{"tag": {"date-poll"}, "created_at": {"invalid earlier value", operand}, "limit": {"1"}}
	path := imagesPath + "?" + query.Encode()
	collected := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(path)
		collected = append(collected, ids(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, []string{operand}, first.Query()["created_at"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, []string{operand}, next.Query()["created_at"])
		assert.Equal(t, []string{"date-poll"}, next.Query()["tag"])
		assert.Equal(t, "1", next.Query().Get("limit"))
		path = "/image" + next.RequestURI()
	}
	assert.Equal(t, []string{fixture[2].ID, fixture[1].ID}, collected)
	// The two independent date predicates are conjunctive.
	paired := url.Values{
		"tag":        {"date-poll"},
		"created_at": {"lte:" + checkpoint.Format(time.RFC3339Nano)},
		"updated_at": {"gte:" + fixture[1].UpdatedAt.Format(time.RFC3339Nano)},
	}
	assert.Equal(t, []string{fixture[1].ID}, ids(read(imagesPath+"?"+paired.Encode())))
	for _, tc := range []struct{ value, want string }{
		{"", `Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`},
		{"bad", `Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`},
		{"unknown:bad", `Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`},
		{"unknown:" + date, "Unable to filter on a unknown operator."},
		{"GTE:" + date, "Unable to filter on a unknown operator."},
	} {
		query.Set("created_at", tc.value)
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Equal(t, tc.want+"\n", string(body))
	}
}
