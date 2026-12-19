import request from '@/utils/request'

// 功能开关：Windows 免安装版关闭 MCP/Key
export const getFeatures = () => {
  return request.get(`/get_features`)
}

// Group APIs
export const getGroups = () => {
  return request.get(`/get_groups`)
}

export const addGroup = (data) => {
  return request.post(`/add_group`, data)
}

export const updateGroup = (data) => {
  return request.post(`/update_group`, data)
}

export const deleteGroup = (id) => {
  return request.post(`/delete_group`, { id })
}

// Profile APIs
export const getProfiles = (params) => {
  return request.get(`/get_profiles`, { params })
}

export const getProfile = (id) => {
  return request.get(`/get_profile`, { params: { id } })
}

export const addProfile = (data) => {
  return request.post(`/add_profile`, data)
}

export const updateProfile = (data) => {
  return request.post(`/update_profile`, data)
}

export const deleteProfile = (id) => {
  return request.post(`/delete_profile`, { id })
}

export const regenerateFingerprint = (id) => {
  return request.post(`/regenerate_fingerprint`, { id })
}

export const launchProfile = (data) => {
  return request.post(`/launch_profile`, data)
}

export const stopProfile = (id) => {
  return request.post(`/stop_profile`, { id })
}

export const showProfile = (id) => {
  return request.get(`/show_profile`, { params: { id } })
}

export const exportCookies = (id) => {
  return request.get(`/export_cookies`, { params: { id } })
}

export const importCookies = (data) => {
  return request.post(`/import_cookies`, data)
}

// 每设备的标签页启动策略（新标签页 / 继续上次会话 / 打开指定页面）
export const getProfileStartup = (id) => {
  return request.get(`/get_profile_startup`, { params: { id } })
}

export const setProfileStartup = (data) => {
  return request.post(`/set_profile_startup`, data)
}

// Proxy APIs
export const getProxies = (params) => {
  return request.get(`/get_proxies`, { params })
}

export const getProxy = (id) => {
  return request.get(`/get_proxy`, { params: { id } })
}

export const addProxy = (data) => {
  return request.post(`/add_proxy`, data, { timeout: 20000 })
}

export const updateProxy = (data) => {
  return request.post(`/update_proxy`, data, { timeout: 20000 })
}

export const deleteProxy = (id) => {
  return request.post(`/delete_proxy`, { id })
}

// 代理连通性检测：真实发一次请求，回显出口 IP 与耗时
export const testProxy = (id) => {
  return request.post(`/test_proxy`, { id }, { timeout: 25000 })
}

// MCP key APIs（AES-GCM 加密存储，列表只回脱敏前缀）
export const getMCPKeys = () => {
  return request.get(`/get_mcp_keys`)
}

export const addMCPKey = (data) => {
  return request.post(`/add_mcp_key`, data)
}

export const updateMCPKey = (data) => {
  return request.post(`/update_mcp_key`, data)
}

export const deleteMCPKey = (id) => {
  return request.post(`/delete_mcp_key`, { id })
}

// 为某个 key 生成带短期票据的完整下载地址（不含长期 key）
export const getMCPKeyDownloadURL = (id) => {
  return request.get(`/get_mcp_key_download_url`, { params: { id } })
}

// 全局默认 MCP 连接地址：key 没单独配「连接地址」时用它
export const getMCPDefaultCDPHTTP = () => {
  return request.get(`/get_mcp_default_cdp_http`)
}

export const setMCPDefaultCDPHTTP = (http) => {
  return request.post(`/set_mcp_default_cdp_http`, { http })
}

// 票据有效期（下载脚本里签的票据 TTL）：后台设置优先于 MCP_SHIM_TICKET_TTL
export const getMCPTicketTTL = () => {
  return request.get(`/get_mcp_ticket_ttl`)
}

export const setMCPTicketTTL = (ttl) => {
  return request.post(`/set_mcp_ticket_ttl`, { ttl })
}

// 地图服务（瓦片/地理编码）可配置化：指向自建端点或关闭地理编码，阻断第三方外发
export const getMapServices = () => {
  return request.get(`/get_map_services`)
}

export const setMapServices = (data) => {
  return request.post(`/set_map_services`, data)
}

// 加密主密钥后台托管：状态查询 + 一键初始化（落盘 DATA_DIR，启动自动读取）
export const getMCPEncKeyStatus = () => {
  return request.get(`/get_mcp_enckey_status`)
}

export const initMCPEncKey = () => {
  return request.post(`/init_mcp_enckey`)
}

// 密钥丢失/损坏时强制重建：清掉旧密文、生成新主密钥（旧加密 key 全部作废）
export const rebuildMCPEncKey = () => {
  return request.post(`/rebuild_mcp_enckey`)
}

// 续期：后端重新签发一张票据并直接下发预填脚本（二进制流，不走 JSON 拦截器）。
// 返回 { blob, filename }，调用方自行触发浏览器下载。
export const reissueMCPKeyTicket = async (id) => {
  const res = await fetch('/reissue_mcp_key_ticket', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ id })
  })
  const type = res.headers.get('Content-Type') || ''
  if (!res.ok) {
    let msg = '续期失败'
    if (type.includes('application/json')) {
      try {
        msg = (await res.json()).message || msg
      } catch (e) {}
    }
    throw new Error(msg)
  }
  const cd = res.headers.get('Content-Disposition') || ''
  let filename = 'chrome-mcp'
  const utf8 = cd.match(/filename\*=UTF-8''([^;]+)/)
  if (utf8) {
    try {
      filename = decodeURIComponent(utf8[1])
    } catch (e) {}
  } else {
    const plain = cd.match(/filename="([^"]+)"/)
    if (plain) filename = plain[1]
  }
  return { blob: await res.blob(), filename }
}

// 可选数据面（sing-box/Xray）：加密协议代理的本地中继二进制管理
export const getDataplane = () => {
  return request.get(`/get_dataplane`)
}

export const installDataplane = (data) => {
  // 安装是同步下载（版本查询 + 多镜像串行 + 探活），远超全局 5s，单独放宽超时
  return request.post(`/install_dataplane`, data, { timeout: 180000 })
}

export const uninstallDataplane = (data) => {
  return request.post(`/uninstall_dataplane`, data)
}

// 数据面二进制下载源：内置镜像轮换 + 自定义镜像前缀 / HTTP(SOCKS5) 代理
export const getDataplaneDownload = () => {
  return request.get(`/get_dataplane_download`)
}

export const setDataplaneDownload = (data) => {
  return request.post(`/set_dataplane_download`, data)
}
