package conformance

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scenario struct {
	name string
	run  func(t *testing.T, env *Env)
}

var scenarios = []scenario{
	{name: "identity-version-discovery", run: identityVersionDiscovery},
	{name: "identity-token-catalog", run: identityTokenCatalog},
	{name: "identity-application-credentials", run: identityApplicationCredentials},
	{name: "identity-ec2-credentials", run: identityEC2Credentials},
	{name: "identity-ec2-token-exchange", run: identityEC2TokenExchange},
	{name: "identity-s3-token-exchange", run: identityS3TokenExchange},
	{name: "identity-signed-timestamp-forms", run: identitySignedTimestampForms},
	{name: "identity-errors", run: identityErrors},
	{name: "identity-json-body-validation", run: identityJSONBodyValidation},
	{name: "identity-token-scopes", run: identityTokenScopes},
	{name: "identity-mfa-receipts", run: identityMFAReceipts},
	{name: "identity-member-policy", run: identityMemberPolicy},
	{name: "identity-credentials", run: identityCredentials},
	{name: "identity-admin-domains", run: identityAdminDomains},
	{name: "identity-domain-config", run: identityDomainConfig},
	{name: "identity-oauth1-consumers", run: identityOAuth1Consumers},
	{name: "identity-oauth1-delegation", run: identityOAuth1Delegation},
	{name: "identity-oauth2-client-credentials", run: identityOAuth2ClientCredentials},
	{name: "identity-federation-mappings", run: identityFederationMappings},
	{name: "identity-federation-providers", run: identityFederationProviders},
	{name: "identity-federation-service-providers", run: identityFederationServiceProviders},
	{name: "identity-user-federation", run: identityUserFederation},
	{name: "identity-admin-groups", run: identityAdminGroups},
	{name: "identity-admin-roles", run: identityAdminRoles},
	{name: "identity-implied-roles", run: identityImpliedRoles},
	{name: "identity-admin-projects", run: identityAdminProjects},
	{name: "identity-project-tags", run: identityProjectTags},
	{name: "identity-admin-users", run: identityAdminUsers},
	{name: "identity-grants", run: identityGrants},
	{name: "identity-inherited-grants", run: identityInheritedGrants},
	{name: "identity-system-grants", run: identitySystemGrants},
	{name: "identity-domain-scope", run: identityDomainScope},
	{name: "identity-role-assignments", run: identityRoleAssignments},
	{name: "identity-regions", run: identityRegions},
	{name: "identity-catalog-admin", run: identityCatalogAdmin},
	{name: "identity-endpoint-filter", run: identityEndpointFilter},
	{name: "identity-policies", run: identityPolicies},
	{name: "identity-trusts", run: identityTrusts},
	{name: "identity-credentials-admin", run: identityCredentialsAdmin},
	{name: "identity-access-rules", run: identityAccessRules},
	{name: "identity-registered-limits", run: identityRegisteredLimits},
	{name: "identity-limits", run: identityLimits},
	{name: "image-lifecycle", run: imageLifecycle},
	{name: "image-update", run: imageUpdate},
	{name: "image-tags", run: imageTags},
	{name: "image-list", run: imageListing},
	{name: "image-actions", run: imageActions},
	{name: "image-sharing", run: imageSharing},
	{name: "image-data-refusals", run: imageDataRefusals},
	{name: "image-membership", run: imageMembership},
	{name: "image-discovery", run: imageDiscovery},
	{name: "image-data", run: imageData},
	{name: "image-formats", run: imageFormats},
	{name: "image-import", run: imageImport},
	{name: "image-hidden", run: imageHidden},
	{name: "image-policy-roles", run: imagePolicyRoles},
	{name: "image-admin-visibility", run: imageAdminVisibility},
	{name: "image-admin-metadefs", run: imageAdminMetadefs},
	{name: "volume-lifecycle", run: volumeLifecycle},
	{name: "volume-microversion-3.13", run: volumeMicroversionGroupField},
	{name: "volume-update-metadata", run: volumeUpdateAndMetadata},
	{name: "volume-list-filters", run: volumeListFilters},
	{name: "volume-actions", run: volumeActions},
	{name: "volume-snapshots", run: volumeSnapshots},
	{name: "volume-transfers", run: volumeTransfers},
	{name: "volume-project-isolation", run: volumeProjectIsolation},
	{name: "volume-errors", run: volumeErrors},
	{name: "volume-types-attachments", run: volumeTypesAndAttachments},
	{name: "volume-catalog", run: volumeCatalog},
	{name: "volume-validation", run: volumeValidation},
	{name: "volume-summary-list", run: volumeSummaryList},
	{name: "volume-quota-sets", run: volumeQuotaSets},
	{name: "volume-queries-sources", run: volumeQueriesAndSources},
	{name: "volume-backups", run: volumeBackups},
	{name: "volume-upload-image", run: volumeUploadImage},
	{name: "volume-policy-roles", run: volumePolicyRoles},
	{name: "volume-admin-types", run: volumeAdminTypes},
	{name: "volume-admin-quotas", run: volumeAdminQuotas},
	{name: "volume-admin-actions", run: volumeAdminActions},
	{name: "volume-retype", run: volumeRetype},
	{name: "volume-admin-groups", run: volumeAdminGroups},
	{name: "volume-admin-backends", run: volumeAdminBackends},
	{name: "network-lifecycle", run: networkLifecycle},
	{name: "network-updates", run: networkUpdates},
	{name: "network-list-queries", run: networkListQueries},
	{name: "network-security-groups", run: networkSecurityGroups},
	{name: "network-routers", run: networkRouters},
	{name: "network-floating-ips", run: networkFloatingIPs},
	{name: "network-project-isolation", run: networkProjectIsolation},
	{name: "network-errors", run: networkErrors},
	{name: "network-port-security", run: networkPortSecurity},
	{name: "network-extra-dhcp-options", run: networkExtraDHCPOptions},
	{name: "network-resource-tags", run: networkResourceTags},
	{name: "network-router-routes", run: networkRouterRoutes},
	{name: "network-dual-stack", run: networkDualStack},
	{name: "network-trunks", run: networkTrunks},
	{name: "network-port-forwarding", run: networkPortForwarding},
	{name: "network-subnet-pools", run: networkSubnetPools},
	{name: "network-address-groups", run: networkAddressGroups},
	{name: "network-sharing", run: networkSharing},
	{name: "network-policy-roles", run: networkPolicyRoles},
	{name: "network-admin-lists", run: networkAdminLists},
	{name: "network-admin-quotas", run: networkAdminQuotas},
	{name: "network-admin-floating-ips", run: networkAdminFloatingIPs},
	{name: "network-admin-qos", run: networkAdminQoS},
	{name: "network-admin-agents", run: networkAdminAgents},
	{name: "compute-server-lifecycle", run: computeServerLifecycle},
	{name: "compute-flavors-keypairs", run: computeFlavorsAndKeypairs},
	{name: "compute-server-states", run: computeServerStates},
	{name: "compute-server-resize-rebuild", run: computeServerResizeRebuild},
	{name: "compute-server-networking", run: computeServerNetworking},
	{name: "compute-server-groups-limits", run: computeServerGroupsLimits},
	{name: "compute-server-volumes", run: computeServerVolumes},
	{name: "compute-server-tags", run: computeServerTags},
	{name: "compute-remote-console", run: computeRemoteConsole},
	{name: "compute-policy-roles", run: computePolicyRoles},
	{name: "compute-admin-flavors", run: computeAdminFlavors},
	{name: "compute-admin-quotas", run: computeAdminQuotas},
	{name: "compute-usage", run: computeUsage},
	{name: "compute-admin-hosts", run: computeAdminHosts},
	{name: "compute-admin-all-tenants", run: computeAdminAllTenants},
	{name: "flow-boot-from-volume", run: flowBootFromVolume},
	{name: "flow-network-life", run: flowNetworkLife},
	{name: "flow-identity-life", run: flowIdentityLife},
	{name: "flow-wait-and-repeat", run: flowWaitAndRepeat},
	{name: "flow-held-actions", run: flowHeldActions},
	{name: "load-balancer-lifecycle", run: loadBalancerLifecycle},
	{name: "dns-lifecycle", run: dnsLifecycle},
	{name: "key-manager-secrets", run: keyManagerSecrets},
	{name: "placement-providers", run: placementProviders},
	{name: "bare-metal-nodes", run: bareMetalNodes},
}

