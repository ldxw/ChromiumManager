#!/bin/bash

# 容器内一次性本地令牌：manager 的桌面内嵌浏览器用它向自身换取 HttpOnly cookie，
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

# 管理窗口由 manager 进程在 initDB/startServer 完成后通过 startManagerUI() 拉起：
# 它带 --class=ChromiumManager、独立 profile、并在 Xvfb 稳定后才启动，Selkies 按此
# class 抓窗口。dc66978 曾让 start.sh 自己抢跑起裸 chrome（无 class、默认 profile、
# 早于 Xvfb 就绪），是容器界面全黑的根因，已回退。这里只负责生成令牌并起服务。
nohup manager >> /config/data/manager.log 2>&1 &
