package loadbalancer_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/loadbalancer"
	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

func createListener(t *testing.T, service *app.Service, balancerID, protocol string, port int) app.ListenerView {
	t.Helper()
	created, err := service.CreateListener(member, app.ListenerCreate{
		Settings: named("listener"), LoadBalancerID: balancerID, Protocol: protocol, ProtocolPort: port,
	})
	require.NoError(t, err)
	return created
}

func rejecting(listenerID, name string) app.L7PolicyCreate {
	return app.L7PolicyCreate{Settings: named(name), ListenerID: listenerID, Action: domain.ActionReject}
}

func createL7Policy(t *testing.T, service *app.Service, request app.L7PolicyCreate) app.L7PolicyView {
	t.Helper()
	created, err := service.CreateL7Policy(member, request)
	require.NoError(t, err)
	return created
}

func pathRule(value string) app.L7RuleCreate {
	return app.L7RuleCreate{
		Settings: named(""), Type: domain.RulePath, CompareType: domain.CompareStartsWith, Value: value,
	}
}

func policyNames(t *testing.T, service *app.Service, listenerID string) []string {
	t.Helper()
	listener, err := service.GetListener(member, listenerID)
	require.NoError(t, err)
	names := []string{}
	for i, policy := range listener.L7Policies {
		assert.Equal(t, i+1, policy.Position)
		names = append(names, policy.Name)
	}
	return names
}

func TestL7PoliciesKeepConsecutivePositions(t *testing.T) {
	service, _ := newService(t)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	first := createL7Policy(t, service, rejecting(listener.ID, "first"))
	last := rejecting(listener.ID, "last")
	last.Position = 90
	createL7Policy(t, service, last)
	inserted := rejecting(listener.ID, "inserted")
	inserted.Position = 1
	createL7Policy(t, service, inserted)

	assert.Equal(t, []string{"inserted", "first", "last"}, policyNames(t, service, listener.ID))

	position := 3
	moved, err := service.UpdateL7Policy(member, first.ID, app.L7PolicyUpdate{
		Position: app.Field[int]{Given: true, Value: &position},
	})
	require.NoError(t, err)
	assert.Equal(t, 3, moved.Position)
	assert.Equal(t, []string{"inserted", "last", "first"}, policyNames(t, service, listener.ID))

	require.NoError(t, service.DeleteL7Policy(member, first.ID))
	createL7Policy(t, service, rejecting(listener.ID, "appended"))
	assert.Equal(t, []string{"inserted", "last", "appended"}, policyNames(t, service, listener.ID))
}

func TestL7PolicyRedirectSettings(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	listener := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 80)
	pool := createPool(t, service, balancer.ID)
	policy := createL7Policy(t, service, app.L7PolicyCreate{
		ListenerID: listener.ID, Action: domain.ActionRedirectToURL, RedirectURL: "https://example.com/",
	})
	assert.Equal(t, 302, policy.RedirectHTTPCode)
	update := func(change app.L7PolicyUpdate) domain.L7Policy {
		t.Helper()
		updated, err := service.UpdateL7Policy(member, policy.ID, change)
		require.NoError(t, err)
		return updated.L7Policy
	}

	code, prefix, reject := 301, "https://example.org", domain.ActionReject
	prefixed := update(app.L7PolicyUpdate{RedirectPrefix: &prefix, RedirectHTTPCode: &code})
	pooled := update(app.L7PolicyUpdate{RedirectPoolID: &pool.ID})
	rejected := update(app.L7PolicyUpdate{Action: &reject})

	assert.Equal(t, domain.ActionRedirectPrefix, prefixed.Action)
	assert.Empty(t, prefixed.RedirectURL)
	assert.Equal(t, 301, prefixed.RedirectHTTPCode)
	assert.Equal(t, domain.ActionRedirectToPool, pooled.Action)
	assert.Equal(t, pool.ID, pooled.RedirectPoolID)
	assert.Empty(t, pooled.RedirectPrefix)
	assert.Zero(t, pooled.RedirectHTTPCode)
	assert.Equal(t, domain.ActionReject, rejected.Action)
	assert.Empty(t, rejected.RedirectPoolID)
}

