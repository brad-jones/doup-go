package src

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// maxFetchBody is the most of a response body the proxy reads for its own requests, eg: OIDC exchanges.
const maxFetchBody = 10 * 1024 * 1024

// ErrNoIDToken is returned when an OIDC secret is used but there's nowhere to get an ID token from.
var ErrNoIDToken = errors.New(
	"no OIDC ID token is available, run in GitHub Actions with the `id-token: write` permission to use OIDC secrets",
)

// OIDCStatusError is an OIDC endpoint answering with a status other than 2xx. Body is the first 500 characters of
// what it said, it never holds a token as the request failed.
type OIDCStatusError struct {
	What   string
	Status int
	Body   string
}

func (e *OIDCStatusError) Error() string {
	return fmt.Sprintf("%s returned status %d: %s", e.What, e.Status, e.Body)
}

// OIDCResponseError is an OIDC endpoint answering with something that can't be used.
type OIDCResponseError struct {
	What   string
	Reason string
}

func (e *OIDCResponseError) Error() string {
	return e.What + " returned an invalid response: " + e.Reason
}

// ExpiresTooSoonError is a minted token that would have to be replaced as soon as it was minted.
type ExpiresTooSoonError struct {
	Provider OIDCProvider
}

func (e *ExpiresTooSoonError) Error() string {
	return fmt.Sprintf("the %s token expires too soon to be used", e.Provider)
}

// DefaultFetchClient sends the proxy's own requests, eg: to exchange OIDC tokens. They aren't a plugin's requests, so
// no policy applies to them, & they never go through another proxy.
func DefaultFetchClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: 5 * time.Minute}
}

// IDTokenSource fetches an OIDC ID token for an audience, from wherever the host gets them, eg: GitHub Actions.
type IDTokenSource interface {
	IDToken(ctx context.Context, audience string) (string, error)
}

// GitHubActions fetches ID tokens from GitHub Actions, see
// <https://docs.github.com/en/actions/reference/security/oidc>.
type GitHubActions struct {
	config GithubIDToken
	client *http.Client
}

// NewGitHubActions fetches ID tokens with client.
func NewGitHubActions(config GithubIDToken, client *http.Client) *GitHubActions {
	return &GitHubActions{config: config, client: client}
}

// IDToken fetches an ID token for audience, an empty audience being GitHub's default.
func (g *GitHubActions) IDToken(ctx context.Context, audience string) (string, error) {
	const what = "GitHub Actions' ID token endpoint"
	u, err := url.Parse(g.config.RequestURL)
	if err != nil {
		return "", fmt.Errorf("the github config is invalid: %w", err)
	}
	if audience != "" {
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += "audience=" + url.QueryEscape(audience)
	}
	header := http.Header{
		"Authorization": {"Bearer " + g.config.RequestToken},
		"Accept":        {"application/json; api-version=2.0"},
	}
	body, err := fetch(ctx, g.client, what, http.MethodGet, u.String(), header, nil)
	if err != nil {
		return "", err
	}
	token, err := decode[struct {
		Value string `json:"value"`
	}](what, body)
	if err != nil {
		return "", err
	}
	return required(what, token.Value, "value")
}

// AudienceFor is the audience of the ID token each provider expects, matching Dependabot's defaults.
func AudienceFor(credential OIDCCredential) string {
	switch {
	case credential.Azure != nil:
		return "api://AzureADTokenExchange"
	case credential.Jfrog != nil:
		return credential.Jfrog.Audience
	case credential.AWS != nil:
		return cmp.Or(credential.AWS.Audience, "sts.amazonaws.com")
	case credential.Cloudsmith != nil:
		return credential.Cloudsmith.Audience
	case credential.GCP != nil:
		return cmp.Or(credential.GCP.Audience, "//iam.googleapis.com/"+credential.GCP.WorkloadIdentityProvider)
	}
	return ""
}

// AccessToken is a minted credential. It formats without its Token, so printing it never leaks it.
type AccessToken struct {
	Token     string
	ExpiresAt time.Time
}

func (t AccessToken) String() string {
	return "AccessToken{Token: <redacted>, ExpiresAt: " + t.ExpiresAt.String() + "}"
}

func (t AccessToken) GoString() string {
	return t.String()
}

type oauthToken struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

