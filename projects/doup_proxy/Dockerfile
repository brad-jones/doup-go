# The image of doup_proxy, the sidecar run beside every container a plugin runs, see ./README.md.
#
# There's no build stage: Go cross-compiles static (CGO_ENABLED=0) binaries for both architectures on any host, so the
# build context is `dist/doup_proxy` once `task build:proxy` has put them in `<arch>/doup_proxy`. See
# `task build:proxy:image`, or by hand:
#
#   docker build -f projects/doup_proxy/Dockerfile dist/doup_proxy
#
# `docker buildx build --platform linux/amd64,linux/arm64 ...` builds the multi-arch image.

FROM scratch
ARG TARGETARCH
COPY --chmod=0755 ${TARGETARCH}/doup_proxy /doup_proxy
USER 65534:65534
EXPOSE 3128
ENTRYPOINT ["/doup_proxy"]
