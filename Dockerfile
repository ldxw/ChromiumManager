# 前端只产出架构无关的静态资源，固定在宿主架构原生构建：arm64 若在 QEMU 下跑
# pnpm install，其 native 依赖会触发 SIGILL（qemu: uncaught target signal 4）。
FROM --platform=$BUILDPLATFORM docker.io/library/node:22-alpine AS nodebuilder
WORKDIR /build
RUN npm i -g pnpm@latest-10
COPY src/web/package.json src/web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY src/web/ .
RUN pnpm build

FROM docker.io/library/golang:1.26-alpine AS builder
WORKDIR /build
COPY src/ .
COPY --from=nodebuilder /build/dist web/dist
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o manager .

# 上游包按 x86_64 / arm64 命名，与 Docker 的 TARGETARCH 不同。
# 解包与目标架构无关，放在构建平台执行，避免 QEMU 下跑 apk/tar
FROM --platform=$BUILDPLATFORM alpine:3.20 AS chromium
ARG TARGETARCH
RUN apk add --no-cache xz
COPY ungoogled-chromium-*_linux.tar.xz /tmp/
RUN set -eu; \
  case "${TARGETARCH}" in \
    amd64) chromium_arch=x86_64 ;; \
    arm64) chromium_arch=arm64 ;; \
    *) echo "不支持的目标架构：${TARGETARCH}" >&2; exit 1 ;; \
  esac; \
  set -- /tmp/ungoogled-chromium-*-"${chromium_arch}"_linux.tar.xz; \
  if [ "$#" -ne 1 ] || [ ! -f "$1" ]; then \
    if [ "$#" -eq 1 ] && [ ! -f "$1" ]; then \
      echo "构建上下文里没有 ${chromium_arch} 对应的上游包（期望匹配：$1）" >&2; \
    else \
      echo "构建上下文里 ${chromium_arch} 上游包不唯一，匹配到 $# 个：$*" >&2; \
    fi; \
    ls -l /tmp >&2; \
    exit 1; \
  fi; \
  mkdir -p /opt/chromium; \
  xz -t "$1"; \
  xz -dc "$1" | tar -xf - --strip-components=1 -C /opt/chromium; \
  [ -x /opt/chromium/chrome ] || { echo "解包后 /opt/chromium/chrome 不存在或不可执行" >&2; ls -l /opt/chromium >&2; exit 1; }; \
  base="$(basename "$1" .tar.xz)"; \
  ver="$(printf '%s' "$base" | sed -E 's/^ungoogled-chromium-([0-9][0-9.]*).*/\1/')"; \
  [ -n "$ver" ] && [ "$ver" != "$base" ] || { echo "无法从包名 $1 提取 Chromium 版本" >&2; exit 1; }; \
  printf '%s' "$ver" > /opt/chromium/.version

FROM ghcr.io/linuxserver/baseimage-selkies:ubuntunoble

ENV TITLE=ChromiumManager
ENV DATA_DIR=/config/data
ENV PIXELFLUX_WAYLAND=false
# MCP key 在后台「Key 管理」页添加，AES-GCM 加密入库（DATA_DIR 下的 data.db）。
# 加密主密钥首次在后台「主密钥」页一键生成，落盘到 DATA_DIR/mcp-enc.key 随 /config
# 卷持久化，之后启动自动读取，无需在此配置任何环境变量。旧版 MCP_KEY_ENC_KEY /
# 密钥文件变量仍受支持（兼容已有部署，且优先于默认文件）。MCP_HTTP_ADDR 默认
# 0.0.0.0:10102，设为 off 关闭；MCP_TOKEN 仍受支持（单 token 鉴权，不依赖主密钥）。
# 默认不注册删除类 MCP 工具；设为 1 才注册。
ENV MCP_ENABLE_DESTRUCTIVE=0
# Chromium 沙箱：auto 按容器 seccomp 状态判断，1 强制启用，0 强制关闭。
# 真正启用还需要 --security-opt seccomp=unconfined，见 README。
ENV CHROME_SANDBOX=auto
# 关掉 openbox 的窗口边框与标题栏（基础镜像 init-selkies-config 会据此往
# /etc/xdg/openbox/rc.xml 的通配规则写入 <decor>no</decor>），界面看起来就是一个
# 独立应用而不是桌面里的小窗口。注意基础镜像判据是「变量已定义」，传空值也生效。
ENV NO_DECOR=1
# 远程桌面的固定分辨率。不设时按「客户端 CSS 尺寸 × devicePixelRatio」算流分辨率，手机
# DPR 常为 3~4，竖屏可达 2940x4881（约 1400 万像素）：客户端解不动、带宽白涨，而且窗口
# 尺寸一变就整条管道重配置。锁定后尺寸与设备无关，客户端只做等比缩放。
# 两个值要一起改，只设一个时另一个会被补成 1024/768。
ENV SELKIES_MANUAL_WIDTH=1920
ENV SELKIES_MANUAL_HEIGHT=1080

