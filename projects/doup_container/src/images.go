package src

import (
	"context"
	"errors"

	dockerconfig "github.com/docker/go-sdk/config"
	"github.com/moby/moby/client"
)

// ensureImage pulls image unless the daemon already has it. Concurrent pulls of the same image are shared, & carry on
// (until the Engine is closed) when a caller gives up waiting.
func (e *Engine) ensureImage(ctx context.Context, image string) error {
	if _, err := e.client.ImageInspect(ctx, image); err == nil {
		return nil
	} else if !isNotFound(err) {
		return &ImagePullError{Image: image, Err: err}
	}
	pulled := e.pulls.DoChan(image, func() (any, error) {
		return nil, e.pull(e.ctx, image)
	})
	select {
	case result := <-pulled:
		return result.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Engine) pull(ctx context.Context, image string) error {
	response, err := e.client.ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: e.registryAuth(image)})
	if err != nil {
		return &ImagePullError{Image: image, Err: err}
	}
	defer func() { _ = response.Close() }()
	if err := response.Wait(ctx); err != nil {
		return &ImagePullError{Image: image, Err: err}
	}
	return nil
}

// registryAuth is the encoded credentials for image's registry, as the docker CLI would use them
// (`$DOCKER_CONFIG/config.json`: `auths`, `credsStore` & `credHelpers`), empty to pull anonymously.
func (e *Engine) registryAuth(image string) string {
	config, err := dockerconfig.Load()
	if errors.Is(err, dockerconfig.ErrConfigFileNotFound) {
		config, err = dockerconfig.Config{}, nil
	}
	if err != nil {
		e.logger.Warn("failed to read the docker config, pulling anonymously", "image", image, "error", err)
		return ""
	}
	registry, auth, err := config.AuthConfigForImage(image)
	if err != nil {
		if !errors.Is(err, dockerconfig.ErrCredentialsNotFound) {
			e.logger.Warn("failed to get registry credentials, pulling anonymously",
				"image", image, "registry", registry, "error", err)
		}
		return ""
	}
	if auth.Username == "" && auth.Password == "" && auth.Auth == "" && auth.IdentityToken == "" &&
		auth.RegistryToken == "" {
		return ""
	}
	encoded, err := dockerconfig.EncodeBase64(auth)
	if err != nil {
		e.logger.Warn("failed to encode registry credentials, pulling anonymously", "image", image, "error", err)
		return ""
	}
	return encoded
}