// Exchange exchanges idToken for a short lived access token, sending its requests with client.
func Exchange(
	ctx context.Context,
	credential OIDCCredential,
	idToken string,
	client *http.Client,
) (AccessToken, error) {
	now := time.Now()
	switch {
	case credential.Azure != nil:
		return exchangeAzure(ctx, *credential.Azure, idToken, client, now)
	case credential.Jfrog != nil:
		return exchangeJfrog(ctx, *credential.Jfrog, idToken, client, now)
	case credential.AWS != nil:
		return exchangeAWS(ctx, *credential.AWS, idToken, client, now)
	case credential.Cloudsmith != nil:
		return exchangeCloudsmith(ctx, *credential.Cloudsmith, idToken, client, now)
	case credential.GCP != nil:
		return exchangeGCP(ctx, *credential.GCP, idToken, client, now)
	}
	return AccessToken{}, errors.New("oidc credential has no provider")
}

func exchangeAzure(ctx context.Context, c OIDCAzure, idToken string, client *http.Client, now time.Time) (
	AccessToken, error,
) {
	const what = "Azure AD"
	form := url.Values{
		"client_id":             {c.ClientID},
		"scope":                 {"499b84ac-1321-427f-aa17-267ca6975798/.default"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"client_assertion":      {idToken},
		"grant_type":            {"client_credentials"},
	}
	u := "https://login.microsoftonline.com/" + url.PathEscape(c.TenantID) + "/oauth2/v2.0/token"
	token, err := fetchJSON[oauthToken](ctx, client, what, u, formHeader, []byte(form.Encode()))
	if err != nil {
		return AccessToken{}, err
	}
	value, err := required(what, token.AccessToken, "access_token")
	return AccessToken{Token: value, ExpiresAt: now.Add(seconds(token.ExpiresIn))}, err
}

func exchangeJfrog(ctx context.Context, c OIDCJfrog, idToken string, client *http.Client, now time.Time) (
	AccessToken, error,
) {
	const what = "JFrog"
	body, err := json.Marshal(struct {
		GrantType           string `json:"grant_type"`
		SubjectTokenType    string `json:"subject_token_type"`
		SubjectToken        string `json:"subject_token"`
		ProviderName        string `json:"provider_name"`
		ProviderType        string `json:"provider_type"`
		Audience            string `json:"audience,omitzero"`
		IdentityMappingName string `json:"identity_mapping_name,omitzero"`
	}{
		GrantType:           "urn:ietf:params:oauth:grant-type:token-exchange",
		SubjectTokenType:    "urn:ietf:params:oauth:token-type:id_token",
		SubjectToken:        idToken,
		ProviderName:        c.ProviderName,
		ProviderType:        "GitHub",
		Audience:            c.Audience,
		IdentityMappingName: c.IdentityMappingName,
	})
	if err != nil {
		return AccessToken{}, err
	}
	u := strings.TrimRight(c.URL, "/") + "/access/api/v1/oidc/token"
	token, err := fetchJSON[oauthToken](ctx, client, what, u, jsonHeader, body)
	if err != nil {
		return AccessToken{}, err
	}
	value, err := required(what, token.AccessToken, "access_token")
	expiresIn := token.ExpiresIn
	if expiresIn == 0 {
		expiresIn = 24 * 60 * 60
	}
	return AccessToken{Token: value, ExpiresAt: now.Add(seconds(expiresIn))}, err
}

func exchangeAWS(ctx context.Context, c OIDCAWS, idToken string, client *http.Client, now time.Time) (
	AccessToken, error,
) {
	// AssumeRoleWithWebIdentity is unsigned, the ID token is the credential.
	const stsWhat = "AWS STS"
	form := url.Values{
		"Action":           {"AssumeRoleWithWebIdentity"},
		"Version":          {"2011-06-15"},
		"RoleArn":          {"arn:aws:iam::" + c.AccountID + ":role/" + c.RoleName},
		"RoleSessionName":  {"doup"},
		"WebIdentityToken": {idToken},
	}
	body, err := fetch(ctx, client, stsWhat, http.MethodPost, "https://sts.amazonaws.com/", formHeader,
		[]byte(form.Encode()))
	if err != nil {
		return AccessToken{}, err
	}
	var sts struct {
		Credentials struct {
			AccessKeyID     string `xml:"AccessKeyId"`
			SecretAccessKey string `xml:"SecretAccessKey"`
			SessionToken    string `xml:"SessionToken"`
		} `xml:"AssumeRoleWithWebIdentityResult>Credentials"`
	}
	if err := xml.Unmarshal(body, &sts); err != nil {
		return AccessToken{}, &OIDCResponseError{What: stsWhat, Reason: err.Error()}
	}
	credentials := aws.Credentials{
		AccessKeyID:     sts.Credentials.AccessKeyID,
		SecretAccessKey: sts.Credentials.SecretAccessKey,
		SessionToken:    sts.Credentials.SessionToken,
	}
	for _, field := range [][2]string{
		{"AccessKeyId", credentials.AccessKeyID},
		{"SecretAccessKey", credentials.SecretAccessKey},
		{"SessionToken", credentials.SessionToken},
	} {
		if _, err := required(stsWhat, field[1], field[0]); err != nil {
			return AccessToken{}, err
		}
	}

	const what = "AWS CodeArtifact"
	u := "https://codeartifact." + c.Region + ".amazonaws.com/v1/authorization-token?" + url.Values{
		"domain": {c.Domain}, "domain-owner": {c.DomainOwner},
	}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, http.NoBody)
	if err != nil {
		return AccessToken{}, fmt.Errorf("the aws config is invalid: %w", err)
	}
	emptyHash := sha256.Sum256(nil)
	if err := v4.NewSigner().SignHTTP(ctx, credentials, req, hex.EncodeToString(emptyHash[:]), "codeartifact",
		c.Region, now); err != nil {
		return AccessToken{}, fmt.Errorf("signing the request to %s failed: %w", what, err)
	}
	token, err := fetchJSON[struct {
		AuthorizationToken string   `json:"authorizationToken"`
		Expiration         *float64 `json:"expiration"`
	}](ctx, client, what, u, req.Header, nil)
	if err != nil {
		return AccessToken{}, err
	}
	if token.Expiration == nil {
		return AccessToken{}, &OIDCResponseError{What: what, Reason: "expiration is missing"}
	}
	value, err := required(what, token.AuthorizationToken, "authorizationToken")
	whole, fraction := math.Modf(max(*token.Expiration, 0))
	return AccessToken{Token: value, ExpiresAt: time.Unix(int64(whole), int64(fraction*1e9))}, err
}

