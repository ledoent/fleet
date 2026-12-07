# Multi-stage Dockerfile for Fleet (Ledo build)
# Builds from source with frontend assets embedded.

ARG FLEET_VERSION=dev
ARG FLEET_REVISION=unknown
ARG FLEET_BUILD_DATE=unknown

# Stage 1: Build frontend assets
# Pinned by digest — bump together with the tag when refreshing base images.
# The frontend bundle is platform-independent, so build it natively: on an
# amd64 runner this is a no-op, and a cross-build (e.g. arm64 laptop with
# Rosetta) no longer runs esbuild under emulation, where its Go runtime crashes.
FROM --platform=$BUILDPLATFORM node:24-bookworm@sha256:33cf7f057918860b043c307751ef621d74ac96f875b79b6724dcebf2dfd0db6d AS frontend
WORKDIR /build
COPY package.json yarn.lock ./
RUN yarn install --frozen-lockfile --network-timeout 600000
COPY . .
RUN NODE_OPTIONS=--openssl-legacy-provider NODE_ENV=production yarn run webpack --progress

# Stage 2: Build Go binary
FROM golang:1.26-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 AS backend
RUN apt-get update && apt-get install -y --no-install-recommends gcc
WORKDIR /build
ARG FLEET_VERSION
ARG FLEET_REVISION
ARG FLEET_BUILD_DATE
COPY --from=frontend /build .
RUN go run github.com/kevinburke/go-bindata/go-bindata -pkg=bindata -tags full \
    -o=server/bindata/generated.go \
    frontend/templates/ assets/... server/mail/templates
RUN CGO_ENABLED=1 go build -tags full,fts5,netgo -trimpath \
    -ldflags "-extldflags '-static' \
    -X github.com/fleetdm/fleet/v4/server/version.appName=fleet \
    -X github.com/fleetdm/fleet/v4/server/version.version=${FLEET_VERSION}-ledo \
    -X github.com/fleetdm/fleet/v4/server/version.branch=aggregated \
    -X github.com/fleetdm/fleet/v4/server/version.revision=${FLEET_REVISION} \
    -X github.com/fleetdm/fleet/v4/server/version.buildDate=${FLEET_BUILD_DATE}" \
    -o fleet ./cmd/fleet

# Stage 3: Runtime image
# The fleet binary is static, so the runtime packages only serve tini, the CA
# bundle and busybox; `apk upgrade` picks up security fixes published after the
# base digest was cut, so a rebuild alone clears OS CVEs between digest bumps.
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
# Declared here so a new build date misses the layer cache (cache-from type=gha)
# and the upgrade below really re-runs, instead of replaying a stale layer.
ARG FLEET_BUILD_DATE
RUN apk --no-cache upgrade && apk --no-cache add ca-certificates tini
RUN addgroup -S fleet && adduser -S fleet -G fleet
USER fleet
COPY --from=backend /build/fleet /usr/bin/fleet
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["fleet", "serve"]
