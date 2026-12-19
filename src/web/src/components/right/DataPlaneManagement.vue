<template>
  <div class="dataplane-panel">
    <el-collapse v-model="openKeys">
      <el-collapse-item name="dataplane">
        <template #title>
          <span class="dp-title">数据面（加密协议代理）</span>
        </template>

        <el-alert type="info" :closable="false" show-icon class="dp-tip">
          ss / vmess / vless / trojan / hysteria2 / hy2 / tuic 这类加密协议需要本地数据面 （sing-box
          / Xray）转成 HTTP 入口才能给浏览器用。二进制默认不随包分发，按需一键下载到
          DATA_DIR/bin。sing-box 与 Xray 均为 GPL-3.0 独立程序，不随默认镜像发布。
        </el-alert>

        <div class="dp-protocols">
          <span class="dp-label">支持协议</span>
          <el-tag v-for="p in status.protocols" :key="p" size="small" class="dp-tag">
            {{ p }}
          </el-tag>
        </div>

        <div v-for="eng in engines" :key="eng.key" class="dp-engine">
          <div class="dp-engine-head">
            <div class="dp-engine-name">
              {{ eng.label }}
              <el-tag :type="eng.status.installed ? 'success' : 'info'" size="small">
                {{ eng.status.installed ? '已安装' : '未安装' }}
              </el-tag>
            </div>
            <div class="dp-engine-actions">
              <el-button
                v-if="!eng.status.installed"
                type="primary"
                size="small"
                :loading="loading[eng.key]"
                @click="onInstall(eng.key)"
              >
                一键安装
              </el-button>
              <el-button
                v-else
                size="small"
                :loading="loading[eng.key]"
                @click="onUninstall(eng.key)"
              >
                卸载
              </el-button>
            </div>
          </div>
          <div class="dp-engine-meta">
            <div v-if="eng.status.version">版本 {{ eng.status.version }}</div>
            <div v-if="eng.status.path">路径 {{ eng.status.path }}</div>
            <div v-if="eng.status.source">来源 {{ sourceText(eng.status.source) }}</div>
          </div>
        </div>

        <div class="dp-install-row">
          <el-input
            v-model="versionInput"
            placeholder="可选：指定版本（留空取最新）"
            clearable
            class="dp-version"
          ></el-input>
          <span class="dp-version-tip">
            sing-box 如 1.14.4，Xray 如 26.11.9；留空自动取 GitHub 最新版。
          </span>
        </div>

        <div class="dp-download">
          <div class="dp-download-head">下载源</div>
          <div class="dp-download-tip">
            默认走 GitHub 官方直连，不再自动轮询加速镜像。选内置镜像或自定义源后直接保存；
            下载代理可选，查版本与下载都走它。
          </div>
          <div class="dp-download-field">
            <span class="dp-download-label">镜像源</span>
            <el-select
              :model-value="downloadCfg.selection"
              placeholder="请选择镜像源"
              class="dp-mirror-select"
              @update:model-value="onSelectMirror"
            >
              <el-option
                v-for="m in builtinMirrors"
                :key="m.id"
                :label="m.name"
                :value="m.id"
              ></el-option>
              <el-option
                v-for="m in customMirrors"
                :key="m.id"
                :label="m.name"
                :value="m.id"
              ></el-option>
              <el-option label="＋ 自定义源…" value="__custom__"></el-option>
            </el-select>
          </div>

          <div v-if="downloadCfg.selection === '__custom__'" class="dp-custom-add">
            <el-input
              v-model="customName"
              placeholder="名称，如 我的镜像（留空则用前缀）"
              class="dp-download-input"
            ></el-input>
            <el-input
              v-model="customPrefix"
              placeholder="镜像前缀，如 https://ghproxy.net/"
              class="dp-download-input"
            ></el-input>
            <el-button size="small" type="primary" :loading="savingDownload" @click="onAddCustom">
              添加并保存
            </el-button>
            <el-button size="small" @click="onCancelCustom">取消</el-button>
          </div>

          <div v-if="customMirrors.length" class="dp-custom-list">
            <span class="dp-download-label">我的自定义源</span>
            <el-tag
              v-for="m in customMirrors"
              :key="m.id"
              closable
              size="small"
              class="dp-custom-tag"
              @close="onRemoveCustom(m.id)"
            >
              {{ m.name }}
            </el-tag>
          </div>

          <div class="dp-download-field">
            <span class="dp-download-label">下载代理</span>
            <el-input
              v-model="downloadCfg.proxy"
              placeholder="可选，如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
              clearable
              class="dp-proxy-input"
            ></el-input>
          </div>
          <div class="dp-download-actions">
            <el-button size="small" :loading="savingDownload" @click="onSaveDownload">
              保存下载源
            </el-button>
          </div>
        </div>

        <div v-if="errorMsg" class="dp-error">{{ errorMsg }}</div>
      </el-collapse-item>
    </el-collapse>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  getDataplane,
  installDataplane,
  uninstallDataplane,
  getDataplaneDownload,
  setDataplaneDownload
} from '@/api'

