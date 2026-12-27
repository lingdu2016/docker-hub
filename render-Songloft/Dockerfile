# syntax=docker/dockerfile:1
#
# Render 版镜像(Alpine)。版本全部来自 versions.env,由工作流用 --build-arg 传入。
# 本地构建:
#   docker build $(sed -e '/^#/d' -e '/^$/d' -e 's/^/--build-arg /' versions.env) -t render-stack .
#
# 仓库里文件名里的 "__"(双下划线)代表文件夹:launcher__main.go -> launcher/main.go,
# config__projects.json -> config/projects.json。下面的 restore 阶段负责还原。

ARG SLASH_IMAGE
# --- 项目 C(示例):如果项目 C 用官方镜像提供程序,在这里声明 ---
# ARG C_IMAGE

# ---- 取出 Slash 的程序(只取文件,不运行这个镜像)----
FROM ${SLASH_IMAGE} AS slash

# --- 项目 C(示例) ---
# FROM ${C_IMAGE} AS project-c

# ---- 还原文件名 ----
FROM alpine:3.22 AS restore
WORKDIR /in
COPY *__* ./
RUN set -eu; \
    mkdir -p /out/launcher /out/config; \
    for f in *__*; do \
      [ -e "$f" ] || continue; \
      dest="/out/$(printf '%s' "$f" | sed 's#__#/#g')"; \
      mkdir -p "$(dirname "$dest")"; \
      cp -r "$f" "$dest"; \
    done

# ---- 编译启动器 ----
FROM golang:1.25-alpine AS launcher
WORKDIR /src
COPY --from=restore /out/launcher/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/launcher .

# ---- 下载有发布包的程序 ----
FROM alpine:3.22 AS downloads
RUN apk add --no-cache curl
ARG SONGLOFT_VERSION
ARG LITESTREAM_VERSION
RUN set -eux; \
    : "${SONGLOFT_VERSION:?missing SONGLOFT_VERSION}"; \
    : "${LITESTREAM_VERSION:?missing LITESTREAM_VERSION}"; \
    mkdir -p /apps/songloft /apps/litestream; \
    curl -fSL -o /apps/songloft/songloft \
      "https://github.com/songloft-org/songloft/releases/download/${SONGLOFT_VERSION}/songloft-linux-amd64"; \
    curl -fSL "https://github.com/benbjohnson/litestream/releases/download/v${LITESTREAM_VERSION}/litestream-${LITESTREAM_VERSION}-linux-x86_64.tar.gz" \
      | tar xz -C /apps/litestream litestream; \
    chmod +x /apps/songloft/songloft /apps/litestream/litestream
# --- 项目 C(示例):有发布包的程序,在上面的 RUN 里加一条下载;也可以另起一个 RUN ---
# ARG C_VERSION
# RUN set -eux; : "${C_VERSION:?missing C_VERSION}"; \
#     mkdir -p /apps/project-c; \
#     curl -fSL -o /apps/project-c/project-c "https://github.com/某人/某项目/releases/download/${C_VERSION}/xxx-linux-amd64"; \
#     chmod +x /apps/project-c/project-c

# ---- 最终镜像 ----
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 app
COPY --from=downloads /apps /app/apps
COPY --from=slash /usr/local/slash/slash /app/apps/slash/slash
# --- 项目 C(示例):从官方镜像取出程序 ---
# COPY --from=project-c /镜像里的路径/project-c /app/apps/project-c/project-c
COPY --from=launcher /out/launcher /app/launcher/launcher
COPY --from=restore /out/config /app/config
# 构建时先检查配置:端口或路径重复、找不到程序,都会让构建失败,不会产出坏镜像
RUN mkdir -p /app/data && chown -R app:app /app/data && /app/launcher/launcher -check
USER app
WORKDIR /app
# Render 会自己设置 PORT;本地运行时默认 10000
ENV PORT=10000
EXPOSE 10000
ENTRYPOINT ["/app/launcher/launcher"]
