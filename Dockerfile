# syntax=docker/dockerfile:1

# ─── Build: static, stripped Go binary ─────────────────────────────────────
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=0.0.0-dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/ipamd ./cmd/ipamd && \
    mkdir -p /out/licenses && cp LICENSE /out/licenses/ && \
    GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    scripts/third-party-licenses.sh ./cmd/ipamd >/out/licenses/THIRD_PARTY_LICENSES

# ─── Runtime: distroless, non-root, no shell ───────────────────────────────
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS runtime
ARG VERSION=0.0.0-dev
LABEL org.opencontainers.image.title="ipamd" \
      org.opencontainers.image.description="IP Address Management daemon" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.source="https://github.com/Nevana/cloudIPAM" \
      org.opencontainers.image.licenses="AGPL-3.0-only"

COPY --from=build --chown=65532:65532 --chmod=0555 /out/ipamd /ipamd
COPY --from=build /out/licenses /licenses
# Numeric, so Kubernetes runAsNonRoot can verify it.
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=3 CMD ["/ipamd", "healthcheck"]
ENTRYPOINT ["/ipamd"]