const openKeys = ref([])
const versionInput = ref('')
const errorMsg = ref('')
const savingDownload = ref(false)
const downloadCfg = reactive({ selection: 'official', proxy: '' })
const builtinMirrors = ref([])
const customMirrors = ref([])
const customName = ref('')
const customPrefix = ref('')
const loading = reactive({ 'sing-box': false, xray: false })
const status = reactive({
  protocols: [],
  'sing-box': { installed: false, version: '', path: '', source: '' },
  xray: { installed: false, version: '', path: '', source: '' }
})

const engines = computed(() => [
  { key: 'sing-box', label: 'sing-box', status: status['sing-box'] },
  { key: 'xray', label: 'Xray-core', status: status.xray }
])

const sourceText = (s) => ({ backend: '后台路径', env: '环境变量', bundled: '自装目录' })[s] || s

const fetchStatus = async () => {
  try {
    const res = await getDataplane()
    if (!res) return false
    status.protocols = res.protocols || []
    // 后端 key 是 singbox（无连字符），前端展示用 sing-box。
    if (res.singbox) status['sing-box'] = res.singbox
    if (res.xray) status.xray = res.xray
    return true
  } catch (err) {
    if (!err?.silent) errorMsg.value = '读取状态失败：' + (err?.message || err)
    return false
  }
}

const applyDownload = (res) => {
  builtinMirrors.value = res.builtinMirrors || []
  customMirrors.value = res.customMirrors || []
  downloadCfg.selection = res.selection || 'official'
  downloadCfg.proxy = res.proxy || ''
}

const fetchDownload = async () => {
  try {
    const res = await getDataplaneDownload()
    if (!res) return false
    applyDownload(res)
    return true
  } catch (err) {
    if (!err?.silent) errorMsg.value = '读取下载源失败：' + (err?.message || err)
    return false
  }
}

// 选中内置/自定义镜像：直接保存；选「自定义源」只展开输入框，不改后端。
const onSelectMirror = async (id) => {
  if (id === '__custom__') {
    downloadCfg.selection = '__custom__'
    customName.value = ''
    customPrefix.value = ''
    return
  }
  downloadCfg.selection = id
  await saveDownload(false)
}

const onCancelCustom = () => {
  downloadCfg.selection = 'official'
  customName.value = ''
  customPrefix.value = ''
}

const onAddCustom = async () => {
  const prefix = customPrefix.value.trim()
  if (!prefix) {
    ElMessage.warning('请填写镜像前缀')
    return
  }
  const id = 'custom-' + Date.now()
  const next = [...customMirrors.value, { id, name: customName.value.trim() || prefix, prefix }]
  await saveDownload(true, { selection: id, customMirrors: next })
  customName.value = ''
  customPrefix.value = ''
}

// 只能删除自己添加的自定义源：内置项根本不在这个列表里。
const onRemoveCustom = async (id) => {
  const next = customMirrors.value.filter((m) => m.id !== id)
  const selection = downloadCfg.selection === id ? 'official' : downloadCfg.selection
  await saveDownload(true, { selection, customMirrors: next })
}

