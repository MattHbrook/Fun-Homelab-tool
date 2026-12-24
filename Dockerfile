# syntax=docker/dockerfile:1.7
#
# Tidepool: a ~20 MB distroless image (5 MB compressed) running as a non-root user.
# The Go build cross-compiles on the build machine's own architecture, so
# multi-arch builds (amd64 + arm64) need no slow emulation.

ARG GO_VERSION=1.26

# ---------- build ----------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/tidepool ./cmd/tidepool \
 && mkdir -p /out/data

# ---------- test (optional: docker build --target test .) ----------
FROM build AS test
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go test ./...

# ---------- runtime ----------
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Tidepool" \
      org.opencontainers.image.description="Your homelab as a living aquarium" \
      org.opencontainers.image.source="https://github.com/MattHbrook/Fun-Homelab-tool" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /out/tidepool /tidepool
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV TIDEPOOL_LISTEN=:8765 \
    TIDEPOOL_DATA_DIR=/data
EXPOSE 8765
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["/tidepool", "healthcheck"]
ENTRYPOINT ["/tidepool"]
