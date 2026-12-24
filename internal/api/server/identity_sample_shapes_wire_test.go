package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wireShape renders the keys of a JSON value. A string shows no type, and a
// list shows its first element.
func wireShape(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64:
		return "number"
	case []any:
		if len(typed) == 0 {
			return "[]"
		}
		return "[" + wireShape(typed[0]) + "]"
	case map[string]any:
		members := make([]string, 0, len(typed))
		for key, member := range typed {
			if _, text := member.(string); !text {
				key += ":" + wireShape(member)
			}
			members = append(members, key)
		}
		slices.Sort(members)
		return "{" + strings.Join(members, " ") + "}"
	}
	return "string"
}

type shapeStep struct {
	method, path, body string
	status             int
	save               string
	want               string
}

// The shapes follow Keystone's code; its API samples omit or keep stale keys.
// https://github.com/openstack/keystone/tree/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/api-ref/source
func TestKeystoneResponseShapes(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	admin := domainAdminClient(t, instance, false).TokenID
	const get, post, put = http.MethodGet, http.MethodPost, http.MethodPut
	userScope := func(scope string) string {
		return `{"auth":{"identity":{"methods":["password"],"password":{"user":` +
			`{"id":"{user}","password":"shape-password"}}},"scope":` + scope + `}}`
	}
	names := []string{
		"{admin}", bootstrapAdminUserID, "{project}", bootstrapProjectID, "{adminRole}", adminRoleID,
		"{member}", tokenUserID(t, provider),
	}
	for _, step := range []shapeStep{
		{
			method: get, path: "/auth/projects", status: 200,
			want: "{links:{next:null previous:null self} projects:[{description domain_id enabled:bool id " +
				"is_domain:bool links:{self} name options:{} parent_id tags:[]}]}",
		},
		{
			method: get, path: "/auth/system", status: 200,
			want: "{links:{self} system:[{all:bool}]}",
		},
		{
			method: get, path: "/auth/catalog", status: 200,
			want: "{catalog:[{endpoints:[{id interface region region_id url}] id name type}] links:{self}}",
		},
		{method: post, path: "/regions", status: 201, save: "region", body: `{"region":{"id":"shape-region"}}`},
		{
			method: post, path: "/services", status: 201, save: "service",
			body: `{"service":{"type":"shape","name":"shape"}}`,
		},
		{
			method: post, path: "/endpoints", status: 201, save: "endpoint",
			body: `{"endpoint":{"interface":"public","url":"http://x","service_id":"{service}","region_id":"{region}"}}`,
		},
		{method: post, path: "/domains", status: 201, save: "domain", body: `{"domain":{"name":"shape"}}`},
		{
			method: get, path: "/domains/{domain}", status: 200,
			want: "{domain:{description enabled:bool id links:{self} name options:{} tags:[]}}",
		},
		{
			method: put, path: "/domains/{domain}/config", status: 201,
			body: `{"config":{"identity":{"driver":"ldap"},"ldap":{"url":"ldap://x"}}}`,
		},
		{
			method: get, path: "/domains/{domain}/config/ldap/url", status: 200,
			want: "{config:{url}}",
		},
		{
			method: post, path: "/projects", status: 201, save: "top",
			body: `{"project":{"name":"shape","domain_id":"default"}}`,
		},
		{
			method: put, path: "/projects/{top}/tags", status: 200,
			body: `{"tags":["a"]}`,
			want: "{links:{self} tags:[string]}",
		},
		{
			method: post, path: "/users", status: 201, save: "user",
			body: `{"user":{"name":"shape","password":"shape-password","default_project_id":"{top}","email":"e@example.com"}}`,
		},
		{
			method: get, path: "/users/{user}", status: 200,
			want: "{user:{default_project_id domain_id email enabled:bool id links:{self} name options:{} " +
				"password_expires_at:null}}",
		},
		{method: post, path: "/groups", status: 201, save: "group", body: `{"group":{"name":"shape"}}`},
		{method: put, path: "/groups/{group}/users/{user}", status: 204},
		{
			method: get, path: "/users/{user}/groups", status: 200,
			want: "{groups:[{description domain_id id links:{self} membership_expires_at:null name}] " +
				"links:{next:null previous:null self}}",
		},
		{method: post, path: "/roles", status: 201, save: "role", body: `{"role":{"name":"shape"}}`},
		{method: post, path: "/roles", status: 201, save: "implied", body: `{"role":{"name":"shape-implied"}}`},
		{method: put, path: "/roles/{role}/implies/{implied}", status: 201},
		{
			method: get, path: "/roles/{role}/implies", status: 200,
			want: "{links:{self} role_inference:{implies:[{id links:{self} name}] prior_role:{id links:{self} " +
				"name}}}",
		},
		{
			method: get, path: "/role_inferences", status: 200,
			want: "{role_inferences:[{implies:[{id links:{self} name}] prior_role:{id links:{self} name}}]}",
		},
		{method: put, path: "/projects/{top}/users/{user}/roles/{role}", status: 204},
		{method: put, path: "/domains/{domain}/groups/{group}/roles/{role}", status: 204},
		{method: put, path: "/system/users/{user}/roles/{role}", status: 204},
		{
			method: get, path: "/role_assignments?effective&user.id={user}&scope.project.id={top}&role.id={implied}", status: 200,
			want: "{links:{next:null previous:null self} role_assignments:[{links:{assignment prior_role} " +
				"role:{id} scope:{project:{id}} user:{id}}]}",
		},
		{
			method: get, path: "/role_assignments?effective&user.id={user}&scope.domain.id={domain}", status: 200,
			want: "{links:{next:null previous:null self} role_assignments:[{links:{assignment membership} " +
				"role:{id} scope:{domain:{id}} user:{id}}]}",
		},
		{
			method: post, path: "/policies", status: 201, save: "policy",
			body: `{"policy":{"type":"text/plain","blob":"x"}}`,
		},
		{method: put, path: "/policies/{policy}/OS-ENDPOINT-POLICY/endpoints/{endpoint}", status: 204},
		{
			method: get, path: "/policies/{policy}/OS-ENDPOINT-POLICY/endpoints", status: 200,
			want: "{endpoints:[{enabled:bool id interface links:{self} region_id service_id url}] " +
				"links:{next:null previous:null self}}",
		},
		{
			method: get, path: "/endpoints/{endpoint}/OS-ENDPOINT-POLICY/policy", status: 200,
			want: "{policy:{blob id links:{self} type}}",
		},
		{
			method: post, path: "/registered_limits", status: 201,
			body: `{"registered_limits":[{"service_id":"{service}","resource_name":"cores","default_limit":10}]}`,
		},
		{
			method: post, path: "/limits", status: 201,
			body: `{"limits":[{"service_id":"{service}","resource_name":"cores","resource_limit":5,"project_id":"{top}"}]}`,
			want: "{limits:[{description:null domain_id:null id links:{self} project_id region_id:null " +
				"resource_limit:number resource_name service_id}]}",
		},
		{
			method: post, path: "/users/{admin}/application_credentials", status: 201, save: "appcred",
			body: `{"application_credential":{"name":"shape","access_rules":[` +
				`{"service":"compute","method":"GET","path":"/v2.1/servers"}]}}`,
		},
		{
			method: get, path: "/users/{admin}/application_credentials/{appcred}", status: 200,
			want: "{application_credential:{access_rules:[{id method path service}] description:null " +
				"expires_at:null id links:{self} name project_id roles:[{description:null domain_id:null id " +
				"name options:{immutable:bool}}] system:null unrestricted:null user_id}}",
		},
		{
			method: post, path: "/users/{admin}/application_credentials", status: 201, save: "plain",
			body: `{"application_credential":{"name":"plain"}}`,
		},
		{
			method: post, path: "/users/{admin}/credentials/OS-EC2", status: 201,
			body: `{"tenant_id":"{project}"}`,
			want: "{credential:{access links:{self} secret tenant_id trust_id:null user_id}}",
		},
		{
			method: post, path: "/OS-TRUST/trusts", status: 201, save: "trust",
			body: `{"trust":{"trustor_user_id":"{admin}","trustee_user_id":"{member}","impersonation":false,` +
				`"project_id":"{project}","roles":[{"id":"{adminRole}"}]}}`,
		},
		{
			method: get, path: "/OS-TRUST/trusts/{trust}", status: 200,
			want: "{trust:{deleted_at:null expires_at:null id impersonation:bool links:{self} project_id " +
				"redelegated_trust_id:null redelegation_count:number remaining_uses:null " +
				"roles:[{description:null domain_id:null id links:{self} name options:{immutable:bool}}] " +
				"roles_links:{next:null previous:null self} trustee_user_id trustor_user_id}}",
		},
		{
			method: get, path: "/OS-TRUST/trusts", status: 200,
			want: "{links:{next:null previous:null self} trusts:[{deleted_at:null expires_at:null id " +
				"impersonation:bool links:{self} project_id redelegated_trust_id:null " +
				"redelegation_count:number remaining_uses:null trustee_user_id trustor_user_id}]}",
		},
		{
			method: get, path: "/OS-TRUST/trusts/{trust}/roles", status: 200,
			want: "{links:{next:null previous:null self} roles:[{description:null domain_id:null id " +
				"links:{self} name options:{immutable:bool}}]}",
		},
		{
			method: post, path: "/OS-EP-FILTER/endpoint_groups", status: 201,
			body: `{"endpoint_group":{"name":"shape","filters":{"interface":"public","service_id":"{service}"}}}`,
		},
		{
			method: get, path: "/OS-EP-FILTER/endpoint_groups", status: 200,
			want: "{endpoint_groups:[{description:null filters:{interface service_id} id links:{self} name}] " +
				"links:{next:null previous:null self}}",
		},
		{
			method: put, path: "/OS-FEDERATION/identity_providers/shape", status: 201,
			body: `{"identity_provider":{"enabled":true,"remote_ids":["r"]}}`,
			want: "{identity_provider:{authorization_ttl:null description:null domain_id enabled:bool id " +
				"links:{self} remote_ids:[string]}}",
		},
		{
			method: get, path: "/OS-FEDERATION/identity_providers", status: 200,
			want: "{identity_providers:[{authorization_ttl:null description:null domain_id enabled:bool id " +
				"links:{protocols self} remote_ids:[string]}] links:{next:null previous:null self}}",
		},
		{
			method: put, path: "/OS-FEDERATION/mappings/shape", status: 201,
			body: `{"mapping":{"rules":[{"local":[{"user":{"name":"{0}"}}],"remote":[{"type":"REMOTE_USER"}]}]}}`,
		},
		{
			method: get, path: "/OS-FEDERATION/mappings", status: 200,
			want: "{links:{next:null previous:null self} mappings:[{id links:{self} " +
				"rules:[{local:[{user:{name}}] remote:[{type}]}] schema_version}]}",
		},
		{
			method: put, path: "/OS-FEDERATION/identity_providers/shape/protocols/mapped", status: 201,
			body: `{"protocol":{"mapping_id":"shape"}}`,
		},
		{
			method: get, path: "/OS-FEDERATION/identity_providers/shape/protocols", status: 200,
			want: "{links:{next:null previous:null self} protocols:[{id idp_id links:{identity_provider self} " +
				"mapping_id remote_id_attribute:null}]}",
		},
		{
			method: post, path: "/auth/tokens", status: 201,
			body: `{"auth":{"identity":{"methods":["application_credential"],` +
				`"application_credential":{"id":"{plain}","secret":"{plain.secret}"}}}}`,
			want: "{token:{application_credential:{id name restricted:bool} audit_ids:[string] " +
				"catalog:[{endpoints:[{id interface region region_id url}] id name type}] expires_at " +
				"is_domain:bool issued_at methods:[string] project:{domain:{id name} id name} roles:[{id " +
				"name}] user:{domain:{id name} id name password_expires_at:null}}}",
		},
		{
			method: post, path: "/auth/tokens", status: 201,
			body: userScope(`"unscoped"`),
			want: "{token:{audit_ids:[string] expires_at issued_at methods:[string] user:{domain:{id name} id " +
				"name password_expires_at:null}}}",
		},
		{
			method: post, path: "/auth/tokens", status: 201,
			body: userScope(`{"domain":{"id":"{domain}"}}`),
			want: "{token:{audit_ids:[string] catalog:[{endpoints:[{id interface region region_id url}] id name " +
				"type}] domain:{id name} expires_at issued_at methods:[string] roles:[{id name}] " +
				"user:{domain:{id name} id name password_expires_at:null}}}",
		},
		{
			method: post, path: "/auth/tokens", status: 201,
			body: userScope(`{"system":{"all":true}}`),
			want: "{token:{audit_ids:[string] catalog:[{endpoints:[{id interface region region_id url}] id name " +
				"type}] expires_at issued_at methods:[string] roles:[{id name}] system:{all:bool} " +
				"user:{domain:{id name} id name password_expires_at:null}}}",
		},
		{
			method: post, path: "/auth/tokens?nocatalog", status: 201,
			body: scopedRequest(`{"OS-TRUST:trust":{"id":"{trust}"}}`),
			want: "{token:{OS-TRUST:trust:{id impersonation:bool trustee_user:{id} trustor_user:{id}} " +
				"audit_ids:[string] expires_at issued_at methods:[string] project:{domain:{id name} id name} " +
				"roles:[{description:null domain_id:null id name options:{immutable:bool}}] user:{domain:{id " +
				"name} id name password_expires_at:null}}}",
		},
	} {
		fill := strings.NewReplacer(names...).Replace
		status, data := keystoneRequest(t, instance, admin, step.method, fill(step.path), fill(step.body))
		require.Equal(t, step.status, status, "%s %s: %s", step.method, step.path, data)
		if status == http.StatusNoContent {
			continue
		}
		var body any
		require.NoError(t, json.Unmarshal(data, &body), "%s", data)
		if step.save != "" {
			for _, member := range body.(map[string]any) {
				if list, ok := member.([]any); ok {
					member = list[0]
				}
				if created := member.(map[string]any); created["id"] != nil {
					names = append(names, "{"+step.save+"}", created["id"].(string))
					names = append(names, "{"+step.save+".secret}", fmt.Sprint(created["secret"]))
				}
			}
		}
		if step.want != "" {
			assert.Equal(t, step.want, wireShape(body), "%s %s", step.method, step.path)
		}
	}
}