func TestConformance(t *testing.T) {
	if os.Getenv(EnvEnable) == "" {
		t.Skipf("set %s=1 to compare client scenarios between two targets", EnvEnable)
	}
	subjectConfig, err := LoadTargetConfig(SideSubject, getenv)
	require.NoError(t, err)
	referenceConfig, err := LoadTargetConfig(SideReference, getenv)
	require.NoError(t, err)
	allowList, err := LoadAllowList(allowListPath())
	require.NoError(t, err)
	reportDir := reportDirectory(t)
	subject := openTarget(t, subjectConfig)
	reference := openTarget(t, referenceConfig)
	selected := selectedScenarios()

	for _, current := range scenarios {
		if len(selected) > 0 && !selected[current.name] {
			continue
		}
		t.Run(current.name, func(t *testing.T) {
			subjectTranscript, subjectSkipped := runSide(t, current, subject)
			referenceTranscript, referenceSkipped := runSide(t, current, reference)
			if subjectSkipped || referenceSkipped {
				t.Skipf("%s skipped on at least one side", current.name)
			}

			differences := allowList.Apply(current.name, Compare(subjectTranscript, referenceTranscript))
			report := Report(current.name, subjectConfig.Label(), referenceConfig.Label(), differences)
			directory := filepath.Join(reportDir, current.name)
			writeTranscript(t, filepath.Join(directory, SideSubject+".json"), subjectTranscript)
			writeTranscript(t, filepath.Join(directory, SideReference+".json"), referenceTranscript)
			require.NoError(t, os.WriteFile(filepath.Join(directory, "report.txt"), []byte(report), 0o644))

			unallowed := Unallowed(differences)
			assert.Zerof(t, len(unallowed), "%d differences without an allow-list entry; see %s",
				len(unallowed), filepath.Join(directory, "report.txt"))
		})
	}
}