func TestL7PolicyRefusals(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	listener := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 80)
	tcp := createListener(t, service, balancer.ID, domain.ProtocolTCP, 81)
	pool := createPool(t, service, balancer.ID)
	foreign := createPool(t, service, createBalancer(t, service).ID)
	for name, test := range map[string]struct {
		request app.L7PolicyCreate
		kind    app.ErrorKind
		message string
	}{
		"unknown listener": {
			request: rejecting("missing", ""), kind: app.KindNotFound, message: "Listener missing not found.",
		},
		"unknown pool": {
			request: app.L7PolicyCreate{
				ListenerID: listener.ID, Action: domain.ActionRedirectToPool, RedirectPoolID: "missing",
			},
			kind: app.KindNotFound, message: "Pool missing not found.",
		},
		"pool of another load balancer": {
			request: app.L7PolicyCreate{
				ListenerID: listener.ID, Action: domain.ActionRedirectToPool, RedirectPoolID: foreign.ID,
			},
			kind: app.KindNotFound, message: "Pool " + foreign.ID + " not found.",
		},
		"no pool": {
			request: app.L7PolicyCreate{ListenerID: listener.ID, Action: domain.ActionRedirectToPool},
			message: "Invalid L7 Policy arguments: redirect_pool_id or redirect_pool must not be None",
		},
		"no URL": {
			request: app.L7PolicyCreate{ListenerID: listener.ID, Action: domain.ActionRedirectToURL},
			message: "Invalid L7 Policy arguments: redirect_url must not be None",
		},
		"pool and prefix": {
			request: app.L7PolicyCreate{
				ListenerID: listener.ID, Action: domain.ActionRedirectPrefix,
				RedirectPoolID: pool.ID, RedirectPrefix: "http://example.com",
			},
			message: "Invalid L7 Policy arguments: Cannot specify redirect_pool_id and redirect_url or " +
				"redirect_prefix at the same time",
		},
		"TCP listener": {
			request: rejecting(tcp.ID, ""), kind: app.KindUnsupported,
			message: "Provider 'amphora' does not support a requested option: " +
				"TCP protocol listeners do not support L7 policies",
		},
		"rules outside a tree": {
			request: app.L7PolicyCreate{
				ListenerID: listener.ID, Action: domain.ActionReject, Rules: []app.L7RuleCreate{pathRule("/")},
			},
			kind: app.KindDriver, message: "'dict' object has no attribute '_sa_instance_state'",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := service.CreateL7Policy(member, test.request)

			assertRefused(t, err, test.kind, test.message)
			assert.Empty(t, policyNames(t, service, listener.ID))
			read, err := service.GetLoadBalancer(member, balancer.ID)
			require.NoError(t, err)
			assert.Equal(t, domain.ProvisioningActive, read.ProvisioningStatus)
		})
	}

	policy := createL7Policy(t, service, rejecting(listener.ID, "policy"))
	_, emptyErr := service.UpdateL7Policy(member, policy.ID, app.L7PolicyUpdate{})
	assertRefused(t, emptyErr, app.KindInvalid, "Invalid L7 Policy arguments: Invalid update options")
}

func TestL7PolicyUsesItsPoolOnceItHasARule(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	listener := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 80)
	pool := createPool(t, service, balancer.ID)
	policy := createL7Policy(t, service, app.L7PolicyCreate{
		Settings: named("static"), ListenerID: listener.ID,
		Action: domain.ActionRedirectToPool, RedirectPoolID: pool.ID,
	})
	read := func() app.PoolView {
		t.Helper()
		found, err := service.GetPool(member, pool.ID)
		require.NoError(t, err)
		return found
	}

	unused := read()
	rule, err := service.CreateL7Rule(member, policy.ID, pathRule("/static"))
	require.NoError(t, err)
	used := read()
	inUseErr := service.DeletePool(member, pool.ID)
	require.NoError(t, service.DeleteL7Rule(member, policy.ID, rule.ID))
	released := read()
	stillReferredErr := service.DeletePool(member, pool.ID)
	require.NoError(t, service.DeleteListener(member, listener.ID))

	assert.Empty(t, unused.ListenerIDs)
	assert.Equal(t, domain.OperatingOffline, unused.OperatingStatus)
	assert.Equal(t, []string{listener.ID}, used.ListenerIDs)
	assert.Equal(t, domain.OperatingOnline, used.OperatingStatus)
	assert.Empty(t, released.ListenerIDs)
	message := "Pool " + pool.ID + " is in use by L7 policy " + policy.ID
	assertRefused(t, inUseErr, app.KindConflict, message)
	assertRefused(t, stillReferredErr, app.KindConflict, message)
	_, err = service.GetL7Policy(member, policy.ID)
	assertRefused(t, err, app.KindNotFound, "L7 Policy "+policy.ID+" not found.")
	require.NoError(t, service.DeletePool(member, pool.ID))
}

