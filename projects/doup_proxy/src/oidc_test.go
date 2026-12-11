package src

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cannedResponse struct {
	status int
	body   string
}

type recordedRequest struct {
	method string
	url    string
	header http.Header
	body   string
}

// fakeEndpoints answers every request with the next canned response, recording the requests.
type fakeEndpoints struct {
	mu        sync.Mutex
	responses []cannedResponse
	requests  []recordedRequest
}

func newFakeEndpoints(responses ...cannedResponse) (*fakeEndpoints, *http.Client) {
	fake := &fakeEndpoints{responses: responses}
	return fake, &http.Client{Transport: fake}
}

func (f *fakeEndpoints) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, recordedRequest{req.Method, req.URL.String(), req.Header.Clone(), string(body)})
	if len(f.responses) == 0 {
		panic("an unexpected request to " + req.URL.String())
	}
	next := f.responses[0]
	f.responses = f.responses[1:]
	return &http.Response{
		StatusCode: next.status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(next.body)),
		Request:    req,
	}, nil
}

func (f *fakeEndpoints) request(i int) recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

type fixedIDTokens struct {
	mu        sync.Mutex
	audiences []string
}

func (f *fixedIDTokens) IDToken(_ context.Context, audience string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audiences = append(f.audiences, audience)
	return "id-token", nil
}

func TestAzure(t *testing.T) {
	fake, client := newFakeEndpoints(cannedResponse{200, `{"access_token":"az","expires_in":3600}`})
	credential := OIDCCredential{Azure: &OIDCAzure{TenantID: "t", ClientID: "c"}}
	token, err := Exchange(t.Context(), credential, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "az", token.Token)
	assert.WithinDuration(t, time.Now().Add(time.Hour), token.ExpiresAt, time.Minute)
	request := fake.request(0)
	assert.Equal(t, "POST", request.method)
	assert.Equal(t, "https://login.microsoftonline.com/t/oauth2/v2.0/token", request.url)
	assert.Contains(t, request.body, "client_assertion=id")
	assert.Contains(t, request.body, "client_id=c")
	assert.Equal(t, "api://AzureADTokenExchange", AudienceFor(credential))
	assert.NotContains(t, token.String(), "az")
}

func TestJfrog(t *testing.T) {
	fake, client := newFakeEndpoints(cannedResponse{200, `{"access_token":"jf"}`})
	credential := OIDCCredential{Jfrog: &OIDCJfrog{URL: "https://acme.jfrog.io/", ProviderName: "gh", Audience: "aud"}}
	token, err := Exchange(t.Context(), credential, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "jf", token.Token)
	assert.True(t, token.ExpiresAt.After(time.Now().Add(23*time.Hour)))
	request := fake.request(0)
	assert.Equal(t, "https://acme.jfrog.io/access/api/v1/oidc/token", request.url)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(request.body), &body))
	assert.Equal(t, "gh", body["provider_name"])
	assert.Equal(t, "aud", body["audience"])
	assert.NotContains(t, body, "identity_mapping_name")
}

func TestAWS(t *testing.T) {
	sts := `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
		<AssumeRoleWithWebIdentityResult><Credentials>
			<AccessKeyId>AKID</AccessKeyId><SecretAccessKey>SECRET</SecretAccessKey><SessionToken>SESSION</SessionToken>
		</Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`
	fake, client := newFakeEndpoints(
		cannedResponse{200, sts},
		cannedResponse{200, `{"authorizationToken":"ca","expiration":32503680000}`},
	)
	credential := OIDCCredential{AWS: &OIDCAWS{
		Region: "us-east-1", AccountID: "123456789012", RoleName: "role", Domain: "dom", DomainOwner: "123456789012",
	}}
	token, err := Exchange(t.Context(), credential, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "ca", token.Token)
	assert.Equal(t, int64(32503680000), token.ExpiresAt.Unix())
	request := fake.request(0)
	assert.Equal(t, "https://sts.amazonaws.com/", request.url)
	assert.Contains(t, request.body, "RoleArn=arn%3Aaws%3Aiam%3A%3A123456789012%3Arole%2Frole")
	assert.Contains(t, request.body, "WebIdentityToken=id")

	request = fake.request(1)
	assert.Equal(t, "POST", request.method)
	assert.Equal(t,
		"https://codeartifact.us-east-1.amazonaws.com/v1/authorization-token?domain=dom&domain-owner=123456789012",
		request.url)
	authorization := request.header.Get("Authorization")
	assert.True(t, strings.HasPrefix(authorization, "AWS4-HMAC-SHA256 Credential=AKID/"), authorization)
	assert.Contains(t, authorization, "/us-east-1/codeartifact/aws4_request")
	assert.Equal(t, "SESSION", request.header.Get("X-Amz-Security-Token"))
	assert.Equal(t, "sts.amazonaws.com", AudienceFor(credential))

	fake, client = newFakeEndpoints(cannedResponse{200, `<AssumeRoleWithWebIdentityResponse/>`})
	_, err = Exchange(t.Context(), credential, "id", client)
	assert.EqualError(t, err, "AWS STS returned an invalid response: AccessKeyId is missing")
	assert.Len(t, fake.requests, 1)
}

