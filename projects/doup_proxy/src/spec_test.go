package src

import (
	"encoding/json/v2"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSessionSecretsAreFlatAndRedacted(t *testing.T) {
	var secret SessionSecret
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "token", "placeholder": "doup_0123456789abcdef", "hosts": ["api.github.com"], "value": "hunter2"
	}`), &secret))
	assert.Equal(t, "hunter2", secret.Source.Value)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.NotContains(t, fmt.Sprintf(verb, secret), "hunter2", verb)
	}

	var oidc SessionSecret
	require.NoError(t, json.Unmarshal([]byte(`{
		"name": "jfrog", "placeholder": "doup_0123456789abcdef", "hosts": ["acme.jfrog.io"],
		"oidc": {"provider": "jfrog", "url": "https://acme.jfrog.io", "provider_name": "github"}
	}`), &oidc))
	require.True(t, oidc.Source.IsOIDC())
	assert.Equal(t, OIDCProviderJfrog, oidc.Source.OIDC.Provider())
	assert.Equal(t, "https://acme.jfrog.io", oidc.Source.OIDC.Jfrog.URL)
}

func TestOIDCCredentialsRoundTrip(t *testing.T) {
	for _, text := range []string{
		`{"provider":"azure","tenant_id":"t","client_id":"c"}`,
		`{"provider":"jfrog","url":"u","provider_name":"p","audience":"a"}`,
		`{"provider":"aws","region":"r","account_id":"1","role_name":"n","domain":"d","domain_owner":"o"}`,
		`{"provider":"cloudsmith","namespace":"n","service_slug":"s","audience":"a"}`,
		`{"provider":"gcp","workload_identity_provider":"w"}`,
	} {
		var credential OIDCCredential
		require.NoError(t, json.Unmarshal([]byte(text), &credential), text)
		out, err := json.Marshal(credential)
		require.NoError(t, err)
		assert.JSONEq(t, text, string(out))
	}
}

func TestOIDCCredentialsRejectUnknownFieldsAndProviders(t *testing.T) {
	var credential OIDCCredential
	assert.Error(t, json.Unmarshal([]byte(`{"provider":"azure","tenant_id":"t","client_id":"c","x":1}`), &credential))
	assert.Error(t, json.Unmarshal([]byte(`{"provider":"nope"}`), &credential))
	_, err := json.Marshal(OIDCCredential{})
	assert.Error(t, err)
}
