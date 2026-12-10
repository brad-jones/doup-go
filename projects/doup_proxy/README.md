# doup_proxy

The parts of doup's network proxy that the rest of doup needs to describe what a plugin may reach: network rules & the
types shared with the proxy. Ported from the Rust crate
[`doup-proxy`](https://github.com/brad-jones/doup/tree/master/projects/proxy).

> **Only partially ported.** So far this module holds what [doup_config](../doup_config/) needs, the equivalent of the
> Rust crate built with no features: all of `rules`, & the parts of `spec` describing secrets & the cache. The request
> pipeline (`client` feature), the MITM proxy server (`server` feature) & the sidecar's stdin/stdout protocol types
> (`ProxyConfig`, `ProxyEvent`, `LogEntry`, `SessionSpec`, `GithubIdToken`, ...) are still to be ported.

## Network rules

`ParseRule` parses an entry of an allow or deny list, or of the `hosts` of a secret. A `Rule` is one of:

- `example.com`: exactly that host.
- `*.example.com`: any subdomain of example.com, but not example.com itself.
- `1.2.3.4`, `::1`: exactly that IP address.
- `10.0.0.0/8`, `fd00::/8`: any IP address in that range.

A host or a single IP address may also be limited to one port, eg: `example.com:8443`, `1.2.3.4:80` or `[::1]:8080`.
Rules are case insensitive & a trailing dot is ignored. Anything else fails with a `*RuleError`, naming the rule (which
is never a secret) & why.

`Rule.Matches(Destination{Host, Port, IP})` reports whether a request matches: a host rule matches the host the request
was addressed to, a CIDR rule the IP address it is sent to (or the host, when it was addressed to an IP address).
IPv4-mapped IPv6 addresses (`::ffff:10.0.0.1`) are compared as the IPv4 address they map. `IsNonPublicIP` reports
whether an IP is loopback, private, link-local (eg: cloud metadata), reserved or otherwise not on the internet.

## Secrets & the cache

- `SecretSource` is where a secret's value comes from: its `Value` or an `OIDC` credential minted by the proxy. It
  prints as `Value(<redacted>)` (or `OIDC(<provider>)`) with every `fmt` verb, so it never leaks a secret.
- `OIDCCredential` holds exactly one of `Azure`, `Jfrog`, `AWS`, `Cloudsmith` or `GCP`. As JSON it's an object tagged by
  `provider`, eg: `{"provider": "azure", "tenant_id": "t", "client_id": "c"}`, & unknown fields are rejected.
- `SessionSecret` is a secret as a plugin's proxy session takes it: its name, the placeholder the plugin sees in its
  place (`PlaceholderPrefix` & 40 hex chars) & the only hosts it's sent to. Its `Source` is embedded in its JSON as
  `value` or `oidc`.
- `CacheOptions` bounds the response cache, `DefaultCacheOptions()` being 1 GiB holding responses of up to 100 MiB.

## Differences from the Rust version

| Rust                                                   | Go                                                                                   |
| ------------------------------------------------------ | ------------------------------------------------------------------------------------ |
| `Rule::parse` / `parse_rules`                          | `ParseRule` / `ParseRules`                                                           |
| `Destination { host: &str, port, ip: Option<IpAddr> }` | `Destination{Host, Port, IP netip.Addr}`, the zero `netip.Addr` until resolved       |
| `std::net::IpAddr` & a hand rolled CIDR type           | `net/netip`'s `Addr` & `Prefix`. Addresses with a zone (`fe80::1%eth0`) are rejected |
| `OidcCredential` enum tagged by `provider`             | `OIDCCredential` struct of one pointer per provider, `Provider()` names the set one  |
| `SecretSource::Value(String)` / `::Oidc(..)`           | `SecretSource{Value string, OIDC *OIDCCredential}`                                   |
| `#[serde(flatten)] source`                             | `Source SecretSource` tagged `json:",embed"`                                         |
| `CacheOptions::default()`                              | `DefaultCacheOptions()`                                                              |

## Testing

```sh
task test:unit
```
