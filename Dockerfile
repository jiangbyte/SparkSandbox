# 基于 golang:latest 构建并打包沙箱运行时（仅 C / C++ / Go，默认国内源）
FROM golang:latest AS build
ARG GOPROXY=https://goproxy.cn,direct
WORKDIR /src
ENV GOPROXY=${GOPROXY}
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/light-sandbox .

FROM golang:latest
ARG GOPROXY=https://goproxy.cn,direct
ENV DEBIAN_FRONTEND=noninteractive \
    GOPROXY=${GOPROXY} \
    LIGHT_SANDBOX_BIN=/usr/local/bin/light-sandbox

# 优先阿里云 Debian 源；Go 已在基础镜像，再装 gcc/g++
RUN set -eux; \
    if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
      sed -i 's|deb.debian.org|mirrors.aliyun.com|g; s|security.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources; \
    fi; \
    if [ -f /etc/apt/sources.list ]; then \
      sed -i 's|deb.debian.org|mirrors.aliyun.com|g; s|security.debian.org|mirrors.aliyun.com|g' /etc/apt/sources.list; \
    fi; \
    apt-get update; \
    apt-get install -y --no-install-recommends gcc g++ ca-certificates; \
    rm -rf /var/lib/apt/lists/*

COPY --from=build /out/light-sandbox /usr/local/bin/light-sandbox
COPY etc/sandbox.yaml /etc/light-sandbox/sandbox.yaml
COPY deploy/docker/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh \
    && mkdir -p /var/tmp/light-sandbox /var/tmp/light-sandbox.ws

WORKDIR /var/tmp/light-sandbox
EXPOSE 8888 8889
ENTRYPOINT ["/entrypoint.sh"]
CMD ["light-sandbox", "-f", "/etc/light-sandbox/sandbox.yaml"]
