FROM node:24-alpine AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-build /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hub ./cmd/hub

FROM alpine:3.21
# 创建服务用户并预备持久化目录。
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 hub \
    && adduser -S -D -H -u 10001 -G hub hub \
    && mkdir -p /data \
    && chown hub:hub /data
COPY --from=go-build /out/hub /usr/local/bin/hub
ENV HUB_DATA_DIR=/data
VOLUME ["/data"]
USER hub:hub
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/hub", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/hub"]
