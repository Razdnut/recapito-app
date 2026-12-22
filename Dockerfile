# syntax=docker/dockerfile:1
#
# One image with the Go server and the admin web app embedded in it.
# The build stages run on the builder's own architecture and cross-compile, so
# the linux/arm64 image is built without CPU emulation; the final stage has no
# RUN step for the same reason.

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web /src/web/dist/ internal/webui/dist/
# The SQLite driver is pure Go, so CGO stays off and the binary is static.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X recapito/server/internal/app.Version=$VERSION" \
    -o /out/recapito ./cmd/recapito \
 && mkdir /out/data

FROM alpine:3.24
ARG VERSION=dev
LABEL org.opencontainers.image.title="Recapito" \
      org.opencontainers.image.description="Self-hosted notification server for ntfy, Gotify, Discord-format and Slack-format senders" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later"
# The base image lags the package repository, so fixed busybox and openssl issues are still in it.
# This is the only step that runs in the target platform, so a non-native build needs emulation.
RUN apk upgrade --no-cache
# Numeric user: no passwd entry is needed, so none is created.
COPY --from=server /out/recapito /usr/local/bin/recapito
COPY --from=server --chown=10001:10001 /out/data /data
COPY LICENSE THIRD-PARTY-NOTICES /usr/share/licenses/recapito/
USER 10001:10001
ENV RECAPITO_DB=/data/recapito.db \
    RECAPITO_ADDR=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["recapito", "healthcheck"]
ENTRYPOINT ["recapito"]
CMD ["serve"]
