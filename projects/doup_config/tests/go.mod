module github.com/brad-jones/doup-go/projects/doup_config/tests

go 1.27.5

require (
	github.com/Masterminds/semver/v3 v3.5.0
	github.com/brad-jones/doup-go/projects/doup_config v0.0.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/aws/aws-sdk-go-v2 v1.49.1 // indirect
	github.com/aws/smithy-go v1.29.0 // indirect
	github.com/brad-jones/doup-go/projects/doup_proxy v0.0.0 // indirect
	github.com/elazarl/goproxy v1.9.5 // indirect
	github.com/hashicorp/golang-lru/v2 v2.0.7 // indirect
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	github.com/pquerna/cachecontrol v0.2.0 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/crypto/x509roots/fallback v0.0.0-20261209163907-f33c338f61b1 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/brad-jones/doup-go/projects/doup_config => ..

replace github.com/brad-jones/doup-go/projects/doup_proxy => ../../doup_proxy
