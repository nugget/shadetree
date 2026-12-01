# Shadetree's release image: one static binary on distroless, running as a
# non-root user. The build stage runs on the build machine's platform and
# cross-compiles, so an amd64 image builds without emulation. Base images are
# pinned by digest, and the Go version matches go.mod.
#
# The build arguments stamp the build's identity into the binary (see
# internal/buildinfo) and into the image's OCI labels. `just image` and the
# release workflow set them all: BASE_NAME and BASE_DIGEST from the final
# FROM line below, and SOURCE_URL from wherever the source is hosted, so the
# image names no forge of its own. A plain docker build leaves them empty,
# and the binary then reports the version "dev".

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local
# The final image's /data, made here because that image has no shell.
RUN mkdir -p /out/rootfs/data && chmod 0750 /out/rootfs/data
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
# Declared here, after the steps that do not use them, because a build
# argument in scope reruns every later RUN when its value changes, and
# BUILD_DATE changes every build. No stamped value holds whitespace, so the
# -X fields go unquoted, where a quote in a value cannot end them early.
ARG VERSION=dev
ARG REVISION=
ARG BRANCH=
ARG BUILD_DATE=
ARG BUILD_USER=
RUN pkg=github.com/nugget/shadetree/internal/buildinfo && \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X $pkg.Version=$VERSION -X $pkg.Revision=$REVISION -X $pkg.Branch=$BRANCH \
        -X $pkg.BuildDate=$BUILD_DATE -X $pkg.BuildUser=$BUILD_USER" \
    -o /out/shadetree ./cmd/shadetree

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG VERSION=dev
ARG REVISION=
ARG BUILD_DATE=
ARG SOURCE_URL=
ARG BASE_NAME=
ARG BASE_DIGEST=
# The OCI image spec's predefined annotation keys, as labels. The source's
# address serves as the project's URL too, since its front page is the
# README.
LABEL org.opencontainers.image.title="Shadetree" \
      org.opencontainers.image.description="A self-hosted vehicle and fleet manager for a home garage or small shop" \
      org.opencontainers.image.url="$SOURCE_URL" \
      org.opencontainers.image.source="$SOURCE_URL" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$REVISION" \
      org.opencontainers.image.created="$BUILD_DATE" \
      org.opencontainers.image.base.name="$BASE_NAME" \
      org.opencontainers.image.base.digest="$BASE_DIGEST"
COPY --from=build /out/shadetree /shadetree
# The file store's mount point, owned by nonroot. An empty named volume
# mounted here takes this owner and mode when the first container is
# created with it.
COPY --from=build --chown=65532:65532 /out/rootfs/ /
USER nonroot:nonroot
ENTRYPOINT ["/shadetree"]
CMD ["serve"]
