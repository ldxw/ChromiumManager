#!/bin/bash

# 容器内一次性本地令牌：桌面内嵌浏览器用它向 manager 换取 HttpOnly cookie，
# 免去在桌面里再输一次与 nginx 相同的 Web 密码。公网穿透侧拿不到该令牌，
# 仍走 Basic Auth，两层防护职责不变。每次容器启动重新生成，进程退出即失效。
if command -v openssl >/dev/null 2>&1; then
  CM_LOCAL_TOKEN="$(openssl rand -hex 32)"
else
  CM_LOCAL_TOKEN="$(tr -d '-' </proc/sys/kernel/random/uuid)"
fi
export CM_LOCAL_TOKEN

# manager 把启动日志写到 /config/data，锁冲突或数据库初始化失败时在这里能查到，
# 不再被 /dev/null 吞掉；重定向发生前先保证目录存在。
mkdir -p /config/data
nohup tint2 -c /defaults/tint2rc > /dev/null 2>&1 &
nohup manager > /config/data/manager.log 2>&1 &

# 等 10101 真正开始服务再开浏览器窗口。chrome 抢在 manager 监听前打开会拿到
# connection refused 错误页，表现为整屏 \ooo 八进制乱码。/healthz 在应用层鉴权
# 白名单里，无需令牌；最多等 10s，超时也照常打开（manager 可能只是起得慢）。
for i in $(seq 1 50); do
  curl -sf -o /dev/null "http://127.0.0.1:10101/healthz" 2>/dev/null && break
  sleep 0.2
done

# Selkies 靠 X11 抓屏推流。ungoogled-chromium 在容器里若走 GPU 合成或选错 ozone
# 后端，--app 窗口框架在、内容整片纯黑。manager 自己起窗口时（startManagerUI）在
# DISPLAY 非空时会带 --ozone-platform=x11，这里补上同一套渲染参数：强制 X11 后端 +
# 软件渲染 + 关闭共享内存，保证窗口内容能被 X11 捕获。参数经 /usr/bin/chrome 透传。
nohup /usr/bin/chrome \
  --ozone-platform=x11 \
  --disable-gpu \
  --disable-dev-shm-usage \
  --no-first-run \
  --no-default-browser-check \
  --window-size=1280,800 \
  --class=ChromiumManager \
  --app="http://127.0.0.1:10101/?__cm_local=${CM_LOCAL_TOKEN}" > /dev/null 2>&1 &
