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

nohup tint2 -c /defaults/tint2rc > /dev/null 2>&1 &
nohup manager > /dev/null 2>&1 &
nohup /usr/bin/chrome --app="http://127.0.0.1:10101/?__cm_local=${CM_LOCAL_TOKEN}" > /dev/null 2>&1 &
