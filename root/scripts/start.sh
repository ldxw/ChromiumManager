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

# Selkies 的 Xvfb 与本 autostart 并行启动，且客户端连上后会按
# SELKIES_MANUAL_WIDTH/HEIGHT 重建 Xvfb。chrome 若连到旧的 X server，会在重建时被
# 断开退出，表现为容器起来后只剩任务栏、没有管理窗口。dc66978 之前 manager 进程
# 会晚一步起窗口（那时 X 已就绪）掩盖了这个问题，改成只由本脚本起窗口后暴露出来。
# 这里等 X socket 就绪再启动，并常驻保活：窗口进程不在就重拉，覆盖 Xvfb 重建与
# 偶发启动失败，不依赖单一根因。
if [ -z "${DISPLAY:-}" ]; then
  export DISPLAY=:1
fi
x_num="${DISPLAY#:}"
x_num="${x_num%%.*}"
for i in $(seq 1 100); do
  [ -e "/tmp/.X11-unix/X${x_num}" ] && break
  sleep 0.1
done

launch_manager_window() {
  nohup /usr/bin/chrome \
    --ozone-platform=x11 \
    --disable-gpu \
    --disable-dev-shm-usage \
    --no-first-run \
    --no-default-browser-check \
    --window-size=1280,800 \
    --class=ChromiumManager \
    --app="http://127.0.0.1:10101/?__cm_local=${CM_LOCAL_TOKEN}" \
    >> /config/data/chrome.log 2>&1 &
}

# 先拉起一次窗口，之后交给独立后台子 shell 每 3s 保活：进程没了就重拉。
# 不依赖单一根因：Xvfb 重建把窗口断开、冷启动偶发失败、连到旧 X server 后退出，
# 都会被这个循环兜住。保活放后台子 shell，start.sh 本身立即返回，不阻塞 autostart。
launch_manager_window
nohup bash -c '
  while true; do
    sleep 3
    # 按进程名精确匹配 chrome（真实二进制 comm=chrome）；本保活进程 comm=bash，
    # 不会被误判。用 pgrep -f 匹配命令行会匹配到本脚本自身，导致永远不重拉。
    if ! pgrep -x chrome >/dev/null 2>&1; then
      printf "%s chrome 窗口进程不存在，重新拉起\n" "$(date "+%F %T")" >> /config/data/chrome.log
      nohup /usr/bin/chrome \
        --ozone-platform=x11 --disable-gpu --disable-dev-shm-usage \
        --no-first-run --no-default-browser-check --window-size=1280,800 \
        --class=ChromiumManager \
        --app="http://127.0.0.1:10101/?__cm_local=$1" \
        >> /config/data/chrome.log 2>&1 &
    fi
  done
' _ "$CM_LOCAL_TOKEN" >> /config/data/chrome.log 2>&1 &
disown 2>/dev/null || true
