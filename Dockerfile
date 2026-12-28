FROM --platform=$BUILDPLATFORM node:24-alpine AS ui-builder
WORKDIR /src/web
RUN npm install -g pnpm@12
COPY web/package.json web/pnpm-lock.yaml* web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS go-builder
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=1.0.0-rc.4
ARG COMMIT=
ARG BUILD_AT=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X github.com/matthewgaksch/outpost/internal/config.Version=${VERSION} -X github.com/matthewgaksch/outpost/internal/config.Commit=${COMMIT} -X github.com/matthewgaksch/outpost/internal/config.BuildAt=${BUILD_AT}" -o /out/outpost ./cmd/outpost

FROM alpine:3.25
LABEL org.opencontainers.image.licenses="Apache-2.0"
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=go-builder /out/outpost /usr/local/bin/outpost
COPY LICENSE NOTICE /usr/share/doc/outpost/
ENV OUTPOST_LISTEN=:8080 \
    OUTPOST_DATA_DIR=/data \
    OUTPOST_SFTP_LISTEN=:2022
VOLUME ["/data"]
EXPOSE 8080 2022
ENTRYPOINT ["/usr/local/bin/outpost"]
