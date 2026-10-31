FROM golang:1.25-alpine AS builder

RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories
ENV GOPROXY=https://goproxy.cn,direct

WORKDIR /app

RUN apk add --no-cache gcc musl-dev

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download

COPY main.go ./
COPY app ./app
COPY web ./web
ARG FLOWPAN_VERSION=core-dev
ARG FLOWPAN_COMMIT=
ARG FLOWPAN_BUILD_TIME=
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build \
    -ldflags "-s -w -X flowpan/app/version.Version=${FLOWPAN_VERSION} -X flowpan/app/version.Commit=${FLOWPAN_COMMIT} -X flowpan/app/version.BuildTime=${FLOWPAN_BUILD_TIME}" \
    -o /out/flowpan .

FROM alpine:latest

RUN sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories

RUN apk add --no-cache ca-certificates fuse3 ffmpeg

ENV FLOWPAN_ROOT=/app
ENV FLOWPAN_HOME=/config
WORKDIR /app

COPY --from=builder /out/flowpan /usr/local/lib/flowpan/flowpan-image
COPY --from=builder /out/flowpan /usr/local/bin/flowpan
COPY web /app/web
COPY plugins /app/plugins
COPY scripts/flowpan-entrypoint.sh /usr/local/bin/flowpan-entrypoint

RUN chmod +x /usr/local/bin/flowpan-entrypoint /usr/local/lib/flowpan/flowpan-image /usr/local/bin/flowpan

RUN mkdir -p /config /logs /media

VOLUME ["/config", "/logs", "/media"]

EXPOSE 8080 8081 8082

ENTRYPOINT ["flowpan-entrypoint"]
CMD ["serve"]
