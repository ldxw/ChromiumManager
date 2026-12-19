# Chromium Manager

### Chromium 浏览器环境管理系统

轻松管理多个独立浏览器环境，支持指纹伪装、代理配置、Cookie导入导出等。

[核心功能](#-核心功能) • [界面导览](#-界面导览) • [技术架构](#-技术架构) • [安装指南](#-安装指南) • [使用说明](#-使用说明)

---

## ✨ 核心功能

### 🖥️ 多配置管理
- **独立环境** — 每个配置完全隔离
- **分组管理** — 按业务场景自由分组
- **实例管理** — 启动/激活/关闭 Chromium 实例

### 🎭 指纹伪装
- **随机指纹种子** — 每个配置生成随机指纹种子，确保环境独立
- **平台伪装** — 自定义操作系统、浏览器品牌等平台信息
- **硬件参数** — 自定义 CPU 核心数、设备内存、屏幕分辨率
- **多维指纹** — Canvas、WebGL、Audio、Font、ClientRects、GPU

### 🌐 代理管理
- **代理配置** — 集中管理代理服务器，支持 HTTP、HTTPS、SOCKS5 协议与用户名密码认证（SOCKS4 不支持带凭据）
- **IP/语言/时区关联** — 代理可绑定 IP 地址、语言、时区和位置
- **自动继承** — 配置可自动继承关联代理的语言、时区和位置

### 🍪 Cookie 管理
- **扩展兼容** — 兼容 Cookie Editor、EditThisCookie 导入导出格式
- **自动配置** — 浏览器自动导入、导出 Cookie
- **导入导出** — 支持手动导入、导出 Cookie

---

## 📸 界面导览

![管理界面](docs/images/image.png)

![浏览器实例](docs/images/image2.png)

### 三端自适应

管理界面按视口宽度自动切换，同一套代码无需选择入口：

| 视口 | 布局 |
|------|------|
| PC（≥1024px） | 左侧分组常驻 + 右侧配置表格，弹窗为浮层 |
| 平板（768–1023px） | 底部四个页签 + 配置卡片列表，弹窗全宽可滚动 |
| 手机（<768px） | 同平板：配置 / 分组 / 代理 / 我的 四个页签 |

切换阈值是 1024px：窄屏（平板、手机）统一用移动端骨架，宽屏用桌面双栏。窄屏下主密钥与 MCP Key 从标题栏移到「我的」页签，分组从左侧栏移到「分组」页签，配置由表格改为卡片（点卡片上的按钮启动/激活/关闭/编辑/删除、导入导出 Cookie、定位）。所有表单、接口和 SSE 状态推送与桌面端共用，功能一致。

---

## 🏗️ 技术架构

| 组件 | 技术 |
|------|------|
| 前端 | Vite + Vue3 + Element Plus |
| 后端 | Go |
| 数据库 | SQLite |
| 浏览器 | Ungoogled Chromium |

---

## 📦 安装指南

### Docker Compose（推荐）

仓库根目录的 [`docker-compose.yml`](docker-compose.yml) 是一份可直接用的配置，使用 Docker
默认的 `bridge` 网络，容器端口通过 `ports` 映射到宿主机：

```yaml
services:
  chromium-manager:
    image: ghcr.io/ldxw/chromium-manager:159.0.8154.58-2-mcp-key-settings
    container_name: chromium-manager
    networks:
      - chromium-net
    shm_size: 1gb
    environment:
      - PUID=1000
      - PGID=1000
      - TZ=Asia/Shanghai
      - LC_ALL=zh_CN.UTF-8
      # Web 界面 Basic Auth：只要 PASSWORD 这一行存在（哪怕值为空），
      # 基础镜像就会打开 auth_basic。要关闭鉴权必须整行删掉或注释，不能留空值。
      # 开启时用户名取 CUSTOM_USER（默认 abc）。
      # - CUSTOM_USER=abc
      # - PASSWORD=CHANGE_ME
      # MCP：key 在后台「Key 管理」页添加，加密主密钥在「主密钥」页一键生成，
      # 落盘 ./config/data/mcp-enc.key 及 .bak 备份随卷持久化，启动自动读取；主文件
      # 误删会自动从备份恢复，无需配置环境变量。
      - MCP_ENABLE_DESTRUCTIVE=0
      # - MCP_HTTP_ADDR=0.0.0.0:10102
      # Chromium 沙箱，auto 为默认行为；改成 1 还需配合 seccomp 放开
      # - CHROME_SANDBOX=auto
    ports:
      - 3001:3001
      # 外部 MCP 直连端口，AI 客户端用 http://<宿主机>:10102/mcp
      - 10102:10102
    volumes:
      - ./config:/config
    restart: unless-stopped

networks:
  chromium-net:
    driver: bridge
    ipam:
      config:
        - subnet: 172.28.0.0/16
          gateway: 172.28.0.1
```

```bash
docker compose up -d
```

`PUID` / `PGID` 填的是你宿主机用户的 `id -u` / `id -g`，上面写的 `1000` 是多数桌面发行版第一个
普通用户的默认值，**不是镜像默认值**（镜像是 `911`，落在系统账号区间，Linux 上不对应任何真实
用户）。这两个值**必须在第一次 `docker compose up -d` 之前定好**：基础镜像只改 `./config`
挂载点这一层的属主，不递归，之后改值不会修好旧文件。原理与补救办法见
「环境变量 → PUID / PGID 只能设一次」。

`chromium-net` 是自定义 bridge 网络，固定容器网段为 `172.28.0.0/16`、网关 `172.28.0.1`，
便于按 IP 做防火墙规则或静态分配地址；subnet 按宿主机实际网段规划调整，避免冲突。端口仍经
`ports` 映射到宿主机。想退回 Docker 默认 bridge，删掉 `networks` 两处（服务内引用和文件末尾
定义），换成 `network_mode: bridge`，端口映射不受影响。

`shm_size: 1gb` 建议保留：Chromium 多进程渲染依赖共享内存，低于 1GB 容易出现渲染进程崩溃。

### Docker CLI

```bash
docker run -d \
  --name chromium-manager \
  --shm-size=1gb \
  --network bridge \
  -e PUID=$(id -u) \
  -e PGID=$(id -g) \
  -e TZ=Asia/Shanghai \
  -e LC_ALL=zh_CN.UTF-8 \
  -e MCP_ENABLE_DESTRUCTIVE=0 \
  -p 3001:3001 \
  -p 10102:10102 \
  -v ./config:/config \
  --restart unless-stopped \
  ghcr.io/ldxw/chromium-manager:159.0.8154.58-2-mcp-key-settings
```

上面示例不启用 Web 界面 Basic Auth。要给 3001/3000 加登录校验，追加
`-e CUSTOM_USER=abc -e PASSWORD=你的密码`；基础镜像按「变量是否定义」判断，
所以只要传了 `PASSWORD`（哪怕留空）就会打开鉴权，要关闭就别传这个变量。

首次打开 Web 界面，在「主密钥」页一键生成加密主密钥：落盘到 `-v ./config:/config`
挂载卷里的 `config/data/mcp-enc.key` 及同名 `.bak` 备份（权限 0600），之后启动自动读取，
无需任何环境变量。主文件误删时会自动从 `.bak` 恢复；只有主文件和备份都丢失时，才需在
「主密钥」页强制重建（所有加密 key 会作废、需重新添加）。key 本身在后台「Key 管理」页增删。

`MCP_HTTP_ADDR`、`MCP_ENABLE_DESTRUCTIVE` 取镜像默认值即可。旧版通过环境变量配置
key 与加密主密钥的方式（`MCP_TOKEN` / `MCP_KEY_ENC_KEY` 等）仍受支持，常规部署不必定义，
详见「🤖 MCP 支持」。多 key 只能通过后台「Key 管理」页添加，不再支持 `MCP_KEYS` 环境变量。

镜像不带 `latest`，标签形式为 `<Chromium 版本号>-mcp-key-settings`，上例中的 `159.0.8154.58-2`
即二进制来源的 Release 版本，`mcp-key-settings` 表示支持后台多 key 管理与设置的版本。

`-mcp-key-settings` 镜像每次构建会同时打两个标签：

```
ghcr.io/ldxw/chromium-manager:159.0.8154.58-2-mcp-key-settings                 # 固定标签，长期引用这个
ghcr.io/ldxw/chromium-manager:159.0.8154.58-2-mcp-key-settings-20261218-0200   # 构建时间，UTC+8
```

时间标签的格式是 `<年><月><日>-<时><分>`，北京时间（UTC+8）、24 小时制、精确到分钟，
同一版本反复构建时用来区分具体是哪一次产物。两个标签指向同一份 manifest list，拉哪个都
是一样的镜像；同一分钟内重跑会落到同一个时间标签（后者覆盖前者）。

`-e PUID=$(id -u)` 取的是执行这条命令的用户，适合在宿主机上直接跑；在别的机器上准备
compose 文件时，换成目标宿主机 `id -u` / `id -g` 的实际数字。

### Windows 免安装版

不想用 Docker 的话，从 [Releases](https://github.com/ldxw/ChromiumManager/releases) 下载对应架构的压缩包，解压后运行 `ChromiumManager.exe` 即可，无需安装：

- `ChromiumManager-<版本>-windows-x64-portable.zip`：64 位 x86 处理器（Intel / AMD）
- `ChromiumManager-<版本>-windows-arm64-portable.zip`：ARM64 处理器

`portable` 即免安装/便携版，解压即用。包内已包含 Chromium 内核和管理器，指纹由管理器运行时注入。不确定架构时选 `x64`。

Windows 版是纯本机配置管理器：管理界面默认免密，且不含 MCP 与 Key 管理（不监听 10102 端口、不启用 AI 客户端连接）。分组、配置、指纹编辑/换指纹、代理、启动关闭、Cookie、地图选点等功能完整保留。需要 MCP 的场合请用 Linux/Docker 版。

### 环境变量

容器层面的变量，下表的「默认值」即镜像内的取值；`docker run -e` 或 compose 的
`environment` 可覆盖。环境变量在容器创建时固定，改完必须重建容器
（`docker compose up -d --force-recreate`，或先 `docker rm -f` 再 `docker run`），
`docker restart` 沿用旧值，改了不生效。

| 变量 | 默认值 | 作用 |
| --- | --- | --- |
| `PUID` | `911` | 容器内 `abc` 用户的 UID，也是 `/config` 与新建文件的属主。默认的 `911` 落在系统账号区间（`100-999`），Linux 上不对应任何真实用户；第一次启动前就设成宿主机用户的 `id -u`，见下方「PUID / PGID 只能设一次」 |
| `PGID` | `911` | 同上，对应宿主机的 `id -g`，桌面发行版上通常是 `1000` |
| `TZ` | 空（走 UTC） | 容器时区，影响日志时间与浏览器里的本地时间，如 `Asia/Shanghai` |
| `LC_ALL` | 空（`LANG=en_US.UTF-8`） | 容器 locale，会同步成桌面与 Chromium 的 `LANG` / `LANGUAGE`，镜像内置 `zh_CN.utf8` |
| `CUSTOM_USER` | `abc` | Web 界面 Basic Auth 用户名，仅定义了 `PASSWORD` 时生效 |
| `PASSWORD` | 未定义 | Web 界面 Basic Auth 密码。**只要定义就会启用鉴权（即使值为空）**，要关闭就别传这个变量；App 层另有兜底：未设时自动生成随机密码并打日志 |
| `TITLE` | `ChromiumManager` | 浏览器内界面的应用名（web app manifest 的 `name` / `short_name`） |
| `DATA_DIR` | `/config/data` | 数据目录：`data.db`、`profiles/`、`screenshots/`、下载的代理二进制 `bin/` 和加密主密钥 `mcp-enc.key` 及其 `.bak` 备份都在下面。直接跑二进制时默认是**可执行文件所在目录旁的 `data/`**（ portable 化，删该文件夹即清空所有状态）；设了 `DATA_DIR` 环境变量则以其为准 |
| `NO_DECOR` | `1` | `1` 去掉窗口边框与标题栏，界面铺满整个桌面，看起来像一个独立应用。判据是变量**是否定义**，传空值同样生效；改成不设值即可恢复带标题栏的窗口模式 |
| `SELKIES_MANUAL_WIDTH` | `1920` | 远程桌面的固定宽度，和 `SELKIES_MANUAL_HEIGHT` 一起锁定流分辨率 |
| `SELKIES_MANUAL_HEIGHT` | `1080` | 远程桌面的固定高度。两个值必须一起改，只设一个时服务端会用 `1024` / `768` 补另一个 |

`PUID` / `PGID` / `TZ` / `LC_ALL` / `CUSTOM_USER` / `PASSWORD` / `TITLE` / `NO_DECOR` 由继承的
linuxserver 基础镜像处理。MCP 相关变量见「🤖 MCP 支持 → MCP 环境变量」；加密主密钥
现由 Web 界面「主密钥」页一键生成，不再需要启动时提供。

#### 手机端卡在 Waiting for stream...

这是上游 Selkies 前端的缺陷，镜像里做了两处调整，不需要使用者配置。

**主因：解码器配置被浏览器拒绝。** 上游把解码器初始化写死成：

```js
{codec, codedWidth, codedHeight, optimizeForLatency: true,
 hardwareAcceleration: "prefer-software"}
```

真机 WebCodecs 实测（`VideoDecoder.isConfigSupported`）：

| hardwareAcceleration | 1280×720 | 1920×1080 | 2940×4881 |
| --- | --- | --- | --- |
| `"prefer-software"`（上游写法） | false | false | false |
| `"prefer-hardware"` | 视 codec 而定 | 视 codec 而定 | 视 codec 而定 |
| 不传该字段 | true | true | true |

也就是说带 `prefer-software` 时**任何尺寸都过不了校验**，与分辨率无关。前端默认 encoder 是
`x264enc`，它和 `x264enc-striped` 都走分片（stripe）解码器路径：`isConfigSupported` 返回
false 时只 `console.error` 一行 `VNC stripe decoder config not supported for Y=..`、丢掉刚建
好的解码器，下一帧再重建再失败，屏幕始终没有画面，遮罩停在 `Waiting for stream...`。
切到 `jpeg` 时才走主解码器，那条路径失败会进 `Fi()`：降 encoder、写 `_crash_count`、3 秒后
整页 reload。

镜像构建时删掉该字段（`scripts/patch-selkies.py` 处理 `selkies-dashboard/assets/index-*.js`），
退回实测可行的「不传」路径。电脑之所以能看，是桌面 Chromium 接受了这个提示。

改的是 `selkies-dashboard/assets/`，不是 nginx 的 root `/usr/share/selkies/web/`：后者在容器
启动时由 `init-nginx` 用 `rm -Rf` + `cp -a` 从 `$DASHBOARD`（默认 `selkies-dashboard`）重建，
只改 `web/` 会在启动时被覆盖。

沙箱 A/B 实测（同一台桌面 Chromium，页面里模拟真机行为：带 `hardwareAcceleration` 的配置
一律返回 `supported:false`；手机 UA、视口 980×1627、DPR 3）：

| 容器 | 解码器配置 | probe 结果 | 遮罩 | 日志 |
| --- | --- | --- | --- | --- |
| 未打补丁 | `hardwareAcceleration:"prefer-software"` | false ×2 | 仍在 | `VNC stripe decoder config not supported` |
| 已打补丁 | 不传该字段 | true ×1 | 隐藏 | `Stream started (UI elements hidden).` |

**次因：窗口尺寸频繁变化触发管道重配置。** 手机地址栏收放、键盘弹出都会改 `innerHeight`，
前端每次都发 `r,<宽>x<高>`，服务端每次都整条管道重建；如果某次 `STOP_VIDEO` 之后到来的
尺寸恰好没变，服务端会判定为重复请求直接丢弃（`selkies.py:2384`），采集不再重启。

设了 `SELKIES_MANUAL_*` 之后服务端进入 manual 模式：前端照旧发 `r,`，但 `selkies.py:3369`
会直接忽略（日志 `Client attempted to resize ... Request ignored.`），管道不再被重建；
顺带把手机竖屏的千万像素编码量降到 1920×1080。

两种改法都不需要使用者操作。若手机上仍觉得字小，可以把 `SELKIES_MANUAL_*` 一起调高
（如 `2560`×`1440`），前提是目标手机的解码器能吃下。

#### 手机端捏合缩放

1920×1080 的流等比缩到手机竖屏上只有 390px 宽，内容小到看不清，需要捏合放大。上游有
三处把这条手势堵死，另外还有一处会让手势和远端滚轮互相打架。镜像里四处都做了调整，
不需要使用者配置。

**根因在「第一根手指」：** 视频画面被 `input#overlayInput` 整块盖住
（`opacity:0; position:absolute; width/height:100%; pointer-events:auto`），
`_handleTouchEvent` 挂在它上面。单指落下时函数把 `h` 置 `true`，结尾
`h&&this.element.contains(s.target)&&s.preventDefault()` 取消默认行为。**Chromium 一旦看到
首指的 `touchstart` 被取消，就认为整条手势归页面所有，第二根手指落下时不再启动
pinch-zoom。** 上下黑边落在 `div.video-container` 上，没有监听，所以那里能缩、画面里不能。

**一、viewport 禁止缩放。** `selkies-dashboard/index.html` 写死：

```html
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
```

`maximum-scale=1` 把缩放上限钳在 1 倍。镜像里改成 `maximum-scale=10,user-scalable=yes`。
用 `Emulation.setPageScaleFactor` 请求 3 倍实测：未改的页面停在 `visualViewport.scale = 1`，
改后到 `3`。

**二、`touchstart` 一律放行。** 函数结尾补上 `u!=="touchstart"`，首指落下不再被取消，
浏览器才会为第二根手指启动 pinch-zoom。单指的点击、拖动、长按仍由 `touchmove`/`touchend`
分支接管，实测行为不变。

**三、两指分支不再 `preventDefault`。** 结尾另加 `!this._isTwoFingerGesture`，两指
`touchmove` 不被取消，手势交给浏览器。

**四、捏合期间不发滚轮。** 两指分支原来按质心位移调 `_triggerMouseWheel`；pinch-zoom 生效
后 `visualViewport` 跟着走，质心位移会被误判成滚动，缩放的同时远端画面还在滚。现在只在
「两指间距变化小于 8px 且页面未处于缩放态」时才发滚轮消息：未缩放时两指上下滑仍是滚动，
张开/收拢以及缩放后的平移都交给浏览器。

沙箱 A/B 实测（同一台桌面 Chromium，iPhone UA、390×844、DPR 3，CDP
`Input.dispatchTouchEvent` 发真实触摸，**先落一指再落第二指**）：

| 操作 | 上游原样 | 镜像 |
| --- | --- | --- |
| 画面内容区捏合 | `scale` 停在 1.00 | `scale` 到 1.61，无滚轮消息 |
| 上下黑边捏合 | `scale` 到 1.61 | `scale` 到 1.61 |
| 两指上下滑（未缩放） | 滚轮 8 条 | 滚轮 8 条（保留） |
| 单指拖动 / 点按 / 长按 1s / 双击 | 正常 | 正常 |
| 首指先移 3/10/20px 再捏合 | `scale` 停在 1.00 | `scale` 到 1.61，无滚轮消息 |

连续捏合可到 `scale=10` 并平移 viewport，缩小能回到 1。

**五、虚拟键盘按钮跟随可视区。** 右下角那个呼出软键盘的浮动按钮
（`.virtual-keyboard-button`，50×50，默认 `right/bottom: 20px`）用的是 `position: fixed`。
`fixed` 相对 **layout viewport** 定位，而捏合缩放改变的是 **visual viewport**：放大并
平移之后，按钮仍然钉在 layout viewport 的右下角，屏幕上早已滑出可视范围，看不见也点不
到，就再也呼不出键盘。上游没有任何 `visualViewport` 处理。

按钮是可拖拽的：React 内联 style 写着 `position:fixed; right; bottom`，拖动后更新这两个
值。补丁因此**不动 `right/bottom`**，只叠加一个 `transform`，边距仍取用户当前的
`right`/`bottom`：

```js
x0 = layoutWidth  - right  - w
y0 = layoutHeight - bottom - h
dx = offsetLeft + width  - (w + right)  / scale - x0
dy = offsetTop  + height - (h + bottom) / scale - y0
el.style.transform = `translate(${dx}px,${dy}px) scale(${1 / scale})`
```

`visualViewport` 的 `width`/`height`/`offsetLeft`/`offsetTop` 都是 layout 坐标，
`transform-origin: 0 0` 加 `scale(1/scale)` 让按钮的**屏幕尺寸恒为 50×50**。`scale=1`、
`offset=0` 时 `dx=dy=0`，与上游原生行为完全一致，不干预正常布局。`visualViewport` 的
`resize`/`scroll`、窗口 `resize`、`orientationchange` 都会触发重算，另加 100ms 轮询兜住
地址栏收放与软键盘弹出这类不一定发事件的尺寸变化。

真实 Chromium（iPhone UA、390×844、DPR 3）实测，用真实 bundle 与真实按钮样式：

| 视口 | 上游原样 | 镜像 |
| --- | --- | --- |
| 未缩放 | 右下角 (320,774) | 右下角 (320,774)，`transform` 为零位移 |
| 放大 2 倍 | 屏幕 (640,1548)，已出屏 | (320,774)，50×50 |
| 放大 4 倍并右下平移 | 屏幕 (-1840,-3664)，已出屏 | (320,774)，50×50 |
| 放大 10 倍 | 屏幕 (-20200,-42260)，已出屏 | (320,530)，50×50 |
| 用户拖到左上后放大 3 倍 | 出屏 | 在屏，右边距 300 / 下边距 560 保持不变 |
| 放大 4 倍后点按钮 | 点不到 | 命中一次 `click` |
| 软键盘弹出（可视高 844→500） | 压在下边缘外 | 底边距仍是 20px |

补丁不改 bundle，选择器只用按钮自带的类名，`</body>` 与 viewport 锚点仍做出现次数断言；
逻辑写在 `index.html` 末尾的 `<style id="vk-follow-style">` 与
`<script id="vk-follow-script">` 里，页面控制台会打一行 `[vk-follow] 已接管虚拟键盘按钮`
（没找到按钮时打 warning，便于排查选择器）。

CDP 合成的触摸不进浏览器 UI 手势流，所以合成捏合得到的 `visualViewport.scale` 恒为 1；
上表靠页面内读 `visualViewport` 与统计发出的滚轮消息判定，`maximum-scale` 则用
`Emulation.setPageScaleFactor` 单独验证。真机上这条链路就是浏览器原生手势。

补丁全部在 `scripts/patch-selkies.py`，由 `Dockerfile` 在构建期执行。脚本按**内容锚点**
定位而不是 bundle 文件名（文件名带内容哈希，随上游版本变化），每处锚点都断言出现次数：
上游改写法时构建直接失败，不会悄悄产出一个没有缩放的镜像。改的目录必须是
`selkies-dashboard`，不是 nginx 的 root `web/`——后者在容器启动时会被 `init-nginx`
用 `cp -a` 重建。

#### 给外部自动化模块提供浏览器路径

有些自动化模块（手机上的刷抖音一类）只接受一个「浏览器路径」，内部拿它当
puppeteer 的 `executablePath` 用：自己 spawn 那个文件，然后从它的 stderr 里等
`DevTools listening on ws://...` 这一行来接管浏览器。浏览器跑在容器里，本机没有这个
文件，于是镜像里放了一个同名的伪装脚本 `/usr/local/bin/chrome-mcp`。

**它不启动浏览器，只做地址转交。** 被调用时向 manager 的 `/cdp` 查地址，把拿到的
websocket 地址按 Chrome 的原格式打到 stderr，然后守着不退（调用方通常以「子进程退出
= 浏览器崩溃」处理）：

```bash
$ MCP_CDP_HTTP=http://192.168.1.10:10102 /usr/local/bin/chrome-mcp --headless=new
DevTools listening on ws://192.168.1.10:10102/cdp/UkLWZg9D/devtools/browser/6f3c...?token=...
```

`--version` 会回一行 `Chromium 156.0.8078.79`，部分模块启动前会探测它。

**必须用明文端口。** puppeteer 解析这一行用的是固定正则
`/^DevTools listening on (ws:\/\/.*)$/`，只认 `ws://`。`MCP_CDP_HTTP` 填 `https://`
时 manager 会把地址改写成 `wss://`，puppeteer 拿到也匹配不上，最后报
`Timed out after 25000 ms while waiting for the WS endpoint URL to appear in stdout`。
所以镜像的 3001（HTTPS）那条**不能**喂给它：`/chrome-mcp` 从 3001 下载没问题，但
`MCP_CDP_HTTP` 要指回明文端口——10102，或本机映射出来的 3000。脚本发现拿到 `wss://`
会额外打一行提示，不会静默等到超时。

**为什么不是直接连 9222。** Chromium 的 DevTools 只监听 `127.0.0.1`，实测在 156 上
传 `--remote-debugging-address=0.0.0.0` 不起作用——headless 与 headful 下 `ss -ltn`
都仍是 `127.0.0.1:PORT`，从容器网卡地址连不上。所以地址要由 manager 转出来：
后端把 `/cdp/<配置 _id>/...` 反代到该实例的随机调试端口，`/json/version` 响应里的
`webSocketDebuggerUrl` 也被改写成这个对外可达的路径。好处是**不用给实例配任何启动
参数**（默认的 `--remote-debugging-port=0` 随机端口即可）、不用占宿主机端口、也不用
为多开分配端口。

**取这个文件。** 手机侧拿不到容器文件系统，走 HTTP 下载（3000 与 3001 都有，`/mcp` 的
同一条 nginx 反代之外单独挂了这个路由）：

```bash
curl -fsS http://<宿主机>:3000/chrome-mcp -o chrome-mcp && chmod +x chrome-mcp
```

也可以从 10102 外部 MCP 端口取：
`curl -fsS http://<宿主机>:10102/chrome-mcp -o chrome-mcp && chmod +x chrome-mcp`。
容器里则直接 `docker cp <容器名>:/usr/local/bin/chrome-mcp .`，同样需要 `chmod +x`。

**按 key 取预填版（多 key 时推荐）。** 在后台「Key 管理」页给每个 key 配好「下载后缀」
后，带自己的凭据请求 `/chrome-mcp-<slug>`，拿到的脚本已经把 `MCP_CDP_TOKEN` 与
`MCP_CDP_HTTP` 的默认值填好，下载下来 `chmod +x` 就能直接用，不必再给模块配任何环境变量：

```bash
# 文件名后缀在后台 key 的「下载后缀」里配；留空则按配置名生成
curl -fsS -H 'Authorization: Bearer <你的key>' \
  http://<宿主机>:10102/chrome-mcp-1 -o chrome-mcp-1 && chmod +x chrome-mcp-1
```

更省事的做法是直接在后台 Key 管理页点「下载地址」或「续期」：前者给出一条带短期票据
的完整 curl 地址，后者直接下发预填脚本，脚本里只写票据不写长期 key。

`?token=<key>` 与 Bearer 等价（浏览器里点链接下载时加不了请求头）：

```bash
curl -fsS 'http://<宿主机>:10102/chrome-mcp-1?token=<你的key>' -o chrome-mcp-1 && chmod +x chrome-mcp-1
```

**脚本里写的是短期票据，不是长期 key。** 下载时 manager 用你带来的长期 key 换取一张
票据，把票据写进脚本的 `CDP_TOKEN` 默认值；长期 key 只用于这一次下载鉴权，不落盘、
不出现在脚本里。票据在有效期内可反复使用（支持重连），脚本被拷走也只在票据有效期内
可用。票据到期或 manager 重启后（票据存在内存里）脚本会鉴权失败，拿长期 key 重新下载
一张即可。有效期可在后台 Key 管理页顶部「票据有效期」设置（优先级最高），未设置时取
`MCP_SHIM_TICKET_TTL`，两者都没有则默认 24 小时。

**在后台 Key 管理页续期。** 管理界面「Key 管理」弹窗里，每条 DB 来源的 key 都有一列
「续期」按钮。点一下后端就用库里该 key 重新签一张票据、下发一份新的预填脚本（文件名
沿用该 key 的下载后缀），浏览器直接下载；长期 key 全程只在内存里解密一次用来签票据，
不会回给前端、也不写进脚本。环境变量来源的 key 在库里没有密文，按钮会提示到启动参数里
更新。票据到期或 manager 重启后，让使用方重新点「续期」拿新脚本即可，不用再手工填长期 key。

**每个 key 单独设置连接地址 + 生成下载地址。** 管理界面「Key 管理」弹窗里，添加/编辑表单
多一项「连接地址」（对应脚本里的 `CDP_HTTP`），填外部使用方实际能访问到 manager 的地址
（如 `http://192.168.1.10:10102`）；留空则沿用下面 `CDP_HTTP` 的自动推断规则。列表新增
「下载地址」按钮，点一下后端用该 key 签一张短期票据、拼出一条可直接 `curl` 的完整下载地址
（形如 `http://<host>:10102/chrome-mcp-<slug>?token=<票据>`），对话框里可一键复制。这条地址里
只有票据、没有长期 key，复制到任何机器都能下载到该 key 的预填脚本；票据到期或 manager 重启
后地址失效，重新点「下载地址」拿一条新的即可。

**后台两项全局设置。** Key 管理弹窗顶部还有两项全局设置，保存即写数据库（`mcp_settings`
表）并对所有 key 生效：
- **全局默认 MCP 地址**：key 没单独配「连接地址」时用它，优先级高于 `MCP_SHIM_CDP_URL`；
  留空则回落到 env 或按访问地址推断。
- **票据有效期**：下载脚本里票据的 TTL（Go duration 写法，默认 `24h`），优先级高于
  `MCP_SHIM_TICKET_TTL`；留空恢复默认。设置区会显示当前生效值与来源，以及被遮蔽的 env 值。

| 请求 | 结果 |
| --- | --- |
| `/chrome-mcp`，不带凭据 | 通用脚本，文件名 `chrome-mcp`，内容与镜像里的一模一样 |
| `/chrome-mcp`，带凭据 | 该 key 的预填版，文件名 `chrome-mcp-<slug>` |
| `/chrome-mcp-<slug>`，带正确凭据 | 预填版，`Content-Disposition` 里的文件名是 `chrome-mcp-<slug>` |
| `/chrome-mcp-<slug>`，不带凭据 | 401（带 `WWW-Authenticate: Bearer`） |
| `/chrome-mcp-<slug>`，凭据是别人的 | 403，只说明「该凭据只能下载自己的文件」 |
| `/chrome-mcp-<slug>`，slug 不存在 | 403（先校验凭据再判定，所以不会因为「401 vs 403」枚举出哪些 slug 存在） |
| 单 `MCP_TOKEN` 模式下带任何 slug | 404，该模式没有按 key 区分的文件 |

预填只写入 `CDP_TOKEN` 与 `CDP_HTTP` 两个默认值，`CDP_PROFILE` 仍留空——多 key 时它本来
就该留空，`/cdp` 会落到该 key 绑定的配置。`CDP_TOKEN` 里是短期票据而非长期 key。环境变量
优先级高于脚本里的默认值，所以模块自己设了 `MCP_CDP_HTTP` / `MCP_CDP_TOKEN` 时仍以模块为准。

`CDP_HTTP` 的取值顺序（取第一个可用的）：后台给该 key 配的「连接地址」（若非空，原样使用）→
后台 Key 管理页顶部的「全局默认 MCP 地址」（对所有没单独配地址的 key 生效）→
`MCP_SHIM_CDP_URL`（显式指定，原样使用）→ `MCP_HTTP_ADDR` 里的端口拼到本次请求的 Host 上 →
`http://<请求 Host>`。全局默认地址非空时优先于 `MCP_SHIM_CDP_URL`，页面上会提示这种遮蔽关系。
一律给明文 `http://`，因为 puppeteer 只认 `ws://`；经 3001（HTTPS）下载时也会被改写成明文端口。

**`chmod +x` 不能省。** HTTP 响应不携带权限位，`curl -o` 建出来的文件权限由 umask 决定
（通常是 `0644` / `0664`），没有执行位。模块拿这个路径去 `spawn` 时内核直接返回
`EACCES`，表现为「浏览器起不来」而不是脚本报错。实测未 `chmod` 时
`./chrome-mcp --version` 是 `Permission denied`（退出码 126），加完立刻正常。

Android 上另有一个坑：`/sdcard`（`/storage/emulated/0`）是 FUSE 挂载且带 `noexec`，
放在那里的文件即使权限位看着是 `0755` 也执行不了（`chmod` 可能直接报
`Operation not permitted`，也可能改了但挂载选项仍拦着）。要放到应用私有目录
（如 Termux 的 `$PREFIX/bin`，或 Aurabot 数据目录下能执行的路径）。

**配置伪装脚本。** 建议在模块里把这几项一起设上：

| 环境变量 | 默认值 | 作用 |
| --- | --- | --- |
| `MCP_CDP_HTTP` | `http://127.0.0.1:10102` | manager 的地址。脚本据此查 `/cdp`。手机/局域网填 `http://<宿主机>:10102` |
| `MCP_CDP_PROFILE` | 空 | 配置 `_id`。留空时取唯一运行中的实例；同时开着多个会报错并列出候选 `_id`。用后台 key 时留空即可，会自动落到这个 key 绑定的配置 |
| `MCP_CDP_TOKEN` | 空 | manager 的凭据：可以是长期 key（后台分配的 key，没配 key 时填 `MCP_TOKEN`），也可以是下载时预填的短期票据。脚本会把它放进 URL 的 `?token=` |
| `MCP_CDP_WS` | 空 | 直接给出 ws 地址时跳过 HTTP 查询，故障排查用 |
| `MCP_CDP_TIMEOUT` | `20` | 等待端点就绪的秒数。puppeteer 自己 30s 就放弃，别超过它 |
| `MCP_CDP_VERSION` | `156.0.8078.79` | `--version` 的返回值 |

手机上通常写成（单 key）：

```
MCP_CDP_HTTP=http://<宿主机>:10102
MCP_CDP_TOKEN=<和容器里的 MCP_TOKEN 一致>
```

容器后台配了多个 key 时，每个模块填自己那个 key，`MCP_CDP_PROFILE` 不用填：

```
MCP_CDP_HTTP=http://<宿主机>:10102
MCP_CDP_TOKEN=<分配给你的 key，如 key1>
```

**只要开一个实例就不用填 `MCP_CDP_PROFILE`。** `/cdp` 这条路由在恰好一个实例运行时
直接回它的 `/json/version`；0 个返回 503，多个返回 409 并把各自的 `_id` 与名字列出来。
要固定连某个配置时填 `MCP_CDP_PROFILE=<_id>`，它就只走 `/cdp/<_id>/json/version`。
用后台 key 时这条判断不适用：`/cdp` 直接落到该 key 自己的配置，不受「同时跑着
几个实例」影响，填别人的 `_id` 会得到 403。

**安全边界。** 这条路径和 Web 界面/MCP 共用同一套凭据（后台 key 优先，否则
`MCP_TOKEN`）：设了就要求 Bearer 或 `?token=`，没设则任何能连到该端口的人都能
**完全控制**运行中的实例——读改 Cookie、在已登录站点上执行任意 JS、导出会话。浏览器级
的 CDP 权限和「登录了账号的那台浏览器」完全等价，所以：

- 公网暴露时务必设 `MCP_TOKEN` 或在后台配 key，并优先只映射 `10102` 这一条（或经 3001 的 HTTPS）。
- 只在本机用时把 `MCP_HTTP_ADDR` 设成 `127.0.0.1:10102`，手机侧先建隧道：

  ```bash
  ssh -N -L 10102:127.0.0.1:10102 <宿主机>
  ```

  手机上把 `MCP_CDP_HTTP` 指向 `http://127.0.0.1:10102` 即可。
- 不要把凭据留给默认空值后又把端口开到公网；token 会出现在 URL 里，
  可能被日志、历史记录记下，属可控但需知晓的风险。

**模块不支持设置环境变量时**，直接改下载到的文件里的默认值。预填版里的 `CDP_TOKEN`
已经是短期票据，通常只需改地址：

```bash
sed -i 's|http://127.0.0.1:10102|http://192.168.1.10:10102|' chrome-mcp
```

票据过期或 manager 重启后，可以手填长期 key 顶替（单 key 填 `MCP_TOKEN`，多 key 填
分配给你的 key），只是长期 key 会明文落在这个文件里，能不用就不用——更推荐拿长期 key
重新下载一张新票据：

```bash
sed -i 's|CDP_TOKEN="${MCP_CDP_TOKEN:-}"|CDP_TOKEN="你的 MCP_TOKEN 或 key"|' chrome-mcp
```

#### PUID / PGID 只能设一次

`PUID` / `PGID` 决定容器内 `abc` 用户的 UID / GID，也是挂载的 `./config` 的属主。基础镜像
启动时只把**挂载点这一层**改过去，不会递归处理里面的文件：

```bash
lsiown abc:abc /config      # 等价于 find /config -maxdepth 0 -exec chown ...
```

所以：

- `./config` 本身会变成你设的 UID / GID，之后程序新建的文件（`data.db`、`profiles/` 等）
  也归你；
- `./config` 里**启动前就有的旧文件**保持原属主不动。

这带来两个后果，都和「改小 / 改回默认」有关：

1. **先按 `PUID=1000` 跑过，再改回默认 `911`，程序会写不了库。** `data.db` 属主是 1000、
   权限 644，`data/` 目录也是 1000 且不是 777，`abc`（911）既改不了文件也建不了新文件，
   日志里出现 `Permission denied`，管理界面读不到数据。
2. **反过来，从 `911` 改成 `1000` 同样不会自动修好旧文件**，因为它们不在递归范围内。

`PUID` 要在**第一次 `docker compose up` 之前**就按宿主机用户定好：

```bash
id -u   # 填给 PUID
id -g   # 填给 PGID
```

已经设错、需要换归属时，在宿主机上手动递归改一次，之后保持这个值不变：

```bash
sudo chown -R "$(id -u):$(id -g)" ./config
```

### Web 界面登录

镜像继承 linuxserver 的基础镜像，Web 界面（3000 / 3001）走 HTTP Basic Auth，由两个环境变量控制：

| 变量 | 作用 |
| --- | --- |
| `PASSWORD` | Basic Auth 密码。**只要定义就启用鉴权，即使值为空**；要关闭就别传这个变量 |
| `CUSTOM_USER` | Basic Auth 用户名，默认 `abc`，仅在定义了 `PASSWORD` 时起作用 |

是否启用鉴权只由 `PASSWORD`「是否定义」决定，而不是值是否为空——基础镜像用
`${VAR+x}` 判断：只要传了这个变量（哪怕 `-e PASSWORD=` 空值），初始化脚本就会用它的值
生成 `/etc/nginx/.htpasswd`（用户名取 `CUSTOM_USER`，未定义则用 `abc`）并打开 nginx 配置里的
`auth_basic`，浏览器访问 `https://<宿主机>:3001/` 时弹出登录框；**要关闭整站校验必须完全不传
`PASSWORD`**，此时单独设置 `CUSTOM_USER` 不起任何作用。

注意 `-e PASSWORD=` 这种写法不会关闭鉴权，反而会用空密码开鉴权，是最常见的坑。

管理端口 `10101`（容器内 `127.0.0.1`，经 3001 反代或公网穿透访问）另有一层应用层鉴权，密码同样取
`PASSWORD`：未设时 manager 自动生成随机密码并打到启动日志。桌面内嵌浏览器用容器内的
一次性令牌换取 HttpOnly cookie 自动通过这层，无需再输一次密码；公网穿透侧拿不到令牌，仍需 Basic
Auth。两层职责不同，桌面侧只输一次。

Windows 免安装版没有 nginx 与公网穿透，10101 只绑回环、管理界面与内嵌浏览器同机，因此这一层
应用层鉴权默认关闭：双击打开即用，无需输密码。只有显式设置了 `PASSWORD` 才会启用，
需要加锁时手动设该变量即可。

`/mcp` 端点在 nginx 里单独 `auth_basic off;`，不使用这两个变量，只用 `MCP_TOKEN` 或
后台 key 的 Bearer，详见「🤖 MCP 支持」。

如果容器暴露在公网，建议一定要设 `PASSWORD`（用户名可保持默认 `abc`），否则任何能连到
3001 的人都可以直接操作管理界面。

镜像默认发布到 GHCR（`ghcr.io/<owner>/chromium-manager`），也可以推阿里云镜像仓库或
Docker Hub，构建由 `.github/workflows/release-build.yml` 完成：

- 手动触发时 `build_docker` **默认勾选**（构建并推送镜像），可再勾选 `build_windows`
  组装 Windows x64/arm64 绿色版并上传回 Release；tag 推送则保持原有全量自动构建。
- 手动触发，可选填 `release_tag`（二进制来源）与 `image_tag`（镜像标签）；
  两者留空时，前者取仓库最新的正式 Release，后者跟随前者。
- `push_ghcr` **默认勾选**，取消后本次完全不碰 GHCR，可以只推阿里云或 Docker Hub。
  GHCR 鉴权用仓库自带的 `GITHUB_TOKEN`，不需要额外 secret。
- 勾选 `push_aliyun` 后推送一份到
  `<ALIYUN_REGISTRY>/<ALIYUN_NAMESPACE>/chromium-manager:<版本号>-mcp-key-settings`，
  需要在仓库 Secrets 里配置 `ALIYUN_REGISTRY`、`ALIYUN_NAMESPACE`、
  `ALIYUN_USERNAME`、`ALIYUN_PASSWORD`；缺任意一个会在构建前直接失败。
- 勾选 `push_dockerhub` 后推送一份到
  `<DOCKERHUB_USERNAME>/chromium-manager:<版本号>-mcp-key-settings`，需要在仓库 Secrets 里配置
  `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN`；缺任意一个会在构建前直接失败。
- 三个开关可以任意组合，至少勾选一个；全不勾选会在解析参数阶段直接失败。
- 构建 `linux/amd64` 与 `linux/arm64` 两个架构，标签固定带 `-mcp-key-settings` 后缀。
- 每次构建同时推两个标签：固定的 `<版本号>-mcp-key-settings` 与带 UTC+8 构建时间的
  `<版本号>-mcp-key-settings-<YYYYMMDD>-<HHMM>`。两个标签共享同一个 manifest list，
  多打一个标签不额外增加构建或上传成本；时间按 `date -u -d '+8 hours' +%Y%m%d-%H%M` 取，
  不依赖 runner 上的 tzdata（`TZ=Asia/Shanghai` 在缺 tzdata 时会静默退回 UTC）。
- 构建失败会自动重试最多 3 次，用于绕过拉取基础镜像时的偶发 429。
- GHCR 与 Docker Hub 保留 buildx 默认的 provenance attestation。勾选 `push_aliyun` 时，
  阿里云那份会**单独再推一次**，关闭 provenance 与 SBOM，并固定输出 Docker schema2
  （`--output type=image,oci-mediatypes=false`）：
  - 阿里云 ACR 不认 `application/vnd.oci.empty.v1+json` 这个 attestation manifest 类型，
    会拒绝整次推送；
  - 关掉 attestation 后 buildx 仍可能输出 OCI image index，而 ACR 按 Docker v2 仓库使用，
    收下后控制台与拉取都解析不出内容（表现为镜像“空的”）。固定 schema2 后不再受
    runner 上 buildkit 版本的影响。
  两次推送复用同一个 buildkit 层缓存，第二次只重新组 manifest 并上传，不重复编译。
  阿里云那份的 manifest list 因此只有 amd64 / arm64 两条真实镜像，无 attestation。
- 每组推送成功后都会**回读校验**（`.github/scripts/verify-image.py`）：确认 tag 指向多架构
  索引、平台恰为 `linux/amd64` / `linux/arm64`，并逐个确认子 manifest 引用的 config 与
  全部 layer blob 在仓库里真的存在。registry 只校验 manifest 本身，不校验它引用的 blob，
  所以 buildx 报成功不等于镜像可用；校验不过按该组失败处理，CI 会直接红掉。

### 通过以下网址访问应用

* https://yourhost:3001/

---

## 📖 使用说明

### 创建浏览器配置

1. 在左侧面板创建**分组**
2. 在右侧面板添加新**配置**
3. 配置指纹参数
4. 关联代理（可选）
5. **启动**打开浏览器，**激活**切换到前台，**关闭**关闭浏览器

**会话恢复**：退出前开着的窗口会被记住，下次启动 manager 时自动重新打开，恢复上次现场
（快照存在 `DATA_DIR/data.db`，退出途中不覆盖；手动关掉的窗口不会恢复）。不需要自动重开时，
退出前先把窗口关掉即可。

### 代理配置

1. 进入代理管理页面
2. 添加代理服务器
3. 在配置中选择代理

#### 带用户名密码的代理

代理地址里可以直接写凭据，例如 `http://user:<密码>@1.2.3.4:8080` 或
`socks5://user:<密码>@1.2.3.4:1080`。代理列表每行的「检测」按钮会真实用该代理
发一次请求，成功后回显出口 IP 与耗时；失败时给出原因。标准协议（HTTP/SOCKS，含账密）走 Go
的 `http.Transport`，它自己会发 `Proxy-Authorization`；加密协议（ss/vmess 等）检测时临时起
数据面中继转成 HTTP 入口，未装数据面会提示先安装。测速地址默认 `https://api.ipify.org`，
可用环境变量 `PROXY_TEST_URL` 改成自建端点。

Chromium 这边不认 `--proxy-server` 里的 userinfo——带凭据的地址会被判成不支持的代理
（`ERR_NO_SUPPORTED_PROXIES`），请求一个都发不出去。因此启动时凭据会被拆出来，按协议分别处理：

| 协议 | 处理方式 | 结果 |
| --- | --- | --- |
| HTTP / HTTPS | 地址去掉 userinfo，另生成一个 MV3 扩展在 `webRequest.onAuthRequired` 里回凭据 | 正常 |
| SOCKS5 | 在 `127.0.0.1` 起一个不带认证的本地中继，由中继用 RFC 1929 向上游认证 | 正常 |
| SOCKS4 | 不处理，凭据按原样传给 Chromium | Chromium 自身限制，带凭据不可用 |

SOCKS5 中继随实例启动、随实例退出关闭，端口是随机分配的，只监听 `127.0.0.1`。
上游要求认证但凭据错时，管理器日志里会有
`[SOCKS] 上游 <host>:<port> 认证失败：上游拒绝 SOCKS5 用户名密码`，
浏览器侧只看到 `ERR_SOCKS_CONNECTION_FAILED`，排查先看管理器日志。

> 检测结果里的 IPv6 地址只是代理出口的真实地址，与能不能打开网页无关；
> 容器只有 IPv4 也不影响代理转发。

#### 加密协议代理（ss / vmess / vless / trojan / hysteria2 / hy2 / tuic）

这些协议 Chromium 原生不认，需要在本机起一个数据面，把节点转成 `127.0.0.1` 上的普通
HTTP 入口再交给浏览器。数据面二进制默认不随镜像和 Windows 免安装版分发，按需在
「代理管理」弹窗底部的「数据面」区块一键下载并安装到 `DATA_DIR/bin/`：

| 引擎 | 覆盖协议 | 说明 |
| --- | --- | --- |
| sing-box | ss / vmess / vless / trojan / hy2 / tuic 常规场景 | 默认引擎 |
| Xray-core | VLESS encryption / xhttp / Reality 等 | 需要 Xray 专属特性时自动切换 |

- 一键安装默认取 GitHub 最新版，也可在输入框里指定版本（sing-box 如 `1.14.4`，Xray 如
  `26.11.9`）；已装二进制会显示版本和路径，可卸载。
- **下载源**：默认走 GitHub 官方直连，不再自动轮询镜像。数据面区块底部的「镜像源」下拉可选
  内置加速镜像（ghproxy.net / ghfast.top / gh-proxy.com），选中即保存。也可选「＋ 自定义源」
  填自己的 GitHub 镜像前缀（形如 `https://ghproxy.net/`，把完整 Release 地址拼在后面），
  添加后可像内置项一样选中；「我的自定义源」里的标签可点 × 删除，只能删自己加的，内置项删不掉。
  另有「下载代理」（`http://127.0.0.1:7890` 或 `socks5://127.0.0.1:1080`，可带账密），
  查版本与下载都走它；留空即恢复默认。
- 也可用 `HTTP_PROXY` / `HTTPS_PROXY` 环境变量，或 `SINGBOX_BIN` / `XRAY_BIN` 指向已有可执行文件。
- 未安装数据面时，加密协议节点可以保存（只做格式校验），但启动会明确报错
  「需要安装 sing-box 数据面后才能使用」，不会静默失败或直连泄露真实 IP。
- 安装后保存节点会先用数据面真实校验配置，配置错误会在保存时直接返回原因。
- 中继随实例启动、随实例退出关闭，端口随机且只监听 `127.0.0.1`。

> sing-box 与 Xray-core 均为 GPL-3.0 开源项目，作为独立可执行文件按需下载，
> 不静态链接、不进入默认镜像或 Windows 安装/免安装产物。项目源码：
> `github.com/SagerNet/sing-box`、`github.com/XTLS/Xray-core`。

### Cookie 管理

- **手动导入**: 导入 JSON 格式的 Cookie
- **手动导出**: 导出当前配置的 Cookie

---

## 🤖 MCP 支持

程序内置 MCP 服务器，可被任意 MCP 客户端（Claude Desktop、Claude Code、Cursor 等）驱动，
直接管理配置、启动浏览器并在页面里导航、点击、填表、截图。

**鉴权与 key 的推荐做法：** 首次打开 Web 界面，在「主密钥」页一键生成加密主密钥
（落盘到 `DATA_DIR/mcp-enc.key` 及 `.bak` 备份，启动自动读取，无需环境变量），再在「Key 管理」
页增删 key、给每个 key 绑定一个配置、下载预填脚本或续期。key 以 AES-GCM 加密入库，列表只显示
脱敏前缀，明文只在写入和签票据的瞬间存在于内存。主文件误删会自动从 `.bak` 恢复；只有主文件和
备份都丢失，才需在「主密钥」页强制重建：重建会清掉所有已加密的 key 并生成新主密钥，旧 key
需逐一重新添加（无法恢复）。下文出现的 `MCP_TOKEN` / `MCP_KEY_ENC_KEY`
是通过环境变量配置鉴权与加密主密钥的方式，仍然兼容，但常规部署不需要设置；
多 key 只能通过后台「Key 管理」页添加，早期 `MCP_KEYS` 环境变量方式已移除。

### 传输方式

| 方式 | 入口 | 说明 |
| --- | --- | --- |
| stdio | `ChromiumManager --mcp-stdio` | 由客户端拉起子进程，stdout 是协议通道，日志走 stderr |
| Streamable HTTP（内部） | `POST http://127.0.0.1:10101/mcp` | 容器内回环，供 nginx 反代和浏览器内界面使用 |
| Streamable HTTP（外部） | `POST http://0.0.0.0:10102/mcp` | 独立监听，容器外 AI 客户端可直连，不经 nginx |

HTTP 传输在容器内只监听 `127.0.0.1:10101`，镜像里的 nginx 已在两个 server 块（容器内
3000 = HTTP、3001 = HTTPS）各加了一条 `location /mcp` 反代到该端口，所以**容器外可以直接
用映射出来的端口访问 `/mcp`**：

```bash
curl -X POST http://<宿主机>:3000/mcp -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <你的 MCP_TOKEN>' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'

curl -k -X POST https://<宿主机>:3001/mcp -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <你的 MCP_TOKEN>' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

`/mcp` 是容器内的绝对路径，设了 `SUBFOLDER`（子路径反代）时也不带前缀。反代只放行了
`POST`，`GET` / `DELETE` 返回 405，请求体上限 8MB（超过返回 413）。

`/mcp` 这一条 location 关了 nginx 的 Basic Auth（`auth_basic off;`）。HTTP 的
`Authorization` 头一个请求只能带一种凭据，Basic 与 MCP 自己的 Bearer 同时开启时任何请求
都会卡在某一层，因此 `/mcp` 只认 Bearer；Web 界面仍走由 `PASSWORD` 启用的 Basic Auth
（用户名 `CUSTOM_USER`），两者互不影响。

因为端点现在可以从容器外触达，**强烈建议开启鉴权**；不设任何凭据时，任何能连到该端口的人
都能调用全部已启用的工具。推荐在 Web 界面「Key 管理」页给每个使用方分配一个 key 和一个配置
（见上文「鉴权与 key 的推荐做法」）；只给单个客户端用时可设 `MCP_TOKEN` 环境变量。
早期通过 `MCP_KEYS` 环境变量分配多个 key 的方式已移除，多 key 一律走后台。

### 外部直连端口

除 nginx 反代之外，程序还会另起一个独立的 MCP 监听，默认 `0.0.0.0:10102`，挂 `/mcp`、
`/healthz`、`/chrome-mcp`（含预填版 `/chrome-mcp-<slug>`）、`/cdp` 这几条路由，不暴露管理
界面，也不经过 Basic Auth：

```bash
docker run ... -p 10102:10102 ...

curl -X POST http://<宿主机>:10102/mcp -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer <你的 MCP_TOKEN>' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'

curl http://<宿主机>:10102/healthz   # 返回 ok，可用于探活
curl -fsS http://<宿主机>:10102/chrome-mcp -o chrome-mcp && chmod +x chrome-mcp
```

地址由 `MCP_HTTP_ADDR` 控制：改成 `127.0.0.1:10102` 可退回仅本机，设为 `off` 完全关闭。
鉴权与 nginx 反代共用同一套：后台配了 key 时按 key 查表，否则读 `MCP_TOKEN`，两个都没有
时不校验。要把端点交给外部使用方，见下文「多 key 绑定」。

### CDP 反向代理

实例的 DevTools 端口只绑 `127.0.0.1`（`--remote-debugging-address` 在 156 上无效），
容器外拿不到。manager 因此在 `/cdp` 下做一层反代，把各实例的随机端口转出来：

| 路径 | 作用 |
| --- | --- |
| `/cdp` | 恰好一个实例在跑时回它的 `/json/version`；0 个返回 503，多个返回 409 并列出候选 `_id` |
| `/cdp/<配置 _id>/json/version` | 该实例的浏览器信息，`webSocketDebuggerUrl` 已改写成本代理地址 |
| `/cdp/<配置 _id>/json/list` | 该实例的 target 列表，同样改写 |
| `/cdp/<配置 _id>/devtools/...` | CDP 的 websocket 通道，可建页面会话 |

```bash
TK=<你的 MCP_TOKEN>
curl -sS "http://<宿主机>:10102/cdp?token=$TK"          # 唯一实例的 /json/version
curl -sS "http://<宿主机>:10102/cdp/<_id>/json/list?token=$TK"
```

鉴权和 `/mcp` 一样（后台 key 优先，否则 `MCP_TOKEN`），但**额外接受 `?token=`**：
puppeteer 之类建立 CDP 连接时没法加自定义请求头，凭据只能放进 URL。返回的
`webSocketDebuggerUrl` 已经带上同一个 token，客户端拿到直接连即可。经 nginx（3000/3001）
访问时同样可用，那两条 `location /cdp` 都关了 Basic Auth 并放行了 websocket 升级。

用后台 key 时 `/cdp` 也按绑定隔离：`/cdp` 直接落到该 key 自己的配置，不必填 `_id`；
显式填别人的 `_id` 返回 403。所以每个使用方用自己那个 key 配 `MCP_CDP_TOKEN` 即可，
`MCP_CDP_PROFILE` 可以留空。详见下文「多 key 绑定」。

### 客户端配置

stdio：

```json
{
  "mcpServers": {
    "chromium-manager": {
      "command": "/path/to/ChromiumManager",
      "args": ["--mcp-stdio"],
      "env": { "DATA_DIR": "/path/to/data" }
    }
  }
}
```

Streamable HTTP（先正常运行程序）：

```json
{
  "mcpServers": {
    "chromium-manager": {
      "type": "http",
      "url": "http://127.0.0.1:10101/mcp"
    }
  }
}
```

### MCP 环境变量

| 变量 | 默认值 | 作用 |
| --- | --- | --- |
| `MCP_KEY_ENC_KEY` | 空 | 加密主密钥（旧方式，新部署无需设置）：取 `openssl rand -base64 32` 的输出作 AES-256 密钥。设置后优先于后台生成的密钥文件，且后台「主密钥」页会禁用初始化。推荐改用后台一键生成 |
| `MCP_KEY_ENC_KEY_FILE` | 空 | 加密主密钥的另一种旧形式，指向一个密钥文件（文件内容任意、做 SHA-256 派生），与 `MCP_KEY_ENC_KEY` 同时设置时后者优先。设置后同样会禁用后台初始化。新部署用后台生成的默认文件即可 |
| `MCP_ENABLE_DESTRUCTIVE` | `0` | 设为 `1` 才注册删除类工具（`delete_profile` / `delete_proxy` / `delete_group` / `stop_all_profiles`） |
| `MCP_TOKEN` | 空 | 仅 HTTP 传输生效；设置后要求 `Authorization: Bearer <token>`，未设置不校验。反代与外部端口都在容器外可触达，建议始终设置。后台配了 key 时以 key 为准 |
| `MCP_SHIM_CDP_URL` | 空 | 预填版脚本里写死的 `CDP_HTTP`（manager 地址）。不设时按请求 Host 加 `MCP_HTTP_ADDR` 的端口推断；必须给明文 `http://` |

多 key 的凭据、分组、配置名与下载后缀都在后台「Key 管理」页设置，不再通过 `MCP_KEYS` /
`MCP_KEYS_FILE` / `MCP_GROUP_NAME` / `MCP_KEY_SLUGS` 环境变量配置（这几项已移除，设置了也被忽略）。
| `MCP_SHIM_TICKET_TTL` | `24h` | 预填进下载脚本的短期票据有效期，Go duration 写法（如 `12h` / `30m` / `1h30m`）。后台 Key 管理页的「票据有效期」设置优先于此变量。票据存在内存里，manager 重启即失效；到期或重启后需用长期 key 重新下载。解析失败或 ≤0 时回退默认值 |
| `MCP_HTTP_ADDR` | `0.0.0.0:10102` | 外部直连监听地址；设为 `127.0.0.1:10102` 仅本机可用，设为 `off` 关闭。空值按默认处理，`0` / `false` 与 `off` 等价 |
| `MCP_SHIM_PATH` | `/usr/local/bin/chrome-mcp` | `/chrome-mcp` 要下发的脚本在本机的位置。镜像里已放在默认路径，只在自建镜像改了位置时才需要设 |
| `CHROME_SANDBOX` | `auto` | 控制 Chromium 沙箱，见下方说明 |

需要 HTTP 传输鉴权时，在 `docker run` 里再加 `-e MCP_TOKEN=<随机串>`（compose 中放开被注释的那行），
客户端请求必须带 `Authorization: Bearer <随机串>`，否则返回 401。只想给外部使用方分配独立配置时，
用后台「Key 管理」页给每个使用方分配一个 key，见下一节。

### 多 key 绑定

把 MCP 端点交给外部使用方（不同人、不同 AI 客户端）时，在 Web 界面「Key 管理」页给每个使用方
添加一条 key，填好「分组」「配置名」和「下载后缀」。每个 key 只能看到、只能操作自己那个配置：

- 首次使用先在「主密钥」页一键生成加密主密钥（落盘到 `DATA_DIR`，启动自动读取）；
- 再到「Key 管理」页点「添加 Key」，填 key 值、分组（留空落 `mcp`）、配置名、下载后缀；
- key 以 AES-GCM 加密存进数据库，列表只回脱敏前缀，明文只在写入和签票据的瞬间在内存里。
- 早期用 `MCP_KEYS` 环境变量批量建 key、用 `MCP_GROUP_NAME` / `MCP_KEY_SLUGS` 配分组与后缀的
  方式已移除；这三项即使设置也会被忽略，多 key 一律走后台。

manager 启动时会按后台 key 建立分组与配置（没有就建一个、自动分配随机指纹种子）、建立
key → 配置的内存映射，日志里只打印 key 前 4 位。在「Key 管理」页给某个 key 勾上「开机自启」
后，manager 启动时会自动 `launch` 它绑定的配置，客户端连上就能直接 `navigate`；没勾的不自动启动。

默认都不自启。运行中的实例只记在内存里，容器重启后一律为空，不自启的 key 客户端得
自己先发一次 `launch_profile`（多 key 下 `id` 可省略），否则浏览器类工具返回
`profile is not running：请先 launch_profile`。自启在后台串行执行，每个配置间隔一秒；
某个配置起不来只记一条日志，其余配置与容器本身不受影响。

客户端用 `Authorization: Bearer <分配给你的 key>` 即可。绑定生效后：

| 行为 | 说明 |
| --- | --- |
| `id` 可省略 | `get_profile` / `launch_profile` / `stop_profile` / 6 个浏览器工具缺省即操作绑定配置 |
| 传别人的 `id` | 直接拒绝：`当前 key 已绑定到配置「项目A/窗口1」，不能操作其他配置` |
| `list_profiles` / `list_running` / `list_groups` | 只返回自己那条（`list_running` 不含别人的 pid 与 DevTools 地址） |
| `list_proxies` | 不返回 `url`（里面带账号密码），只给 ip / 语言 / 时区 / 位置 |
| `add_profile` / `update_profile` / 删除类工具 | 不注册，`tools/list` 看不到，调用返回 unknown tool |
| `screenshot` | 忽略 `path`，直接返回 MCP `image` 内容（PNG base64），不写文件 |
| `navigate` | 只允许 `http://` 与 `https://`，`file://` / `chrome://` / `data:` / `javascript:` 一律拒绝 |
| `/cdp` | 自动落到自己那个配置；带别人的 `_id` 返回 403 |

`file://` 之所以必须堵掉：容器里 `/config/data/data.db` 是整份 SQLite 库，`file://` 加 `read_page`
就能把所有配置的 cookie 与代理凭据读出来。

绑定配置如果在 Web 界面里被改名、删除，或者被挪到别的分组，该 key 的请求会返回
`绑定的配置已不存在、被重命名或被挪到别的分组，请重启容器以按后台加密存储重新创建`，
不会自动重建——自动重建会让外部使用方悄悄换到一个新环境。重启容器后启动逻辑会重新
按名称校正。

stdin 传输（`--mcp-stdio`）同样读后台加密存储里的 key，行为与 HTTP 一致。

#### 多 key 与浏览器路径脚本

后台 key 和「给外部自动化模块提供浏览器路径」是配套的：把 key 发给不同使用方，各自的
`MCP_CDP_TOKEN` 填自己那个 key、`MCP_CDP_PROFILE` 留空，脚本查 `/cdp` 时就会落到自己绑定
的配置，不需要知道任何 `_id`。每个 key 的下载后缀在「Key 管理」页的添加/编辑表单里配：

```bash
# 使用方 1：下载自己后缀的脚本，不用再配环境变量
curl -fsS 'http://<宿主机>:10102/chrome-mcp-1?token=<key1>' -o chrome-mcp-1 && chmod +x chrome-mcp-1

# 使用方 2
curl -fsS 'http://<宿主机>:10102/chrome-mcp-2?token=<key2>' -o chrome-mcp-2 && chmod +x chrome-mcp-2
```

更省事的是在后台 Key 管理页点「下载地址」（拿到一条带短期票据的完整 curl 地址）或「续期」
（直接下发预填脚本），脚本里只写票据不写长期 key。

不带凭据时 `/chrome-mcp` 仍返回通用脚本（脚本里没有任何密钥），任何能连到端口的人都能
取到；预填版则要求请求自己带上该 key。两条路径的真正访问控制都在 `/cdp` 那一步的 key
校验上——取到通用脚本但没有 key 的人连不上任何实例。所以把 10102 开到公网时，务必在后台
配 key 或设 `MCP_TOKEN`。

下载后缀只决定文件名，不参与鉴权：留空时按配置名生成（非字母数字的字符换成 `-`，首尾的
`-` / `.` 去掉），手填时同一后缀不能给两个 key 用，否则后台添加/编辑会报错。后缀只出现在
路径与 `Content-Disposition` 里，访问 `/chrome-mcp-1` 时校验的仍是请求自己带的 key，所以
**知道别人的后缀也拿不到别人的文件**，只会得到 403。

#### 按 key 分发脚本：完整配置

这一节把后台 key 设置与 `MCP_SHIM_CDP_URL` 的关系讲完。只想让 AI 客户端连上 `/mcp` 的，
读「多 key 绑定」就够了；要让手机/自动化模块拿到**下载即用**的浏览器路径，按下面配。

**一、服务端（容器 + 后台）**

key、分组、配置名、下载后缀、每个 key 的连接地址、全局默认地址、票据有效期都在后台
「Key 管理」页设置（见上文）；容器侧只剩两个可选环境变量：

```yaml
environment:
  # 可选：脚本里写死的 manager 地址。后台没设全局默认、key 也没单独配地址时用它，
  #       再不设就按请求 Host + MCP_HTTP_ADDR 的端口推断
  - MCP_SHIM_CDP_URL=http://192.168.1.10:10102
  # 可选：预填进脚本的短期票据有效期，默认 24h；后台「票据有效期」设置优先于此变量
  - MCP_SHIM_TICKET_TTL=24h
```

这几项各管一件事，互不替代：

| 配置项 | 决定什么 | 不设时 |
| --- | --- | --- |
| 后台「Key 管理」页的 key | 谁是合法凭据、各自操作哪个配置、下载后缀 | 退回单一 `MCP_TOKEN` 模式，不生成预填版 |
| 后台 key 的「连接地址」/「全局默认 MCP 地址」 | 预填进脚本的 `CDP_HTTP`（manager 地址） | 用 `MCP_SHIM_CDP_URL`，再不设按请求 Host 推断 |
| `MCP_SHIM_CDP_URL` | 上面两项都没设时的 `CDP_HTTP` 兜底 | 按请求 Host + `MCP_HTTP_ADDR` 端口推断 |
| 后台「票据有效期」/ `MCP_SHIM_TICKET_TTL` | 预填进脚本的短期票据能用多久 | `24h`；票据存内存，manager 重启即失效 |

**二、使用方（手机/自动化模块）**

每个使用方只需一条命令，不用再配任何环境变量：

```bash
curl -fsS 'http://192.168.1.10:10102/chrome-mcp-1?token=key1' -o chrome-mcp-1
chmod +x chrome-mcp-1
```

`chmod +x` 必须做：HTTP 响应不带权限位，`curl -o` 建出来是 `0644`，直接 spawn 会 `EACCES`。
Android 上还要放在可执行目录（Termux 的 `$PREFIX/bin` 等），`/sdcard` 是 `noexec` 挂载。

**三、`CDP_HTTP` 是怎么定下来的**

按顺序取第一个可用的：

1. key 单独配的「连接地址」（Key 管理页添加/编辑表单里填的，设了就原样使用）；
2. 后台**全局默认 MCP 地址**（Key 管理页顶部设置，对所有没单独配地址的 key 生效；非空时优先于 `MCP_SHIM_CDP_URL`）；
3. `MCP_SHIM_CDP_URL`（原样使用，去掉末尾 `/`）；
4. `MCP_HTTP_ADDR` 里的端口，配到**本次请求的 Host** 上——所以从手机访问
   `http://192.168.1.10:10102/chrome-mcp-1` 拿到的就是 `http://192.168.1.10:10102`；
5. `MCP_HTTP_ADDR=off` 时退回**请求自己的端口**（例如经 3000 下载就给 `http://<host>:3000`）；
6. 请求也没带端口时给 `http://<host>`。

后台「全局默认 MCP 地址」的设置入口在 Key 管理弹窗顶部，填好点「保存」即写入数据库
（`mcp_settings` 表，键 `default_cdp_http`），留空点保存则清空、回落到下面的推断规则。

一律是明文 `http://`，哪怕你从 3001（HTTPS）下载——puppeteer 的正则
`/^DevTools listening on (ws:\/\/.*)$/` 只认 `ws://`，给 `wss://` 会一直等到 25s 超时。

实测三种取值：

| 配置 | 请求 | 预填的 `CDP_HTTP` |
| --- | --- | --- |
| `MCP_HTTP_ADDR=127.0.0.1:10132` | `http://127.0.0.1:10132/...` | `http://127.0.0.1:10132` |
| 同上 + `MCP_SHIM_CDP_URL=http://lan.example:9999/` | 同上 | `http://lan.example:9999` |
| `MCP_HTTP_ADDR=off` | `http://127.0.0.1:10101/...` | `http://127.0.0.1:10101` |

`MCP_SHIM_CDP_URL` 的典型用途：容器放在反代/隧道后面，外面看到的主机名与请求 Host 不一致
（`https://cm.example.com` → 容器 10102），这时直接写 `MCP_SHIM_CDP_URL=http://<内网可达地址>:10102`。

**四、后缀的合法字符**

非字母数字（含汉字）的字符逐个换成 `-`，再去掉首尾的 `-` 与 `.`，结果为空时用 `default`。
后缀同时也是 `Content-Disposition` 里的文件名，不会改变鉴权。留空按配置名生成时用数字或
短横线最省事。

**五、常见配错与表现**

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 后台加/改 key 报 `下载名后缀「x」已被其他 key 使用` | 手填后缀和别的 key 撞了 | 改成各自不同的值 |
| `curl /chrome-mcp-1` 得 401 | 没带凭据 | 加 `-H 'Authorization: Bearer <你的key>'` 或 `?token=<你的key>` |
| `curl /chrome-mcp-2` 带 key1 得 403 | 用了别人的后缀 | 换成自己的后缀；后缀不构成越权，只会被拒 |
| `curl /chrome-mcp-1` 带 key1 得 403 | 后缀拼错（该 key 的实际后缀是别的） | 在后台 key 的「下载后缀」栏核对，或直接请求 `/chrome-mcp` 看 `Content-Disposition` |
| `curl /chrome-mcp-1` 得 404 | 没配后台 key（单 `MCP_TOKEN` 模式），没有按 key 区分的文件 | 只用 `/chrome-mcp` |
| 下载后 `./chrome-mcp --version` 报 `Permission denied` | 没 `chmod +x` | `chmod +x chrome-mcp-1` |
| 模块报 `Timed out ... waiting for the WS endpoint URL` | `CDP_HTTP` 是 `https`（拿到了 `wss://`） | 改用明文端口，或在后台配「全局默认 MCP 地址」`/` `MCP_SHIM_CDP_URL=http://...` |
| 预填版用了几天后 `/cdp` 报鉴权失败（401） | 脚本里的短期票据到期（默认 24h）或 manager 重启（票据存内存） | 在后台 Key 管理页点该 key 的「续期」直接拿新脚本；需要更长有效期在后台「票据有效期」或 `MCP_SHIM_TICKET_TTL` 设置 |

**六、后台 key 的几个字段关系**

- **凭据、分组、配置名、下载后缀都在后台同一个 key 条目里设置**，不再分散到多处填写。
- **下载后缀留空时按配置名生成**（非字母数字含汉字逐字换成 `-`），结果就是文件名，例如
  配置名「窗口1」→ `chrome-mcp-窗口1`。
- **两个 key 手填同一个后缀**——后台会报「下载名后缀已被其他 key 使用」，改成各自不同的值；
  留空自动生成的后缀撞了会自动追加 `-2`、`-3`。
- **同一个配置名可以被多个 key 绑定**——它们共用同一个浏览器实例，只是各自凭据不同；
  但这与「一个 key 只操作自己那一个配置」的隔离原则一致，每个 key 仍只能动它绑定到的配置。

**七、只想要一个文件、不想要多 key**

后台不添加任何 key，只设 `MCP_TOKEN`。此时只有 `/chrome-mcp` 一个下载入口：带对凭据得到预填
`MCP_TOKEN` 的版本，不带凭据得到通用脚本。这种单 token 模式不依赖加密主密钥。

**多 key 按配置隔离，不按标签页隔离。** 一个 key 对应一个配置（也就是一个浏览器实例），
实例内部只绑定第一个页面；同一个实例里开多个标签页要靠 CDP 侧自己 `newPage()`，与 key 无关。

#### Chromium 沙箱

`root/usr/bin/chrome` 会根据 `CHROME_SANDBOX` 决定是否给 Chromium 加 `--no-sandbox`：

| 取值 | 行为 |
| --- | --- |
| `auto`（默认） | 沿用原逻辑：容器 PID 1 的 `Seccomp` 为 0 时不加，否则加 `--no-sandbox` |
| `1` / `true` / `yes` / `on` | 强制启用沙箱，不加 `--no-sandbox` |
| `0` / `false` / `no` / `off` | 强制关闭沙箱，加 `--no-sandbox` |
| 其它值 | 按 `auto` 处理 |

Docker 默认给容器套 seccomp 配置，`auto` 因此总是落到关闭沙箱这一支，Chromium 会在窗口顶部
显示「您使用的是不受支持的命令行标记：--no-sandbox」。容器里要真正启用沙箱，需要同时放开
seccomp 并设 `CHROME_SANDBOX=1`，此时不加 `--no-sandbox`，那条提示也不会出现：

```bash
docker run -d --name chromium-manager \
  --security-opt seccomp=unconfined \
  -e CHROME_SANDBOX=1 \
  ghcr.io/ldxw/chromium-manager:159.0.8154.58-2-mcp-key-settings
```

注意 `seccomp=unconfined` 会让整个容器失去 seccomp 过滤，不只是 Chromium。

这条提示只是 `--no-sandbox` 的警告文案，可以用 `--test-type` 把它藏掉，但沙箱仍然是关着的，
镜像不做这种遮盖。

镜像里显式设定的 MCP 默认值只有 `MCP_ENABLE_DESTRUCTIVE=0`，其余不再写进 Dockerfile：
`MCP_HTTP_ADDR` 默认 `0.0.0.0:10102`、`CHROME_SANDBOX` 默认 `auto` 由代码或基础镜像兜底，
`MCP_TOKEN` / `MCP_SHIM_CDP_URL` / `MCP_KEY_ENC_KEY` 不设即为空。多 key 一律走后台
「Key 管理」页添加，不再读取 `MCP_KEYS` / `MCP_KEYS_FILE` / `MCP_GROUP_NAME` /
`MCP_KEY_SLUGS`（这几项已移除）。加密主密钥现在由 Web 界面「主密钥」页一键生成并落盘到
`DATA_DIR/mcp-enc.key`，不再需要在启动时提供任何相关变量。
`docker run -e` 或 compose 的 `environment` 仍可覆盖以上取值。这几个变量都在进程或浏览器
启动时读取，MCP 相关的改了要重启容器才生效。

### 工具列表

默认 15 个，设置 `MCP_ENABLE_DESTRUCTIVE=1` 后 19 个：

- 只读：`list_profiles`、`get_profile`、`list_running`、`list_groups`、`list_proxies`
- 管理：`launch_profile`、`stop_profile`、`add_profile`、`update_profile`
- 浏览器：`navigate`、`read_page`、`click`、`fill`、`screenshot`、`eval_js`
- 破坏性（需开启）：`delete_profile`、`delete_proxy`、`delete_group`、`stop_all_profiles`

浏览器类工具要求目标配置已 `launch_profile`，内部通过 CDP 连接该配置的调试端口，
`launch` 后约 1–3 秒端口就绪。`screenshot` 未指定 `path` 时写入 `<DATA_DIR>/screenshots/`，
返回图片绝对路径，客户端可直接读取。

---

## 📄 许可证

MIT License

本项目来源、本仓库的修改，以及 Go / 前端依赖与 Docker 基础镜像各自的
许可义务，见 [NOTICE](NOTICE)。
