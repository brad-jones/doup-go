module github.com/brad-jones/doup-go/projects/doup_config/tests

go 1.27.5

require (
	github.com/Masterminds/semver/v3 v3.5.0
	github.com/brad-jones/doup-go/projects/doup_config v0.0.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/brad-jones/doup-go/projects/doup_proxy v0.0.0 // indirect
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/crypto v0.61.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace github.com/brad-jones/doup-go/projects/doup_config => ..

replace github.com/brad-jones/doup-go/projects/doup_proxy => ../../doup_proxy