func exchangeCloudsmith(ctx context.Context, c OIDCCloudsmith, idToken string, client *http.Client, now time.Time) (
	AccessToken, error,
) {
	const what = "Cloudsmith"
	body, err := json.Marshal(map[string]string{"oidc_token": idToken, "service_slug": c.ServiceSlug})
	if err != nil {
		return AccessToken{}, err
	}
	u := "https://" + cmp.Or(c.APIHost, "api.cloudsmith.io") + "/openid/" + url.PathEscape(c.Namespace) + "/"
	token, err := fetchJSON[struct {
		Token string `json:"token"`
	}](ctx, client, what, u, jsonHeader, body)
	if err != nil {
		return AccessToken{}, err
	}
	value, err := required(what, token.Token, "token")
	// Cloudsmith tokens are valid for 2 hours according to their documentation.
	return AccessToken{Token: value, ExpiresAt: now.Add(2 * time.Hour)}, err
}

func exchangeGCP(ctx context.Context, c OIDCGCP, idToken string, client *http.Client, now time.Time) (
	AccessToken, error,
) {
	const scope = "https://www.googleapis.com/auth/cloud-platform"
	const stsWhat = "Google STS"
	body, err := json.Marshal(map[string]string{
		"audience":           AudienceFor(OIDCCredential{GCP: &c}),
		"grantType":          "urn:ietf:params:oauth:grant-type:token-exchange",
		"requestedTokenType": "urn:ietf:params:oauth:token-type:access_token",
		"subjectTokenType":   "urn:ietf:params:oauth:token-type:jwt",
		"subjectToken":       idToken,
		"scope":              scope,
	})
	if err != nil {
		return AccessToken{}, err
	}
	federated, err := fetchJSON[oauthToken](ctx, client, stsWhat, "https://sts.googleapis.com/v1/token", jsonHeader,
		body)
	if err != nil {
		return AccessToken{}, err
	}
	token, err := required(stsWhat, federated.AccessToken, "access_token")
	if err != nil || c.ServiceAccount == "" {
		return AccessToken{Token: token, ExpiresAt: now.Add(seconds(federated.ExpiresIn))}, err
	}

	const what = "Google IAM"
	u := "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/" + url.PathEscape(c.ServiceAccount) +
		":generateAccessToken"
	header := jsonHeader.Clone()
	header.Set("Authorization", "Bearer "+token)
	body, err = json.Marshal(map[string][]string{"scope": {scope}})
	if err != nil {
		return AccessToken{}, err
	}
	impersonated, err := fetchJSON[struct {
		AccessToken string `json:"accessToken"`
		ExpireTime  string `json:"expireTime"`
	}](ctx, client, what, u, header, body)
	if err != nil {
		return AccessToken{}, err
	}
	expireTime, err := required(what, impersonated.ExpireTime, "expireTime")
	if err != nil {
		return AccessToken{}, err
	}
	expiresAt, err := time.Parse(time.RFC3339, expireTime)
	if err != nil {
		return AccessToken{}, &OIDCResponseError{What: what, Reason: "expireTime: " + err.Error()}
	}
	value, err := required(what, impersonated.AccessToken, "accessToken")
	return AccessToken{Token: value, ExpiresAt: expiresAt}, err
}

