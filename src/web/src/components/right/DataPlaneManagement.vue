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
            默认按「直连 →
            内置镜像」逐个尝试，哪个先通用哪个。填自定义镜像后只走它；填代理则查版本与下载都走该代理。
          </div>
          <el-input
            v-model="downloadCfg.mirror"
            placeholder="自定义镜像前缀，如 https://ghproxy.net/ （留空用内置轮换）"
            clearable
            class="dp-download-input"
          ></el-input>
          <el-input
            v-model="downloadCfg.proxy"
            placeholder="下载代理，如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
            clearable
            class="dp-download-input"
          ></el-input>
          <div class="dp-download-actions">
            <el-button size="small" :loading="savingDownload" @click="onSaveDownload">
              保存下载源
            </el-button>
            <span v-if="customMirrorApplied" class="dp-download-note">
              当前使用自定义镜像，内置镜像轮换已停用
            </span>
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
const downloadCfg = reactive({ mirror: '', proxy: '' })
// 后端已生效的镜像（仅在读取/保存成功后更新）；输入框的值不算已生效。
const appliedMirror = ref('')
const loading = reactive({ 'sing-box': false, xray: false })
const status = reactive({
  protocols: [],
  'sing-box': { installed: false, version: '', path: '', source: '' },
  xray: { installed: false, version: '', path: '', source: '' }
})
const customMirrorApplied = computed(() => !!appliedMirror.value.trim())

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

const fetchDownload = async () => {
  try {
    const res = await getDataplaneDownload()
    if (!res) return false
    downloadCfg.mirror = res.mirror || ''
    downloadCfg.proxy = res.proxy || ''
    appliedMirror.value = res.mirror || ''
    return true
  } catch (err) {
    if (!err?.silent) errorMsg.value = '读取下载源失败：' + (err?.message || err)
    return false
  }
}

const onSaveDownload = async () => {
  errorMsg.value = ''
  savingDownload.value = true
  try {
    const res = await setDataplaneDownload({
      mirror: downloadCfg.mirror.trim(),
      proxy: downloadCfg.proxy.trim()
    })
    if (res) {
      downloadCfg.mirror = res.mirror || ''
      downloadCfg.proxy = res.proxy || ''
      appliedMirror.value = res.mirror || ''
    }
    ElMessage.success('下载源已保存')
  } catch (err) {
    if (!err?.silent) errorMsg.value = '保存下载源失败：' + (err?.message || err)
  } finally {
    savingDownload.value = false
  }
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
