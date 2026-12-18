import { reactive } from 'vue'

export const state = reactive({
  visible: false,
  location: '',
  readonly: false
})

// 地图服务配置：默认与后端内置值一致，模块加载后异步从后端拉取覆盖。
// 管理员可指向自建瓦片/地理编码服务或关闭地理编码，避免位置与语言指纹第三方外发。
export const mapConfig = reactive({
  tileUrl: 'https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png',
  geocodeUrl: 'https://nominatim.openstreetmap.org',
  geocodeEnabled: true,
  loaded: false
})

export const loadMapConfig = () => {
  return fetch('/get_map_services')
    .then((r) => (r.ok ? r.json() : null))
    .then((resp) => {
      if (!resp || resp.code !== 200 || !resp.data) return
      const d = resp.data
      if (typeof d.tileUrl === 'string' && d.tileUrl) mapConfig.tileUrl = d.tileUrl
      if (typeof d.geocodeUrl === 'string') mapConfig.geocodeUrl = d.geocodeUrl
      mapConfig.geocodeEnabled = d.geocodeEnabled !== false && !!d.geocodeUrl
      mapConfig.loaded = true
    })
    .catch(() => {
      // 拉取失败保持默认，不阻断地图使用。
    })
}

loadMapConfig()

let resolvePromise = null

export const resolve = (loc) => {
  state.visible = false
  if (resolvePromise) {
    resolvePromise(loc)
    resolvePromise = null
  }
}

export const openMapPicker = (loc = '') => {
  state.location = loc
  state.readonly = false
  state.visible = true

  return new Promise((r) => {
    resolvePromise = r
  })
}

export const viewMapLocation = (loc) => {
  state.location = loc
  state.readonly = true
  state.visible = true
}