// refreshBuffer is how long before it expires a token is replaced. GitHub ID tokens, & so direct GCP WIF tokens, only
// last 5 minutes.
func refreshBuffer(credential OIDCCredential) time.Duration {
	if credential.GCP != nil && credential.GCP.ServiceAccount == "" {
		return 4 * time.Minute
	}
	return 5 * time.Minute
}

// OIDCToken mints an access token on first use & reuses it until it's about to expire. Safe for concurrent use.
type OIDCToken struct {
	credential OIDCCredential
	idTokens   IDTokenSource
	client     *http.Client
	mu         sync.Mutex
	current    *AccessToken
}

// NewOIDCToken mints with an ID token from idTokens, nil when there's nowhere to get one so minting always fails with
// ErrNoIDToken. Its requests are sent with client.
func NewOIDCToken(credential OIDCCredential, idTokens IDTokenSource, client *http.Client) *OIDCToken {
	return &OIDCToken{credential: credential, idTokens: idTokens, client: client}
}

// Get returns the current token, minting a new one when there's none or it's about to expire.
func (t *OIDCToken) Get(ctx context.Context) (string, error) {
	buffer := refreshBuffer(t.credential)
	// Held while minting, so concurrent requests wait for the one token rather than each minting their own.
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current != nil && t.current.ExpiresAt.After(time.Now().Add(buffer)) {
		return t.current.Token, nil
	}
	if t.idTokens == nil {
		return "", ErrNoIDToken
	}
	idToken, err := t.idTokens.IDToken(ctx, AudienceFor(t.credential))
	if err != nil {
		return "", err
	}
	minted, err := Exchange(ctx, t.credential, idToken, t.client)
	if err != nil {
		return "", err
	}
	if !minted.ExpiresAt.After(time.Now().Add(buffer)) {
		return "", &ExpiresTooSoonError{Provider: t.credential.Provider()}
	}
	t.current = &minted
	return minted.Token, nil
}

var (
	formHeader = http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	jsonHeader = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}}
)

// fetch sends a request & returns the body of a successful response.
func fetch(ctx context.Context, client *http.Client, what, method, u string, header http.Header, body []byte) (
	[]byte, error,
) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("the request to %s is invalid: %w", what, err)
	}
	req.Header = header.Clone()
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "doup_proxy/"+Version)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the request to %s failed: %w", what, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBody))
	if err != nil {
		return nil, fmt.Errorf("reading the response from %s failed: %w", what, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text := []rune(strings.ToValidUTF8(string(data), "\uFFFD"))
		return nil, &OIDCStatusError{What: what, Status: resp.StatusCode, Body: string(text[:min(len(text), 500)])}
	}
	return data, nil
}

func fetchJSON[T any](ctx context.Context, client *http.Client, what, u string, header http.Header, body []byte) (
	T, error,
) {
	data, err := fetch(ctx, client, what, http.MethodPost, u, header, body)
	if err != nil {
		var zero T
		return zero, err
	}
	return decode[T](what, data)
}

func decode[T any](what string, data []byte) (T, error) {
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		return out, &OIDCResponseError{What: what, Reason: err.Error()}
	}
	return out, nil
}

func required(what, value, field string) (string, error) {
	if value == "" {
		return "", &OIDCResponseError{What: what, Reason: field + " is missing"}
	}
	return value, nil
}

func seconds(n int64) time.Duration {
	return time.Duration(n) * time.Second
}
