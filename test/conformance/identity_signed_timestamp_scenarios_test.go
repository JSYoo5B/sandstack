package conformance

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identitySignedTimestampForms(t *testing.T, env *Env) {
	primary := env.Primary()
	member := primary.Identity()
	admin := env.Admin().Identity()
	ctx := env.Ctx()
	credential, err := ec2credentials.Create(ctx, member, primary.UserID(),
		ec2credentials.CreateOpts{TenantID: primary.ProjectID()}).Extract()
	require.NoError(t, err)
	env.Alias(credential.Access, "timestamp-ec2-access")
	env.Alias(credential.Secret, "timestamp-ec2-secret")
	env.Cleanup("signed timestamp EC2 credential", func(ctx context.Context) error {
		return ec2credentials.Delete(ctx, member, primary.UserID(), credential.Access).ExtractErr()
	})
	checkClaims := func(result tokens.CreateResult, label string, exposesID bool) {
		t.Helper()
		require.NoError(t, result.Err)
		id, err := result.ExtractTokenID()
		require.NoError(t, err)
		if exposesID {
			require.NotEmpty(t, id)
			env.Alias(id, "signed-timestamp-"+label+"-token")
			env.Cleanup("signed timestamp token "+label, func(ctx context.Context) error {
				return tokens.Revoke(ctx, admin, id).Err
			})
		} else {
			assert.Empty(t, id)
			assert.Empty(t, result.Header.Get("X-Subject-Token"))
		}
		user, err := result.ExtractUser()
		require.NoError(t, err)
		assert.Equal(t, primary.UserID(), user.ID)
		project, err := result.ExtractProject()
		require.NoError(t, err)
		assert.Equal(t, primary.ProjectID(), project.ID)
		var body struct {
			Methods []string `json:"methods"`
		}
		require.NoError(t, result.ExtractInto(&body))
		assert.Equal(t, []string{"ec2credential"}, body.Methods)
	}

	for _, form := range []struct {
		label, timestamp string
	}{
		{label: "year-only", timestamp: "2099"},
		{label: "fullwidth-epoch", timestamp: "４１０２４４４８００"},
		// Garay digits encode epoch 4070908800 in the pinned Unicode 16 profile.
		{
			label: "garay-epoch",
			timestamp: "\U00010D44\U00010D40\U00010D47\U00010D40\U00010D49" +
				"\U00010D40\U00010D48\U00010D48\U00010D40\U00010D40",
		},
	} {
		env.Alias(form.timestamp, "signed-"+form.label+"-timestamp")
		v2 := &ec2tokens.AuthOptions{
			Access: credential.Access, Secret: credential.Secret,
			Host: "conformance.example.test", Verb: "GET", Path: "/",
			Params: map[string]string{
				"SignatureVersion": "2", "SignatureMethod": ec2tokens.EC2CredentialsHmacSha256V2,
				"Timestamp": form.timestamp,
			},
		}
		prepared, err := v2.ToTokenV3CreateMap(nil)
		require.NoError(t, err)
		v2Signature := prepared["credentials"].(map[string]any)["signature"].([]byte)
		env.Alias(base64.StdEncoding.EncodeToString(v2Signature), "signed-"+form.label+"-v2-signature")
		checkClaims(ec2tokens.Create(ctx, admin, v2), form.label, true)

		payload := []byte("GET\n\n\n" + form.timestamp + "\n/bucket")
		signer := hmac.New(sha1.New, []byte(credential.Secret))
		_, err = signer.Write(payload)
		require.NoError(t, err)
		signature := signer.Sum(nil)
		env.Alias(base64.StdEncoding.EncodeToString(payload), "signed-"+form.label+"-s3-payload")
		env.Alias(base64.StdEncoding.EncodeToString(signature), "signed-"+form.label+"-s3-signature")
		checkClaims(ec2tokens.ValidateS3Token(ctx, admin, &ec2tokens.AuthOptions{
			Access: credential.Access, Token: payload, Signature: signature,
		}), form.label, false)
	}
}
