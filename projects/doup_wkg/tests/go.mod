module github.com/brad-jones/doup-go/projects/doup_wkg/tests

go 1.27.5

require (
	github.com/Masterminds/semver/v3 v3.5.0
	github.com/brad-jones/doup-go/projects/doup_wkg v0.0.0
	github.com/google/go-containerregistry v0.22.1
	github.com/opencontainers/go-digest v1.0.0
	github.com/opencontainers/image-spec v1.1.1
	github.com/stretchr/testify v1.12.1
	oras.land/oras-go/v2 v2.7.1
)

require (
	github.com/distribution/reference v0.6.0 // indirect
	github.com/docker/go-sdk/config v0.1.0-alpha014 // indirect
	github.com/moby/moby/api v1.55.0 // indirect
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/sync v0.25.0 // indirect
)

replace github.com/brad-jones/doup-go/projects/doup_wkg => ..