func TestHeldL7RuleLocksItsParents(t *testing.T) {
	service, _ := newService(t)
	balancer := createBalancer(t, service)
	listener := createListener(t, service, balancer.ID, domain.ProtocolHTTP, 80)
	policy := createL7Policy(t, service, rejecting(listener.ID, "policy"))
	service.SetHoldOperations(true)

	rule, err := service.CreateL7Rule(member, policy.ID, pathRule("/"))
	require.NoError(t, err)
	pending, err := service.GetL7Policy(member, policy.ID)
	require.NoError(t, err)
	_, ruleErr := service.CreateL7Rule(member, policy.ID, pathRule("/other"))
	policyErr := service.DeleteL7Policy(member, policy.ID)
	require.NoError(t, service.FinishOperation(balancer.ID, true))
	failed, err := service.GetL7Policy(member, policy.ID)
	require.NoError(t, err)

	assert.Equal(t, domain.ProvisioningCreate, rule.ProvisioningStatus)
	assert.Equal(t, domain.ProvisioningUpdate, pending.ProvisioningStatus)
	assertRefused(t, ruleErr, app.KindConflict, "L7Policy "+policy.ID+" is immutable and cannot be updated.")
	assertRefused(t, policyErr, app.KindConflict,
		"Load Balancer "+balancer.ID+" is immutable and cannot be updated.")
	assert.Equal(t, domain.ProvisioningActive, failed.ProvisioningStatus)
	require.Len(t, failed.Rules, 1)
	assert.Equal(t, domain.ProvisioningError, failed.Rules[0].ProvisioningStatus)

	require.NoError(t, service.FailoverLoadBalancer(admin, balancer.ID))
	require.NoError(t, service.FinishOperation(balancer.ID, false))
	rebuilt, err := service.GetL7Rule(member, policy.ID, rule.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.ProvisioningActive, rebuilt.ProvisioningStatus)
	assert.Equal(t, domain.OperatingOnline, rebuilt.OperatingStatus)
}

func TestL7RuleValidation(t *testing.T) {
	service, _ := newService(t)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	policy := createL7Policy(t, service, rejecting(listener.ID, "policy"))
	for name, test := range map[string]struct {
		kind, compare, key, value string
		message                   string
	}{
		"path":              {kind: "PATH", compare: "STARTS_WITH", value: "/images"},
		"quoted header":     {kind: "HEADER", compare: "EQUAL_TO", key: "X-Name", value: `"a b"`},
		"Python regex":      {kind: "HOST_NAME", compare: "REGEX", value: `(?!www)\w+\.example\.com`},
		"certificate field": {kind: "SSL_DN_FIELD", compare: "EQUAL_TO", key: "OU", value: "ops"},
		"header without key": {
			kind: "HEADER", compare: "EQUAL_TO", value: "a", message: "Invalid L7 Rule: L7 rule type requires a key",
		},
		"header value": {
			kind: "HEADER", compare: "CONTAINS", key: "X-Name", value: "a b",
			message: "Invalid characters in header value",
		},
		"cookie value": {
			kind: "COOKIE", compare: "EQUAL_TO", key: "id", value: "a;b", message: "Invalid characters in cookie value",
		},
		"file type comparison": {
			kind: "FILE_TYPE", compare: "STARTS_WITH", value: "jp",
			message: "Invalid L7 Rule: invalid comparison type for rule type",
		},
		"certificate presence": {
			kind: "SSL_CONN_HAS_CERT", compare: "EQUAL_TO", value: "yes",
			message: "Invalid L7 Rule: L7rule value yes is not a boolean True string.",
		},
		"verify result": {
			kind: "SSL_VERIFY_RESULT", compare: "EQUAL_TO", value: "-1",
			message: "Invalid L7 Rule: L7rule type SSL_VERIFY_RESULT needs a int value, which is >= 0",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := service.CreateL7Rule(member, policy.ID, app.L7RuleCreate{
				Type: test.kind, CompareType: test.compare, Key: test.key, Value: test.value,
			})

			if test.message == "" {
				assert.NoError(t, err)
				return
			}
			assertRefused(t, err, app.KindInvalid, "Error parsing L7Rule: "+test.message)
		})
	}

	_, err := service.CreateL7Rule(member, policy.ID, app.L7RuleCreate{
		Type: domain.RulePath, CompareType: domain.CompareRegex, Value: "(open",
	})
	var refusal *app.Error
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Message, "Error parsing L7Rule: Unable to parse regular expression: ")
}