func TestCloudsmith(t *testing.T) {
	fake, client := newFakeEndpoints(cannedResponse{200, `{"token":"cs"}`})
	credential := OIDCCredential{Cloudsmith: &OIDCCloudsmith{Namespace: "ns", ServiceSlug: "svc", Audience: "aud"}}
	token, err := Exchange(t.Context(), credential, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "cs", token.Token)
	assert.Equal(t, "https://api.cloudsmith.io/openid/ns/", fake.request(0).url)
	assert.Equal(t, "aud", AudienceFor(credential))
}

func TestGCPWithAndWithoutImpersonation(t *testing.T) {
	provider := "projects/1/locations/global/workloadIdentityPools/p/providers/x"
	direct := OIDCCredential{GCP: &OIDCGCP{WorkloadIdentityProvider: provider}}
	fake, client := newFakeEndpoints(cannedResponse{200, `{"access_token":"fed","expires_in":3600}`})
	token, err := Exchange(t.Context(), direct, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "fed", token.Token)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(fake.request(0).body), &body))
	assert.Equal(t, "//iam.googleapis.com/"+provider, body["audience"])

	impersonated := OIDCCredential{GCP: &OIDCGCP{WorkloadIdentityProvider: provider, ServiceAccount: "sa@x"}}
	fake, client = newFakeEndpoints(
		cannedResponse{200, `{"access_token":"fed"}`},
		cannedResponse{200, `{"accessToken":"sa","expireTime":"2999-01-01T00:00:00Z"}`},
	)
	token, err = Exchange(t.Context(), impersonated, "id", client)
	require.NoError(t, err)
	assert.Equal(t, "sa", token.Token)
	assert.Equal(t, 2999, token.ExpiresAt.Year())
	assert.Equal(t, "Bearer fed", fake.request(1).header.Get("Authorization"))
	assert.True(t, strings.HasSuffix(fake.request(1).url, "/serviceAccounts/sa@x:generateAccessToken"))
}

func TestFailuresSayWhoFailedWithoutTheToken(t *testing.T) {
	credential := OIDCCredential{Azure: &OIDCAzure{TenantID: "t", ClientID: "c"}}
	_, client := newFakeEndpoints(cannedResponse{401, "nope"})
	_, err := Exchange(t.Context(), credential, "secret-id-token", client)
	assert.EqualError(t, err, "Azure AD returned status 401: nope")

	_, client = newFakeEndpoints(cannedResponse{200, "{}"})
	_, err = Exchange(t.Context(), credential, "id", client)
	assert.EqualError(t, err, "Azure AD returned an invalid response: access_token is missing")
}

func TestTokensAreReusedUntilTheyAreAboutToExpire(t *testing.T) {
	_, client := newFakeEndpoints(
		cannedResponse{200, `{"access_token":"one","expires_in":3600}`},
		cannedResponse{200, `{"access_token":"short","expires_in":60}`},
	)
	ids := &fixedIDTokens{}
	credential := OIDCCredential{Azure: &OIDCAzure{TenantID: "t", ClientID: "c"}}
	token := NewOIDCToken(credential, ids, client)
	for range 2 {
		value, err := token.Get(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "one", value)
	}
	assert.Equal(t, []string{"api://AzureADTokenExchange"}, ids.audiences)

	_, err := NewOIDCToken(credential, ids, client).Get(t.Context())
	var tooSoon *ExpiresTooSoonError
	require.ErrorAs(t, err, &tooSoon)
	assert.Equal(t, OIDCProviderAzure, tooSoon.Provider)

	_, err = NewOIDCToken(credential, nil, client).Get(t.Context())
	assert.ErrorIs(t, err, ErrNoIDToken)
}

func TestGitHubActionsIDTokens(t *testing.T) {
	fake, client := newFakeEndpoints(cannedResponse{200, `{"value":"jwt"}`})
	source := NewGitHubActions(GithubIDToken{RequestURL: "https://gh.example/token?api=1", RequestToken: "rt"}, client)
	token, err := source.IDToken(t.Context(), "aud ience")
	require.NoError(t, err)
	assert.Equal(t, "jwt", token)
	assert.Equal(t, "https://gh.example/token?api=1&audience=aud+ience", fake.request(0).url)
	assert.Equal(t, "Bearer rt", fake.request(0).header.Get("Authorization"))
}
