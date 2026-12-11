package src

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"

	dockerconfig "github.com/docker/go-sdk/config"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// credentials is how an OCI registry is logged in to, the way wasm-pkg-client does it, first match winning:
//
//  1. `WKG_REGISTRY_<REGISTRY>_AUTH_BEARER` (see bearerEnvVar), a bearer token.
//  2. The registry's `auth` in the wkg config.
//  3. Docker's config: `credHelpers`, `credsStore` & `auths`, by registry & then `https://<registry>`.
//  4. Anonymous.
//
// Docker's credentials are looked up once, on the registry's first challenge. Other hosts (eg: the CDN ghcr.io
// redirects blobs to) get no credentials.
func credentials(registry string, config ociConfig, logger *slog.Logger) auth.CredentialFunc {
	lookup := sync.OnceValue(func() auth.Credential {
		if token := os.Getenv(bearerEnvVar(registry)); token != "" {
			return auth.Credential{AccessToken: token}
		}
		if config.hasAuth {
			return auth.Credential{Username: config.username, Password: config.password}
		}
		return dockerCredentials(registry, logger)
	})
	return func(_ context.Context, hostport string) (auth.Credential, error) {
		if hostport != registry && (registry != "docker.io" || hostport != "registry-1.docker.io") {
			return auth.EmptyCredential, nil
		}
		return lookup(), nil
	}
}

// bearerEnvVar is eg: `WKG_REGISTRY_GHCR_IO_AUTH_BEARER`, anything but ASCII letters & digits becoming `_`.
func bearerEnvVar(registry string) string {
	sanitized := strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z':
			return c - 'a' + 'A'
		case (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'):
			return c
		default:
			return '_'
		}
	}, registry)
	return "WKG_REGISTRY_" + sanitized + "_AUTH_BEARER"
}

// dockerCredentials is docker's credentials for registry, as the docker CLI would find them. Anonymous when it has
// none, or they can't be read (which is logged).
func dockerCredentials(registry string, logger *slog.Logger) auth.Credential {
	config, err := dockerconfig.Load()
	if errors.Is(err, dockerconfig.ErrConfigFileNotFound) {
		config, err = dockerconfig.Config{}, nil
	}
	if err != nil {
		logger.Warn("failed to read the docker config, using no credentials", "registry", registry, "error", err)
		return auth.EmptyCredential
	}
	for _, server := range []string{registry, "https://" + registry} {
		found, err := config.AuthConfigForHostname(server)
		if err != nil {
			logger.Debug("failed to look up docker's credentials", "registry", server, "error", err)
			continue
		}
		switch {
		case found.IdentityToken != "":
			return auth.Credential{RefreshToken: found.IdentityToken}
		case found.RegistryToken != "":
			return auth.Credential{AccessToken: found.RegistryToken}
		case found.Username == "" && found.Password != "":
			// A credential helper's identity token.
			return auth.Credential{RefreshToken: found.Password}
		case found.Username != "" || found.Password != "":
			return auth.Credential{Username: found.Username, Password: found.Password}
		}
	}
	return auth.EmptyCredential
}
