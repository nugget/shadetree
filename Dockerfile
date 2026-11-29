# Shadetree's release image: one static binary on distroless, running as a
# non-root user. The build stage runs on the build machine's platform and
# cross-compiles, so an amd64 image builds without emulation. Base images are
# pinned by digest, and the Go version matches go.mod.

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG REVISION=
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X main.version=$VERSION -X main.revision=$REVISION" \
    -o /out/shadetree ./cmd/shadetree

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.source="https://github.com/nugget/shadetree" \
      org.opencontainers.image.description="A self-hosted vehicle and fleet manager for a home garage or small shop" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/shadetree /shadetree
USER nonroot:nonroot
ENTRYPOINT ["/shadetree"]
CMD ["serve"]
