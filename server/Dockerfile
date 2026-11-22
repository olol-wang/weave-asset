# 多阶段构建：Go 编译 → 极简运行镜像。
#
# ⚠️ CGO_ENABLED=0 ⇒ 静态二进制 ⇒ 运行镜像里只需要它自己。
# 构建上下文是 **`server/` 目录**（go.mod 在那里）：
#   docker build -f server/Dockerfile -t weave-asset:0.3.0 server/
#
# 低配构建机（2 核 2G）想省掉 Go 工具链 ⇒ 用 `Dockerfile.prebuilt`。

# ⚠️ 基础镜像的 **patch 版本写死**，不用浮动的 `golang:1.27`：
#   · 浮动 tag 会在下次重建时悄悄换工具链 ⇒ 构建不可复现，也可能把刚修掉的 CVE 带回来；
#   · 1.27.4 起才修掉 GO-2026-6859（net/http 的 MaxBytesReader 竞态可致 panic），
#     而本服务的上传 / PATCH / 建文件夹三个 handler 都用 MaxBytesReader。
#   `node scripts/check-supply-chain.mjs` 断言这里的 patch ≥ 安全下限（与 go.mod 的 toolchain 行同一口径）。
FROM golang:1.27.4-alpine AS build
WORKDIR /src
# ⚠️ 容器内直连 proxy.golang.org 常常不通 ⇒ 走国内代理（可用 --build-arg 覆盖）。
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
      -o /out/weave-asset ./cmd/weave-asset

FROM alpine:3
# ⚠️ **不装任何 apk 包** —— 服务只处理本地文件、全用 UTC ⇒ 用不到 ca-certificates / tzdata。
#    好处：运行时镜像的构建**零网络依赖**（Alpine CDN 在国内经常拉不动）。
RUN adduser -D -u 10001 -h /app weave \
 && mkdir -p /data/media \
 && chown -R weave:weave /data
WORKDIR /app
COPY --from=build /out/weave-asset /app/weave-asset
RUN chmod 0755 /app/weave-asset
USER weave
ENV WEAVE_ASSET_MEDIA_ROOT=/data/media \
    WEAVE_ASSET_DB=/data/assets.db \
    WEAVE_ASSET_LISTEN=:8080 \
    WEAVE_ASSET_PUBLIC_PREFIX=/media/ \
    WEAVE_ASSET_DERIVATIVES=async
EXPOSE 8080
ENTRYPOINT ["/app/weave-asset"]
CMD ["serve"]
