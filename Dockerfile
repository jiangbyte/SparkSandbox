# 基于 golang:latest 构建并打包 OJ/LLM 沙箱运行时
FROM golang:latest AS build
WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/light-sandbox .

FROM golang:latest
ENV DEBIAN_FRONTEND=noninteractive \
    GOPROXY=https://goproxy.cn,direct \
    LIGHT_SANDBOX_BIN=/usr/local/bin/light-sandbox

# OJ/LLM 常用语言工具链（与宿主机 SDK 解耦，系统路径只读即可）
RUN apt-get update && apt-get install -y --no-install-recommends \
        gcc g++ python3 python3-minimal \
        openjdk-21-jdk-headless \
        ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/light-sandbox /usr/local/bin/light-sandbox
COPY etc/sandbox.yaml /etc/light-sandbox/sandbox.yaml
COPY deploy/docker/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh \
    && mkdir -p /var/tmp/light-sandbox /var/tmp/light-sandbox.ws

WORKDIR /var/tmp/light-sandbox
EXPOSE 8888 8889
ENTRYPOINT ["/entrypoint.sh"]
CMD ["light-sandbox", "-f", "/etc/light-sandbox/sandbox.yaml"]
