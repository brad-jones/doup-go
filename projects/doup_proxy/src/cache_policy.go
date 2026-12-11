package src

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pquerna/cachecontrol/cacheobject"
)

// cachePolicy decides when a stored response may be reused, RFC 9111 for a shared cache. Whether a response may be
// stored & for how long it's fresh comes from pquerna/cachecontrol, the rest (Vary, request directives, validators &
// 304s) is here. It's kept in the entry's file, so it holds only what the plugin sent (placeholders, never secrets).
type cachePolicy struct {
	Method        string      `json:"method"`
	URL           string      `json:"url"`
	RequestHeader http.Header `json:"request_header"`
	Status        int         `json:"status"`
	// Header is the response's end to end headers, without Set-Cookie.
	Header       http.Header `json:"header"`
	ResponseTime time.Time   `json:"response_time"`
	// InitialAge is the response's Age when it was received, in seconds.
	InitialAge int64 `json:"initial_age"`
	// Lifetime is how long the response is fresh for from when it was generated, in seconds.
	Lifetime int64 `json:"lifetime"`
}

// newCachePolicy is the policy of a response received at now, false when a shared cache may not store it.
func newCachePolicy(req *http.Request, status int, header http.Header, now time.Time) (*cachePolicy, bool) {
	if header.Get("Vary") == "*" {
		return nil, false
	}
	reasons, expires, err := cacheobject.UsingRequestResponse(req, status, header, false)
	if err != nil || len(reasons) > 0 {
		return nil, false
	}
	policy := &cachePolicy{
		Method:        req.Method,
		URL:           req.URL.String(),
		RequestHeader: req.Header.Clone(),
		Status:        status,
		Header:        header.Clone(),
		ResponseTime:  now,
	}
	if age, err := strconv.ParseInt(header.Get("Age"), 10, 64); err == nil && age > 0 {
		policy.InitialAge = age
	}
	directives, _ := cacheobject.ParseResponseCacheControl(header.Get("Cache-Control"))
	if !expires.IsZero() && !directives.NoCachePresent {
		// pquerna/cachecontrol's expiry is from the time it looked, which is close enough to now.
		policy.Lifetime = int64(time.Until(expires).Round(time.Second) / time.Second)
	}
	return policy, true
}

// age is how old the response is at now, in seconds.
func (p *cachePolicy) age(now time.Time) int64 {
	return p.InitialAge + int64(max(now.Sub(p.ResponseTime), 0)/time.Second)
}

// timeToLive is how much longer the response is fresh for.
func (p *cachePolicy) timeToLive(now time.Time) time.Duration {
	return time.Duration(max(p.Lifetime-p.age(now), 0)) * time.Second
}

// revalidatable reports whether the response has a validator, so it can be revalidated once stale.
func (p *cachePolicy) revalidatable() bool {
	return p.Header.Get("ETag") != "" || p.Header.Get("Last-Modified") != ""
}

// matches reports whether the stored response is for req: the same method, URL & headers named by Vary.
func (p *cachePolicy) matches(req *http.Request) bool {
	if p.Method != req.Method || p.URL != req.URL.String() {
		return false
	}
	for _, vary := range p.Header.Values("Vary") {
		for name := range strings.SplitSeq(vary, ",") {
			name = strings.TrimSpace(name)
			if name == "*" {
				return false
			}
			if name != "" && normalizedValues(p.RequestHeader, name) != normalizedValues(req.Header, name) {
				return false
			}
		}
	}
	return true
}

// fresh reports whether the stored response may be used for req at now without revalidating it.
func (p *cachePolicy) fresh(req *http.Request, now time.Time) bool {
	response, err := cacheobject.ParseResponseCacheControl(p.Header.Get("Cache-Control"))
	if err != nil || response.NoCachePresent {
		return false
	}
	request, err := cacheobject.ParseRequestCacheControl(req.Header.Get("Cache-Control"))
	if err != nil || request.NoCache {
		return false
	}
	if req.Header.Get("Cache-Control") == "" && strings.Contains(req.Header.Get("Pragma"), "no-cache") {
		return false
	}
	age := p.age(now)
	if request.MaxAge != -1 && age > int64(request.MaxAge) {
		return false
	}
	if request.MinFresh != -1 && p.Lifetime-age < int64(request.MinFresh) {
		return false
	}
	// A shared cache may only serve a stale response when the client asks for it & the server allows it.
	// pquerna/cachecontrol sets MaxStaleSet for a bare `max-stale` (any staleness) & MaxStale for `max-stale=N`.
	stale := int64(0)
	if (request.MaxStaleSet || request.MaxStale != -1) && !response.MustRevalidate && !response.ProxyRevalidate &&
		response.SMaxAge == -1 {
		if request.MaxStale == -1 {
			return true
		}
		stale = int64(request.MaxStale)
	}
	return age < p.Lifetime+stale
}

// responseHeader is the stored response's headers as sent from the cache at now, with its current Age.
func (p *cachePolicy) responseHeader(now time.Time) http.Header {
	header := p.Header.Clone()
	header.Set("Age", strconv.FormatInt(p.age(now), 10))
	return header
}

// conditional are the headers to revalidate the stored response with, empty when it has no validator.
func (p *cachePolicy) conditional() http.Header {
	header := http.Header{}
	if etag := p.Header.Get("ETag"); etag != "" {
		header.Set("If-None-Match", etag)
	}
	if modified := p.Header.Get("Last-Modified"); modified != "" {
		header.Set("If-Modified-Since", modified)
	}
	return header
}

// revalidated is the policy after a revalidation of the stored response, at now, answered with status & header. False
// when the stored response may not be used, ie: it changed or the answer isn't a 304 for it, see RFC 9111 4.3.4.
func (p *cachePolicy) revalidated(req *http.Request, status int, header http.Header, now time.Time) (
	*cachePolicy, bool,
) {
	if status != http.StatusNotModified {
		return nil, false
	}
	storedETag, etag := p.Header.Get("ETag"), header.Get("ETag")
	storedModified, modified := p.Header.Get("Last-Modified"), header.Get("Last-Modified")
	var matches bool
	switch {
	case etag != "" && storedETag != "":
		matches = strings.TrimPrefix(etag, "W/") == strings.TrimPrefix(storedETag, "W/")
	case etag == "" && storedModified != "":
		matches = modified == storedModified
	case etag == "" && storedETag == "" && storedModified == "" && modified == "":
		matches = true
	}
	if !matches {
		return nil, false
	}
	merged := p.Header.Clone()
	for name, values := range header {
		switch http.CanonicalHeaderKey(name) {
		case "Content-Length", "Content-Encoding", "Transfer-Encoding", "Content-Range", "Set-Cookie":
			continue
		}
		merged[http.CanonicalHeaderKey(name)] = values
	}
	stored := &http.Request{Method: p.Method, URL: req.URL, Header: p.RequestHeader}
	return newCachePolicy(stored, p.Status, merged, now)
}

func normalizedValues(header http.Header, name string) string {
	var values []string
	for _, value := range header.Values(name) {
		for part := range strings.SplitSeq(value, ",") {
			values = append(values, strings.TrimSpace(part))
		}
	}
	return strings.Join(values, ",")
}
