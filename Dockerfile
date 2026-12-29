# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM ghcr.io/voidzero-dev/vite-plus:1.10.0 AS web
WORKDIR /app
COPY --chown=vp:vp package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY --chown=vp:vp apps/web/package.json apps/web/
RUN vp install --frozen-lockfile
COPY --chown=vp:vp . .
RUN vp run web#build

FROM --platform=$BUILDPLATFORM golang:1.27.5 AS server
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -X main.version=$VERSION" -o /stoa ./cmd/stoa \
  && mkdir /data

FROM scratch
COPY LICENSE THIRD_PARTY_NOTICES.txt /
COPY --from=server /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=server /stoa /stoa
COPY --from=web /app/apps/web/dist /web
COPY --from=server --chown=65532:65532 /data /data
USER 65532:65532
VOLUME /data
EXPOSE 8080/tcp 7881/tcp 7881/udp
# Flags given to `docker run` come after these, and a repeated flag takes the last value.
ENTRYPOINT ["/stoa", "-http", "0.0.0.0:8080", "-static", "/web", "-data", "/data"]
