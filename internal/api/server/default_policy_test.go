package server_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// policyCallers are the callers of the default policy tables, in the order of
// their columns:
//
//	reader, member, manager, admin and service hold that role in the project
//	that owns the resources, otherAdmin administers another project, other is
//	a member of a third one, domain and system are administrators whose token
//	has that scope, and unscoped has no roles.
var policyCallers = [...]string{
	"reader", "member", "manager", "admin", "service", "otherAdmin", "other", "domain", "system", "unscoped",
}

// policyAnswers holds the status that each caller gets. A zero stands for the
// status of a request that is served.
type policyAnswers [len(policyCallers)]int

// policyRoute is one row of a table. {n} in the path and the body becomes a new
// number for each request, and fresh returns further replacements, such as the
// ID of a resource that the request uses up.
type policyRoute struct {
	method  string
	path    string
	body    string
	served  int
	answers policyAnswers
	headers map[string]string
	fresh   func() []string
}

type policyTokens struct {
	byCaller       map[string]string
	otherProjectID string
	otherUserID    string
}

func issuePolicyTokens(t *testing.T, instance *httptest.Server, projectID string) policyTokens {
	t.Helper()
	third := createControlFixture(t, instance, secondFixtureBody)
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	admin := issueAdminToken(t, instance, "").ID
	issued := map[string]string{
		"otherAdmin": admin,
		"other":      authenticateSecond(t, instance).Token(),
		"domain":     issueDomainRoleToken(t, instance, "policy-domain-admin", adminRoleID),
		"system":     issueAdminToken(t, instance, `{"scope":"system"}`).ID,
		"unscoped":   unscoped.Token(),
	}
	for _, role := range []string{"reader", "member", "manager", "admin", "service"} {
		issued[role] = computeRoleToken(t, instance, projectID, role)
	}
	return policyTokens{byCaller: issued, otherProjectID: third.ProjectID, otherUserID: third.UserID}
}

func issueDomainRoleToken(t *testing.T, instance *httptest.Server, name, roleID string) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, name, "default")
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/default/users/"+user+"/roles/"+roleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, instance, user, `{"domain":{"id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", data)
	return token
}

func checkPolicyRoutes(
	t *testing.T, instance *httptest.Server, root string, tokens policyTokens, routes []policyRoute,
) {
	t.Helper()
	number := 1000
	for _, route := range routes {
		want, got := map[string]int{}, map[string]int{}
		failures := []string{}
		for i, caller := range policyCallers {
			number++
			replacements := []string{"{n}", strconv.Itoa(number)}
			if route.fresh != nil {
				replacements = append(replacements, route.fresh()...)
			}
			fill := strings.NewReplacer(replacements...)
			headers := map[string]string{"X-Auth-Token": tokens.byCaller[caller]}
			for name, value := range route.headers {
				headers[name] = value
			}

			status, _, data := request(t, instance, route.method, root+fill.Replace(route.path),
				fill.Replace(route.body), headers)

			got[caller], want[caller] = status, route.answers[i]
			if want[caller] == 0 {
				want[caller] = route.served
			}
			if got[caller] != want[caller] {
				failures = append(failures, caller+": "+string(data))
			}
		}
		assert.Equal(t, want, got, "%s %s %v\n%s", route.method, route.path, route.headers,
			strings.Join(failures, "\n"))
	}
}
