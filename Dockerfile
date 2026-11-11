# Shadetree's release image: one static binary on distroless, running as a
# non-root user. The build stage runs on the build machine's platform and
# cross-compiles, so an amd64 image builds without emulation.

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:0a5f7fe796599ff487605987432e7619ae45beeb2fba4c2ce0b907879932aebf AS build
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

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
LABEL org.opencontainers.image.source="https://github.com/nugget/shadetree" \
      org.opencontainers.image.description="A self-hosted vehicle and fleet manager for a home garage or small shop" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/shadetree /shadetree
USER nonroot:nonroot
ENTRYPOINT ["/shadetree"]
CMD ["serve"]