func TestL7RuleUpdateChecksTheWholeRule(t *testing.T) {
	service, _ := newService(t)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	policy := createL7Policy(t, service, rejecting(listener.ID, "policy"))
	elsewhere := createL7Policy(t, service, rejecting(listener.ID, "elsewhere"))
	rule, err := service.CreateL7Rule(member, policy.ID, app.L7RuleCreate{
		Type: domain.RuleHeader, CompareType: domain.CompareEqualTo, Key: "X-Name", Value: "a",
	})
	require.NoError(t, err)
	empty, host := "", domain.RuleHostName

	_, keyErr := service.UpdateL7Rule(member, policy.ID, rule.ID, app.L7RuleUpdate{Key: &empty})
	updated, err := service.UpdateL7Rule(member, policy.ID, rule.ID, app.L7RuleUpdate{Type: &host})
	_, misplacedErr := service.GetL7Rule(member, elsewhere.ID, rule.ID)

	require.NoError(t, err)
	assertRefused(t, keyErr, app.KindInvalid, "Error parsing L7Rule: Invalid L7 Rule: L7 rule type requires a key")
	assert.Equal(t, domain.ProvisioningUpdate, updated.ProvisioningStatus)
	assert.Empty(t, updated.Key)
	assertRefused(t, misplacedErr, app.KindNotFound, "L7Rule "+rule.ID+" not found.")
}

func TestL7QuotasAndPolicyRules(t *testing.T) {
	service, _ := newService(t)
	one := 1
	_, err := service.UpdateQuota(admin, projectID, app.QuotaUpdate{L7Policy: &one, L7Rule: &one})
	require.NoError(t, err)
	listener := createListener(t, service, createBalancer(t, service).ID, domain.ProtocolHTTP, 80)
	policy := createL7Policy(t, service, rejecting(listener.ID, "policy"))
	_, err = service.CreateL7Rule(member, policy.ID, pathRule("/"))
	require.NoError(t, err)

	_, policyErr := service.CreateL7Policy(member, rejecting(listener.ID, "second"))
	_, ruleErr := service.CreateL7Rule(member, policy.ID, pathRule("/other"))
	readable, readErr := service.ListL7Rules(reader, policy.ID)
	_, writeErr := service.CreateL7Rule(reader, policy.ID, pathRule("/"))
	_, strangerErr := service.GetL7Policy(other, policy.ID)
	hidden, listErr := service.ListL7Policies(other, "")
	all, adminErr := service.ListL7Policies(admin, "")

	assertRefused(t, policyErr, app.KindForbidden, "Quota has been met for resources: L7 Policy")
	assertRefused(t, ruleErr, app.KindForbidden, "Quota has been met for resources: L7 Rule")
	require.NoError(t, readErr)
	assert.Len(t, readable, 1)
	denied := "Policy does not allow this request to be performed."
	assertRefused(t, writeErr, app.KindForbidden, denied)
	assertRefused(t, strangerErr, app.KindForbidden, denied)
	require.NoError(t, listErr)
	assert.Empty(t, hidden)
	require.NoError(t, adminErr)
	assert.Len(t, all, 1)
}

func TestL7PolicyHoldsAtMostFiftyRules(t *testing.T) {
	service, _ := newService(t)
	request := populatedRequest()
	rules := slices.Repeat([]app.L7RuleCreate{pathRule("/")}, domain.MaxL7Rules)
	request.Listeners[0].L7Policies = []app.L7PolicyCreate{{
		Settings: named("full"), Action: domain.ActionReject, Rules: rules,
	}}
	created, err := service.CreateLoadBalancer(member, request)
	require.NoError(t, err)
	policy := created.Listeners[0].L7Policies[0]

	_, ruleErr := service.CreateL7Rule(member, policy.ID, pathRule("/"))
	request.Listeners[0].L7Policies[0].Rules = append(rules, pathRule("/"))
	_, treeErr := service.CreateLoadBalancer(member, request)

	require.Len(t, policy.Rules, domain.MaxL7Rules)
	assertRefused(t, ruleErr, app.KindConflict, "Too many rules on L7 policy "+policy.ID)
	var refusal *app.Error
	require.ErrorAs(t, treeErr, &refusal)
	assert.Contains(t, refusal.Message, "Too many rules on L7 policy ")
	policies, err := service.ListL7Policies(member, "")
	require.NoError(t, err)
	assert.Len(t, policies, 1)
}

func TestFailedPortDeletionLeavesTheBalancerInError(t *testing.T) {
	service, networking := newService(t)
	balancer := createBalancer(t, service)
	networking.deleteErr = errors.New("port in use")

	require.NoError(t, service.DeleteLoadBalancer(member, balancer.ID, false))
	failed, err := service.GetLoadBalancer(member, balancer.ID)
	require.NoError(t, err)
	networking.deleteErr = nil
	require.NoError(t, service.DeleteLoadBalancer(member, balancer.ID, false))

	assert.Equal(t, domain.ProvisioningError, failed.ProvisioningStatus)
	assert.Empty(t, networking.ports)
	_, err = service.GetLoadBalancer(member, balancer.ID)
	assertRefused(t, err, app.KindNotFound, "Load Balancer "+balancer.ID+" not found.")
}
