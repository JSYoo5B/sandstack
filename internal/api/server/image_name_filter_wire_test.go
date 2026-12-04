package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L521-L568
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L749-L822
func TestImageNameOperandsLastValueAndCanonicalPageQueries(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	clients := imageClients(t, provider, second)
	private := images.ImageVisibilityPrivate
	ids := make(map[string]string)
	for _, name := range []string{"guest, one", "guest two", " guest two", "eq:literal", `guest\disk`, "empty placeholder"} {
		created, err := images.Create(t.Context(), clients[0], images.CreateOpts{
			Name: name, Visibility: &private,
		}).Extract()
		require.NoError(t, err)
		ids[name] = created.ID
	}
	_, err := images.Update(t.Context(), clients[0], ids["empty placeholder"], images.UpdateOpts{
		images.ReplaceImageName{NewName: ""},
	}).Extract()
	require.NoError(t, err)
	ids[""] = ids["empty placeholder"]
	foreign, err := images.Create(t.Context(), clients[1], images.CreateOpts{
		Name: "guest two", Visibility: &private,
	}).Extract()
	require.NoError(t, err)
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
		return page
	}
	pageIDs := func(page imagePage) []string {
		result := make([]string, 0, len(page.Images))
		for _, image := range page.Images {
			result = append(result, image.ID)
		}
		return result
	}
	for _, test := range []struct {
		name string
		raw  []string
		want []string
	}{
		{"literal comma", []string{"guest, one"}, []string{ids["guest, one"]}},
		{"quoted alternatives", []string{`in:"guest, one",guest two`}, []string{ids["guest, one"], ids["guest two"]}},
		{"literal space", []string{"in:missing, guest two"}, []string{ids[" guest two"]}},
		{"colon via explicit equality", []string{"eq:eq:literal"}, []string{ids["eq:literal"]}},
		{"literal backslash", []string{`in:guest\disk`}, []string{ids[`guest\disk`]}},
		{"empty scalar", []string{""}, []string{ids[""]}},
		{"empty equality", []string{"eq:"}, []string{ids[""]}},
		{"quoted empty", []string{`in:""`}, []string{ids[""]}},
		{"empty alternatives", []string{"in:"}, []string{}},
		{"last value replaces invalid earlier", []string{`in:"unclosed`, "guest two"}, []string{ids["guest two"]}},
		{"last empty value", []string{"guest two", ""}, []string{ids[""]}},
		{"case sensitive", []string{"GUEST TWO"}, []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := url.Values{"name": test.raw, "status": {"queued"}}
			page := read(imagesPath + "?" + query.Encode())
			assert.ElementsMatch(t, test.want, pageIDs(page))
			assert.NotContains(t, pageIDs(page), foreign.ID)
			first, err := url.Parse(page.First)
			require.NoError(t, err)
			assert.Equal(t, []string{test.raw[len(test.raw)-1]}, first.Query()["name"])
		})
	}

	operand := `in:"guest, one",guest two`
	query := url.Values{"name": {"neq:ignored", operand}, "status": {"queued"}, "limit": {"1"}}
	path := imagesPath + "?" + query.Encode()
	all := []string{}
	for attempt := 0; ; attempt++ {
		require.Less(t, attempt, 4, "pagination must terminate")
		page := read(path)
		all = append(all, pageIDs(page)...)
		first, err := url.Parse(page.First)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", first.Path)
		assert.Equal(t, []string{operand}, first.Query()["name"])
		assert.Empty(t, first.Query().Get("marker"))
		if page.Next == "" {
			break
		}
		next, err := url.Parse(page.Next)
		require.NoError(t, err)
		assert.Equal(t, "/v2/images", next.Path)
		assert.Equal(t, []string{operand}, next.Query()["name"])
		assert.Equal(t, "queued", next.Query().Get("status"))
		assert.Equal(t, "1", next.Query().Get("limit"))
		require.Len(t, page.Images, 1)
		assert.Equal(t, page.Images[0].ID, next.Query().Get("marker"))
		path = "/image" + next.RequestURI()
	}
	assert.ElementsMatch(t, []string{ids["guest, one"], ids["guest two"]}, all)

	for _, test := range []struct {
		raw  string
		want string
	}{
		{"neq:guest two", "Unable to filter by unknown operator 'neq'."},
		{`in:"guest two`, `Invalid filter value "guest two. The quote is not closed.`},
		{`in:one"guest"`, `Invalid filter value one"guest". There is no comma before opening quotation mark.`},
		{`in:"guest"tail`, `Invalid filter value "guest"tail. There is no comma after closing quotation mark.`},
	} {
		query := url.Values{"name": {"guest two", test.raw}}
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Equal(t, test.want, glanceErrorMessage(t, body))
	}
}