const saveDownload = async (showSuccess, override = {}) => {
  errorMsg.value = ''
  savingDownload.value = true
  try {
    const res = await setDataplaneDownload({
      selection: override.selection ?? downloadCfg.selection,
      customMirrors: override.customMirrors ?? customMirrors.value,
      proxy: downloadCfg.proxy.trim()
    })
    if (res) applyDownload(res)
    if (showSuccess) ElMessage.success('下载源已保存')
  } catch (err) {
    if (!err?.silent) errorMsg.value = '保存下载源失败：' + (err?.message || err)
    await fetchDownload()
  } finally {
    savingDownload.value = false
  }
}

const onSaveDownload = () => {
  if (downloadCfg.selection === '__custom__') {
    ElMessage.warning('请填写并添加自定义源')
    return
  }
  saveDownload(true)
}

const onInstall = async (engine) => {
  errorMsg.value = ''
  loading[engine] = true
  try {
    const version = versionInput.value.trim()
    const res = await installDataplane(version ? { engine, version } : { engine })
    if (res?.status) status[engine === 'xray' ? 'xray' : 'sing-box'] = res.status
    ElMessage.success((engine === 'xray' ? 'Xray' : 'sing-box') + ' 安装成功')
  } catch (err) {
    if (!err?.silent) errorMsg.value = '安装失败：' + (err?.message || err)
  } finally {
    loading[engine] = false
  }
}

const onUninstall = async (engine) => {
  try {
    await ElMessageBox.confirm('卸载后将无法启动需要该引擎的加密协议代理，确认继续？', '提示', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch (e) {
    return
  }
  errorMsg.value = ''
  loading[engine] = true
  try {
    const res = await uninstallDataplane({ engine })
    if (res?.status) status[engine === 'xray' ? 'xray' : 'sing-box'] = res.status
    ElMessage.success('已卸载')
  } catch (err) {
    if (!err?.silent) errorMsg.value = '卸载失败：' + (err?.message || err)
  } finally {
    loading[engine] = false
  }
}

onMounted(() => {
  fetchStatus()
  fetchDownload()
})

defineExpose({ refresh: fetchStatus })
</script>

<style lang="scss" scoped>
.dataplane-panel {
  margin-top: 16px;
  border-top: 1px solid var(--el-border-color-lighter);
  padding-top: 8px;
}
.dp-title {
  font-weight: 600;
}
.dp-tip {
  margin-bottom: 12px;
}
.dp-protocols {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 12px;
}
.dp-label {
  font-size: 13px;
  color: var(--el-text-color-secondary);
  margin-right: 4px;
}
.dp-tag {
  margin: 0;
}
.dp-engine {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  padding: 10px 12px;
  margin-bottom: 10px;
}
.dp-engine-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.dp-engine-name {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 500;
}
.dp-engine-meta {
  margin-top: 6px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.6;
  word-break: break-all;
}
.dp-install-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 4px;
}
.dp-version {
  width: 260px;
  max-width: 100%;
}
.dp-version-tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
.dp-download {
  margin-top: 14px;
  padding: 10px 12px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  background: var(--el-fill-color-lighter);
}
.dp-download-head {
  font-weight: 500;
  margin-bottom: 4px;
}
.dp-download-tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.6;
  margin-bottom: 8px;
}
.dp-download-input {
  margin-bottom: 8px;
}
.dp-download-field {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 8px;
  flex-wrap: wrap;
}
.dp-download-label {
  font-size: 13px;
  color: var(--el-text-color-regular);
  flex: 0 0 auto;
}
.dp-mirror-select {
  width: 260px;
  max-width: 100%;
}
.dp-proxy-input {
  flex: 1 1 260px;
  min-width: 0;
}
.dp-custom-add {
  padding: 8px;
  margin-bottom: 8px;
  border: 1px dashed var(--el-border-color);
  border-radius: 4px;
}
.dp-custom-list {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 8px;
}
.dp-custom-tag {
  margin: 0;
}
.dp-download-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.dp-download-note {
  font-size: 12px;
  color: var(--el-color-warning);
}
.dp-error {
  margin-top: 10px;
  color: var(--el-color-danger);
  font-size: 13px;
  word-break: break-all;
}
</style>
