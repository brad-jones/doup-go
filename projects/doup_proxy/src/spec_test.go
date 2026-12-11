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

func TestEventsAreTaggedByTheirKind(t *testing.T) {
	event := ProxyEvent{Ready: &ReadyEvent{Version: "1", CACertPEM: "pem"}}
	text, err := json.Marshal(event)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ready":{"version":"1","ca_cert_pem":"pem"}}`, string(text))
	var back ProxyEvent
	require.NoError(t, json.Unmarshal(text, &back))
	assert.Equal(t, event, back)

	text, err = json.Marshal(ProxyEvent{Log: &LogEntry{Decision: DecisionAllowed, Cache: CacheBypass}})
	require.NoError(t, err)
	assert.Contains(t, string(text), `"status":null`)
	assert.Contains(t, string(text), `"secrets_used":[]`)
}

func TestProxyConfigDefaultsItsPort(t *testing.T) {
	var config ProxyConfig
	require.NoError(t, json.Unmarshal([]byte(`{"listen_address":"10.0.0.2","session":{"id":"s"}}`), &config))
	assert.Equal(t, ProxyPort, config.Port)
	assert.Equal(t, "10.0.0.2", config.ListenAddress.String())
	assert.Nil(t, config.Cache)

	require.NoError(t, json.Unmarshal([]byte(`{"listen_address":"::1","port":8080,"session":{"id":"s"}}`), &config))
	assert.Equal(t, uint16(8080), config.Port)
}

func TestGithubIDTokensAreRedacted(t *testing.T) {
	token := GithubIDToken{RequestURL: "https://gh.example/token", RequestToken: "hunter2"}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.NotContains(t, fmt.Sprintf(verb, token), "hunter2", verb)
	}

	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", "https://gh.example/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "")
	assert.Nil(t, GithubIDTokenFromEnv())
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "hunter2")
	assert.Equal(t, &token, GithubIDTokenFromEnv())
}