func runSide(t *testing.T, current scenario, opened *target) (Transcript, bool) {
	t.Helper()
	var env *Env
	skipped := false
	t.Run(opened.config.Side, func(t *testing.T) {
		env = newEnv(t, current.name, opened)
		env.recorder.Start()
		defer env.recorder.Stop()

		defer func() { skipped = t.Skipped() }()

		current.run(t, env)
	})
	if env == nil {
		return Transcript{Scenario: current.name, Target: opened.config.Side}, skipped
	}
	return env.transcript(), skipped
}

func allowListPath() string {
	if path := os.Getenv(EnvAllowList); path != "" {
		return path
	}
	return "allowlist.json"
}

func reportDirectory(t *testing.T) string {
	t.Helper()
	directory := os.Getenv(EnvReportDir)
	if directory == "" {
		created, err := os.MkdirTemp("", "sandstack-conformance-")
		require.NoError(t, err)
		directory = created
	}
	t.Logf("conformance reports: %s", directory)
	return directory
}

func selectedScenarios() map[string]bool {
	selected := map[string]bool{}
	for _, name := range strings.Split(os.Getenv(EnvScenarios), ",") {
		if name = strings.TrimSpace(name); name != "" {
			selected[name] = true
		}
	}
	return selected
}

func writeTranscript(t *testing.T, path string, transcript Transcript) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	require.NoError(t, encoder.Encode(transcript))
	require.NoError(t, os.WriteFile(path, encoded.Bytes(), 0o644))
}