RUN \
  echo "**** install packages ****" && \
  apt-get update && \
  apt-get install -y --no-install-recommends libgtk-3-0 libnss3 libasound2t64 tint2 desktop-file-utils fonts-noto-cjk-extra && \
  fc-cache -fv && \
  echo "**** cleanup ****" && \
  apt-get clean && \
  rm -rf \
    /config/.cache \
    /var/lib/apt/lists/* \
    /var/tmp/*

COPY --from=chromium /opt/chromium /opt/chromium

COPY --from=builder /build/manager /usr/bin/manager

# MCP 只监听容器内 127.0.0.1:10101，nginx 的两个 server 块（3000 http / 3001 https）
# 都加一条 /mcp 反代，容器外才能通过映射端口访问。init-nginx 启动时会用
# /defaults/default.conf 覆盖 /etc/nginx/sites-available/default 并做占位符替换，
# 所以改模板即可。插在每处 error_page 之后，即各 server 块的末尾。
#
# auth_basic off 是必须的：Basic 和 MCP 的 Bearer 都占用 Authorization 头，一个请求
# 只能带一个，两者同时开启会导致任何请求都过不了其中一层。/mcp 因此只保留 Bearer
# 鉴权（配了后台 key 或 MCP_TOKEN 才校验），Web 界面仍走 Basic Auth。
# /chrome-mcp 也走同一条反代：它是给手机侧自动化模块取走的浏览器伪装脚本
# （见下方 shim 说明与 README「给外部自动化模块提供浏览器路径」）。同样关掉
# Basic Auth —— 该文件不含密钥，而取它的往往是不会带 Basic 凭据的自动化模块；
# 真正的访问控制在网络层（是否把 3001 暴露到公网）。
#
# /cdp/ 是 DevTools 反向代理：Chromium 只把调试端口绑在 127.0.0.1 上（实测
# --remote-debugging-address 在 156 上无效），容器外只能经由这里连。必须带
# websocket upgrade 的三个头，否则 /json/version 能通而 CDP 会话建不起来。
# 超时按 ws 长连接放宽；token 走 query，因为 CDP 的 ws 连接加不了请求头。
RUN printf '%s\n' \
    '  location /mcp {' \
    '    auth_basic off;' \
    '    proxy_set_header        Host $host;' \
    '    proxy_set_header        X-Real-IP $remote_addr;' \
    '    proxy_set_header        X-Forwarded-For $proxy_add_x_forwarded_for;' \
    '    proxy_set_header        X-Forwarded-Proto $scheme;' \
    '    proxy_http_version      1.1;' \
    '    proxy_read_timeout      300s;' \
    '    proxy_buffering         off;' \
    '    client_max_body_size    8m;' \
    '    proxy_pass              http://127.0.0.1:10101;' \
    '  }' \
    '  location ^~ /chrome-mcp {' \
    '    auth_basic off;' \
    '    proxy_set_header        Host $host;' \
    '    proxy_set_header        X-Real-IP $remote_addr;' \
    '    proxy_set_header        X-Forwarded-For $proxy_add_x_forwarded_for;' \
    '    proxy_http_version      1.1;' \
    '    proxy_pass              http://127.0.0.1:10101;' \
    '  }' \
    '  location /cdp {' \
    '    auth_basic off;' \
    '    proxy_set_header        Host $host;' \
    '    proxy_set_header        X-Real-IP $remote_addr;' \
    '    proxy_set_header        X-Forwarded-For $proxy_add_x_forwarded_for;' \
    '    proxy_set_header        X-Forwarded-Host $host:$server_port;' \
    '    proxy_set_header        X-Forwarded-Proto $scheme;' \
    '    proxy_set_header        Upgrade $http_upgrade;' \
    '    proxy_set_header        Connection "upgrade";' \
    '    proxy_http_version      1.1;' \
    '    proxy_read_timeout      3600s;' \
    '    proxy_send_timeout      3600s;' \
    '    proxy_buffering         off;' \
    '    proxy_pass              http://127.0.0.1:10101;' \
    '  }' > /tmp/mcp-location.conf && \
  sed -i '/error_page 500 502 503 504/r /tmp/mcp-location.conf' /defaults/default.conf && \
  rm -f /tmp/mcp-location.conf && \
  test "$(grep -c 'location /mcp' /defaults/default.conf)" -eq 2 && \
  test "$(grep -c 'location ^~ /chrome-mcp' /defaults/default.conf)" -eq 2 && \
  test "$(grep -c 'location /cdp' /defaults/default.conf)" -eq 2 && \
  test "$(grep -c 'auth_basic off;' /defaults/default.conf)" -eq 6

# 修补基础镜像里打包的 Selkies 前端。脚本说明见 scripts/patch-selkies.py 文件头：
# 改的必须是 selkies-dashboard（init-nginx 启动时用 `cp -a` 重建 web），bundle 文件名带
# 内容哈希，所以按内容锚点打补丁；每处锚点都断言出现次数，上游改写法时构建直接失败。
COPY scripts/patch-selkies.py /tmp/patch-selkies.py
RUN python3 /tmp/patch-selkies.py && rm -f /tmp/patch-selkies.py

COPY /root /

# 浏览器伪装脚本：外部自动化模块（如手机上的刷抖音模块）只接受一个本地浏览器
# 可执行文件路径，而浏览器在容器里。该脚本被当作那个路径调用时不启动浏览器，只把
# 已运行实例的 DevTools websocket 地址按 Chrome 的格式打到 stderr，调用方据此连上
# 容器内的实例。同时经 GET /chrome-mcp 原样下载（见 src/shim.go 与 README）。
RUN chmod 0755 /usr/local/bin/chrome-mcp && test -x /usr/local/bin/chrome-mcp
# 把伪装脚本里写死的 --version 回退值替换为本次镜像里 Chromium 的真实版本。
# 脚本运行在调用方机器上，那边没有容器里的二进制，只能构建时写进去；版本从解包阶段
# 落下的 /opt/chromium/.version 读（从包名取，避免 QEMU 下执行 arm64 二进制）。
# 这一行不是 buildShimScript 的锚点（锚点只有 CDP_HTTP / CDP_TOKEN），改它不影响下发。
RUN set -eu; \
  ver="$(cat /opt/chromium/.version)"; \
  [ -n "$ver" ] || { echo "镜像里没有 Chromium 版本信息" >&2; exit 1; }; \
  sed -i "s/MCP_CDP_VERSION:-156\.0\.8078\.79/MCP_CDP_VERSION:-${ver}/g" /usr/local/bin/chrome-mcp; \
  sed -i "s/默认 156\.0\.8078\.79/默认 ${ver}/g" /usr/local/bin/chrome-mcp; \
  grep -q "MCP_CDP_VERSION:-${ver}" /usr/local/bin/chrome-mcp

EXPOSE 3000
# 外部 MCP 直连端口（MCP_HTTP_ADDR 默认 0.0.0.0:10102）
EXPOSE 10102

VOLUME /config
