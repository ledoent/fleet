# Fleet server with the ledo/patch module, built from source.
#
# Upstream builds its binary outside Docker and copies it into
# tools/fleet-docker/Dockerfile; this file does the whole build so the image
# provenance covers it. Base images are pinned by digest; bump tag and digest
# together.
#
#   docker buildx build -f ledo/build/Dockerfile \
#     --build-arg FLEET_VERSION=5.0.0-ledo.1 --build-arg FLEET_REVISION=$(git rev-parse HEAD) .

ARG FLEET_VERSION=dev
ARG FLEET_REVISION=unknown
ARG FLEET_BUILD_DATE=unknown

# Stage 1: frontend bundle.
FROM node:24-bookworm@sha256:33cf7f057918860b043c307751ef621d74ac96f875b79b6724dcebf2dfd0db6d AS frontend
WORKDIR /build
COPY package.json yarn.lock ./
RUN yarn install --frozen-lockfile --network-timeout 600000
COPY . .
RUN yarn generate:osquery-sql-parser \
 && NODE_OPTIONS=--openssl-legacy-provider NODE_ENV=production yarn run webpack

# Stage 2: static Go binary with the bundle embedded.
FROM golang:1.27.4-alpine3.23@sha256:146e3b9c7c1e2ec3d3f5348c8a686151a75e1976e50efac9fc022ebe446a9a82 AS backend
RUN apk add --no-cache build-base git
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY --from=frontend /build .
ARG FLEET_VERSION
ARG FLEET_REVISION
ARG FLEET_BUILD_DATE
RUN go run github.com/kevinburke/go-bindata/go-bindata -pkg=bindata -tags full \
      -o=server/bindata/generated.go \
      frontend/templates/ assets/... server/mail/templates \
 && CGO_ENABLED=1 go build -tags full,fts5,netgo -trimpath \
      -ldflags "-s -w -extldflags '-static' \
        -X github.com/fleetdm/fleet/v4/server/version.appName=fleet \
        -X github.com/fleetdm/fleet/v4/server/version.version=${FLEET_VERSION} \
        -X github.com/fleetdm/fleet/v4/server/version.branch=ledo-patch \
        -X github.com/fleetdm/fleet/v4/server/version.revision=${FLEET_REVISION} \
        -X github.com/fleetdm/fleet/v4/server/version.buildDate=${FLEET_BUILD_DATE}" \
      -o /fleet ./cmd/fleet \
 && /fleet version

# Stage 3: runtime. The binary is static; the packages only serve tini and
# the CA bundle. `apk upgrade` picks up fixes published after the digest.
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
ARG FLEET_VERSION
ARG FLEET_REVISION
ARG FLEET_BUILD_DATE
LABEL org.opencontainers.image.title="fleet" \
      org.opencontainers.image.version="${FLEET_VERSION}" \
      org.opencontainers.image.revision="${FLEET_REVISION}" \
      org.opencontainers.image.created="${FLEET_BUILD_DATE}" \
      org.opencontainers.image.licenses="MIT"
RUN apk --no-cache upgrade && apk --no-cache add ca-certificates tini \
 && addgroup -S -g 10001 fleet && adduser -S -u 10001 -G fleet fleet
# Numeric, so Kubernetes runAsNonRoot can verify it.
USER 10001:10001
COPY --from=backend /fleet /usr/bin/fleet
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["fleet", "serve"]
