<template>
  <component
    :is="props.inline ? 'div' : ElDialog"
    v-bind="dialogBindings"
    class="responsive-dialog"
    :class="props.inline ? 'inline-panel' : ''"
  >
    <div class="key-header">
      <el-alert type="info" :closable="false" show-icon class="key-tip">
        每个 key 对应一个独立配置，外部使用方只能操作自己那一个。key 以 AES-GCM
        加密存储，列表只显示脱敏前缀。可给每个 key 单独设置 MCP 连接地址，并生成带票据的下载地址。
      </el-alert>
      <el-button type="primary" :icon="Plus" @click="onAddClick">添加 Key</el-button>
    </div>

    <div class="default-http-panel">
      <div class="dh-row">
        <div class="dh-info">
          <div class="dh-label">全局默认 MCP 地址</div>
          <div class="dh-tip">key 没单独配「连接地址」时使用；留空则按访问地址自动推断。</div>
        </div>
        <div class="dh-controls">
          <el-input
            v-model="defaultHTTP"
            placeholder="如 http://192.168.1.10:10102"
            clearable
          ></el-input>
          <el-button type="primary" plain :loading="defaultHTTPLoading" @click="onSaveDefaultHTTP">
            保存
          </el-button>
        </div>
      </div>
      <div v-if="envHttp" class="dh-env">
        环境变量 MCP_SHIM_CDP_URL={{ envHttp }}，{{
          envShadowed ? '当前被全局默认地址覆盖（全局默认优先）' : '未设置全局默认地址时由它生效'
        }}。
      </div>
      <div class="dh-row ttl-row">
        <div class="dh-info">
          <div class="dh-label">票据有效期</div>
          <div class="dh-tip">
            下载脚本里的票据 TTL，Go 时长写法（如 24h / 12h / 30m）。留空恢复默认 24h。当前生效：{{
              ticketEffective
            }}（{{ ttlSourceText }}）。
          </div>
        </div>
        <div class="dh-controls">
          <el-input v-model="ticketTTL" placeholder="如 24h，留空恢复默认" clearable></el-input>
          <el-button type="primary" plain :loading="ticketTTLLoading" @click="onSaveTicketTTL">
            保存
          </el-button>
        </div>
      </div>
      <div v-if="ttlEnvTtl" class="dh-env">
        环境变量 MCP_SHIM_TICKET_TTL={{ ttlEnvTtl }}，{{
          ttlEnvShadowed ? '当前被后台设置覆盖（后台优先）' : '未设置后台值时由它生效'
        }}。
      </div>
      <div class="dh-row map-row">
        <div class="dh-info">
          <div class="dh-label">地图服务（隐私）</div>
          <div class="dh-tip">
            位置选择默认把坐标/搜索词发往 OpenStreetMap 与
            Nominatim。可改填自建服务，或开启「关闭地理编码」阻断位置与浏览器语言外发（此时仍可手动在地图点选，仅不显示地名）。
          </div>
        </div>
      </div>
      <div class="map-fields">
        <div class="map-field">
          <span class="mf-label">瓦片地址</span>
          <el-input
            v-model="mapTileURL"
            :placeholder="defaultTileURL || '留空恢复默认'"
            clearable
          ></el-input>
        </div>
        <div class="map-field">
          <span class="mf-label">地理编码基址</span>
          <el-input
            v-model="mapGeocodeURL"
            :placeholder="defaultGeoURL || '留空恢复默认'"
            :disabled="mapGeocodeOff"
            clearable
          ></el-input>
        </div>
        <div class="map-field map-actions">
          <el-checkbox v-model="mapGeocodeOff">关闭地理编码（不外发坐标/搜索词）</el-checkbox>
          <el-button type="primary" plain :loading="mapLoading" @click="onSaveMapServices">
            保存
          </el-button>
        </div>
      </div>
    </div>

    <div class="key-table-wrap">
      <el-table v-loading="loading" :data="list" class="key-table" highlight-current-row stripe>
        <el-table-column
          prop="maskedKey"
          label="Key"
          width="120"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column
          prop="groupName"
          label="分组"
          width="110"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column prop="name" label="配置名" show-overflow-tooltip></el-table-column>
        <el-table-column
          prop="slug"
          label="下载后缀"
          width="120"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column
          v-if="!isMobile"
          prop="cdpHttp"
          label="连接地址"
          min-width="180"
          show-overflow-tooltip
        >
          <template #default="scope">{{ scope.row.cdpHttp || '自动推断' }}</template>
        </el-table-column>
        <el-table-column label="自启" width="70" align="center">
          <template #default="scope">
            <el-tag v-if="scope.row.autoLaunch" type="success" size="small" effect="plain">
              开
            </el-tag>
            <span v-else style="color: var(--el-text-color-placeholder)">关</span>
          </template>
        </el-table-column>
        <el-table-column
          label="操作"
          :width="isMobile ? 220 : 340"
          :fixed="isMobile ? false : 'right'"
        >
          <template #default="scope">
            <el-button
              size="small"
              type="success"
              plain
              @click.stop="onDownloadUrlClick(scope.row)"
            >
              下载地址
            </el-button>
            <el-button size="small" type="primary" plain @click.stop="onReissueClick(scope.row)">
              续期
            </el-button>
            <el-button size="small" @click.stop="onEditClick(scope.row)">编辑</el-button>
            <el-button size="small" class="delete" @click.stop="onDeleteClick(scope.row)">
              删除
            </el-button>
          </template>
        </el-table-column>
        <template #empty>
          <el-empty description="暂无数据"></el-empty>
        </template>
      </el-table>
    </div>

    <el-dialog
      v-model="formDialog"
      :title="form._id ? '编辑 Key' : '添加 Key'"
      width="650"
      class="responsive-dialog"
      append-to-body
      :before-close="onFormCancel"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="100px">
        <el-form-item label="Key" prop="key">
          <el-input
            v-model="form.key"
            type="password"
            show-password
            autocomplete="new-password"
            :placeholder="form._id ? '留空表示不修改' : '请输入 MCP key'"
          >
            <template #append>
              <el-button :icon="MagicStick" @click="onGenerateKey">随机生成</el-button>
            </template>
          </el-input>
        </el-form-item>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item label="分组" prop="groupName">
              <el-input v-model="form.groupName" placeholder="默认 mcp"></el-input>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item label="配置名" prop="name">
              <el-input v-model="form.name" placeholder="请输入配置名"></el-input>
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item label="下载后缀" prop="slug">
          <el-input v-model="form.slug" placeholder="留空则按配置名生成，可手动填写"></el-input>
        </el-form-item>
        <el-form-item label="开机自启">
          <el-switch v-model="form.autoLaunch"></el-switch>
          <div class="form-tip">
            打开后，manager 启动时会为这个 key 自动拉起它绑定的浏览器；关闭则不拉起。
          </div>
        </el-form-item>
        <el-form-item label="连接地址" prop="cdpHttp">
          <el-input
            v-model="form.cdpHttp"
            placeholder="如 http://192.168.1.10:10102，留空则按访问地址自动推断"
          ></el-input>
          <div class="form-tip">
            写进下载脚本的 MCP/CDP 连接地址。外部使用方与 manager
            不在同一网络时填写其可达地址；留空则下载时按访问域名推断。
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <span class="dialog-footer">
          <el-button @click="onFormCancel">取消</el-button>
          <el-button type="primary" @click="onFormConfirm">确定</el-button>
        </span>
      </template>
    </el-dialog>

    <el-dialog
      v-model="urlDialog"
      title="下载配置地址"
      width="720"
      class="responsive-dialog"
      append-to-body
    >
      <div v-loading="urlLoading" class="url-dialog-body">
        <el-alert type="info" :closable="false" show-icon class="url-alert">
          地址内含短期票据（非长期 key），到期或 manager
          重启后失效，需重新获取。复制即用，等同于一条 curl 下载地址。
        </el-alert>
        <div class="url-label">完整下载地址</div>
        <el-input v-model="downloadURL" readonly type="textarea" :rows="3" resize="none"></el-input>
        <div v-if="urlExpiresIn" class="url-meta">有效期 {{ urlExpiresIn }}</div>
      </div>
      <template #footer>
        <span class="dialog-footer">
          <el-button @click="urlDialog = false">关闭</el-button>
          <el-button type="primary" :disabled="!downloadURL" @click="onCopyURL">复制地址</el-button>
        </span>
      </template>
    </el-dialog>
  </component>
</template>

<script setup>
import { ref, reactive, computed, watch, nextTick, onMounted } from 'vue'
import { Plus, MagicStick } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, ElLoading, ElDialog } from 'element-plus'
import {
  getMCPKeys,
  addMCPKey,
  updateMCPKey,
  deleteMCPKey,
  reissueMCPKeyTicket,
  getMCPKeyDownloadURL,
  getMCPDefaultCDPHTTP,
  setMCPDefaultCDPHTTP,
  getMCPTicketTTL,
  setMCPTicketTTL,
  getMapServices,
  setMapServices
} from '@/api'
import { useBreakpoint } from '@/utils/useBreakpoint'

const { isMobile } = useBreakpoint()

const props = defineProps({
  modelValue: {
    type: Boolean,
    default: false
  },
  inline: {
    type: Boolean,
    default: false
  }
})

const dialogBindings = computed(() =>
  props.inline
    ? {}
    : {
        modelValue: visible.value,
        'onUpdate:modelValue': (v) => {
          visible.value = v
          emit('update:modelValue', v)
        },
        title: 'MCP Key 管理',
        width: 800,
        beforeClose: handleClose
      }
)

const emit = defineEmits(['update:modelValue'])

const visible = ref(false)
const loading = ref(false)
const list = ref([])

const defaultHTTP = ref('')
const envHttp = ref('')
const envShadowed = ref(false)
const defaultHTTPLoading = ref(false)

const ticketTTL = ref('')
const ttlEnvTtl = ref('')
const ttlEnvShadowed = ref(false)
const ticketEffective = ref('')
const ttlSource = ref('')
const ticketTTLLoading = ref(false)
const ttlSourceText = computed(
  () =>
    ({
      backend: '后台设置',
      env: '环境变量',
      default: '默认值'
    })[ttlSource.value] || '默认'
)

const mapTileURL = ref('')
const mapGeocodeURL = ref('')
const mapGeocodeOff = ref(false)
const defaultTileURL = ref('')
const defaultGeoURL = ref('')
const mapLoading = ref(false)

const formDialog = ref(false)
const formRef = ref(null)
const form = reactive({})

const urlDialog = ref(false)
const urlLoading = ref(false)
const downloadURL = ref('')
const urlExpiresIn = ref('')

const rules = computed(() => ({
  name: [{ required: true, message: '请输入配置名', trigger: 'blur' }],
  key: form._id ? [] : [{ required: true, message: '请输入 MCP key', trigger: 'blur' }]
}))

watch(
  () => props.modelValue,
  (val) => {
    visible.value = val
    if (val) {
      fetchList()
      fetchDefaultHTTP()
      fetchTicketTTL()
      fetchMapServices()
    }
  }
)

const handleClose = () => {
  emit('update:modelValue', false)
}

onMounted(() => {
  if (props.inline) {
    fetchList()
    fetchDefaultHTTP()
    fetchTicketTTL()
    fetchMapServices()
  }
})

const fetchTicketTTL = async () => {
  try {
    const res = await getMCPTicketTTL()
    if (res) {
      ticketTTL.value = res.ticketTtl || ''
      ttlEnvTtl.value = res.envTtl || ''
      ttlEnvShadowed.value = !!res.envShadowed
      ticketEffective.value = res.effective || ''
      ttlSource.value = res.source || ''
    }
  } catch (err) {
    console.error(err)
  }
}

const onSaveTicketTTL = async () => {
  ticketTTLLoading.value = true
  try {
    await setMCPTicketTTL(ticketTTL.value)
    ElMessage.success('票据有效期已保存')
    await fetchTicketTTL()
  } catch (err) {
    if (!err?.silent) ElMessage.error('保存失败：' + (err?.message || err))
  } finally {
    ticketTTLLoading.value = false
  }
}

const fetchMapServices = async () => {
  try {
    const res = await getMapServices()
    if (res) {
      defaultTileURL.value = res.defaultTileUrl || ''
      defaultGeoURL.value = res.defaultGeoUrl || ''
      mapTileURL.value = res.tileUrl || ''
      mapGeocodeURL.value = res.geocodeUrl || ''
      mapGeocodeOff.value = !res.geocodeEnabled
    }
  } catch (err) {
    console.error(err)
  }
}

const onSaveMapServices = async () => {
  mapLoading.value = true
  try {
    await setMapServices({
      tileUrl: mapTileURL.value,
      geocodeUrl: mapGeocodeURL.value,
      geocodeOff: mapGeocodeOff.value
    })
    ElMessage.success('地图服务配置已保存')
    await fetchMapServices()
    // 让已打开的地图组件用上最新配置，下次打开即生效。
    const { loadMapConfig } = await import('@/utils/mapPicker')
    await loadMapConfig()
  } catch (err) {
    if (!err?.silent) ElMessage.error('保存失败：' + (err?.message || err))
  } finally {
    mapLoading.value = false
  }
}

const fetchDefaultHTTP = async () => {
  try {
    const res = await getMCPDefaultCDPHTTP()
    if (res) {
      defaultHTTP.value = res.defaultHttp || ''
      envHttp.value = res.envHttp || ''
      envShadowed.value = !!res.envShadowed
    }
  } catch (err) {
    console.error(err)
  }
}

const onSaveDefaultHTTP = async () => {
  defaultHTTPLoading.value = true
  try {
    await setMCPDefaultCDPHTTP(defaultHTTP.value)
    ElMessage.success('全局默认地址已保存')
    await fetchDefaultHTTP()
  } catch (err) {
    if (!err?.silent) ElMessage.error('保存失败：' + (err?.message || err))
  } finally {
    defaultHTTPLoading.value = false
  }
}

const fetchList = async () => {
  loading.value = true
  try {
    const res = await getMCPKeys()
    if (res) {
      list.value = res.dbKeys || []
    }
  } catch (err) {
    console.error(err)
  }
  loading.value = false
}

const onAddClick = () => {
  Object.assign(form, {
    _id: undefined,
    key: '',
    groupName: '',
    name: '',
    slug: '',
    cdpHttp: '',
    autoLaunch: false
  })
  formDialog.value = true
  nextTick(() => {
    formRef.value && formRef.value.clearValidate()
  })
}

const onEditClick = (row) => {
  Object.assign(form, {
    _id: row._id,
    key: '',
    groupName: row.groupName,
    name: row.name,
    slug: row.slug,
    cdpHttp: row.cdpHttp || '',
    autoLaunch: !!row.autoLaunch
  })
  formDialog.value = true
  nextTick(() => {
    formRef.value && formRef.value.clearValidate()
  })
}

const onFormCancel = () => {
  formDialog.value = false
}

const onGenerateKey = () => {
  const bytes = new Uint8Array(32)
  crypto.getRandomValues(bytes)
  form.key = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  formRef.value && formRef.value.clearValidate('key')
}

const onFormConfirm = async () => {
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (!valid) return
    const loadingInstance = ElLoading.service({ fullscreen: true })
    try {
      const payload = {
        groupName: form.groupName,
        name: form.name,
        slug: form.slug,
        cdpHttp: form.cdpHttp,
        autoLaunch: !!form.autoLaunch
      }
      if (form._id) {
        payload.id = form._id
        if (form.key) payload.key = form.key
        await updateMCPKey(payload)
        ElMessage.success('编辑成功')
      } else {
        payload.key = form.key
        await addMCPKey(payload)
        ElMessage.success('添加成功')
      }
      formDialog.value = false
      fetchList()
    } catch (err) {
      if (!err?.silent)
        ElMessage.error((form._id ? '编辑失败：' : '添加失败：') + (err?.message || err))
    } finally {
      loadingInstance.close()
    }
  })
}

const onDownloadUrlClick = async (row) => {
  urlDialog.value = true
  downloadURL.value = ''
  urlExpiresIn.value = ''
  urlLoading.value = true
  try {
    const res = await getMCPKeyDownloadURL(row._id)
    downloadURL.value = res?.url || ''
    urlExpiresIn.value = res?.expiresIn || ''
  } catch (err) {
    if (!err?.silent) ElMessage.error('获取下载地址失败：' + (err?.message || err))
  } finally {
    urlLoading.value = false
  }
}

const onCopyURL = async () => {
  if (!downloadURL.value) return
  try {
    await navigator.clipboard.writeText(downloadURL.value)
    ElMessage.success('下载地址已复制')
  } catch (e) {
    ElMessage.warning('自动复制失败，请手动选中上方地址复制')
  }
}

const onReissueClick = async (row) => {
  const loadingInstance = ElLoading.service({ fullscreen: true, text: '正在签发新票据...' })
  try {
    const { blob, filename } = await reissueMCPKeyTicket(row._id)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
    ElMessage.success('新票据脚本已下载，原脚本在到期或重启后失效')
  } catch (err) {
    if (!err?.silent) ElMessage.error('续期失败：' + (err?.message || err))
  } finally {
    loadingInstance.close()
  }
}

const onDeleteClick = (row) => {
  ElMessageBox.confirm('是否删除该 key？删除后对应绑定立即失效。', '提示', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning'
  })
    .then(async () => {
      try {
        await deleteMCPKey(row._id)
        ElMessage.success('删除成功')
        fetchList()
      } catch (err) {
        if (!err?.silent) ElMessage.error('删除失败')
      }
    })
    .catch(() => {})
}
</script>

<style lang="scss" scoped>
.key-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.key-tip {
  flex: 1 1 320px;
  min-width: 0;
}
.default-http-panel {
  margin-top: 12px;
  padding: 12px 14px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  background: var(--el-fill-color-lighter);
  .dh-row {
    display: flex;
    align-items: flex-start;
    gap: 16px;
    flex-wrap: wrap;
  }
  .dh-info {
    flex: 1 1 220px;
    min-width: 0;
  }
  .dh-label {
    font-size: 14px;
    font-weight: 600;
  }
  .dh-tip {
    margin-top: 4px;
    color: $text-color2;
    font-size: 12px;
    line-height: 1.5;
  }
  .dh-controls {
    display: flex;
    gap: 8px;
    flex: 0 1 420px;
    min-width: 240px;
  }
  .dh-env {
    margin-top: 10px;
    color: $text-color2;
    font-size: 12px;
    line-height: 1.5;
  }
  .ttl-row,
  .map-row {
    margin-top: 14px;
    padding-top: 14px;
    border-top: 1px solid var(--el-border-color-lighter);
  }
  .map-fields {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-top: 10px;
  }
  .map-field {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .mf-label {
    flex: 0 0 96px;
    font-size: 13px;
    color: $text-color2;
  }
  .map-field .el-input {
    flex: 1 1 260px;
    min-width: 0;
  }
  .map-actions {
    justify-content: space-between;
  }
}
.key-table-wrap {
  height: min(386px, 46vh);
  margin-top: 15px;
  overflow: hidden;
}
.key-table {
  width: 100%;
  height: 100%;
}
.form-tip {
  margin-top: 4px;
  color: $text-color2;
  font-size: 12px;
  line-height: 1.5;
}
.url-dialog-body {
  .url-alert {
    margin-bottom: 16px;
  }
  .url-label {
    margin-bottom: 8px;
    font-size: 13px;
    font-weight: 600;
  }
  .url-meta {
    margin-top: 8px;
    color: $text-color2;
    font-size: 12px;
  }
}
.delete {
  color: $red-color;
}

@media (max-width: 767px) {
  .key-header .el-button {
    width: 100%;
  }
  .key-table-wrap {
    height: min(386px, 40vh);
  }
}
</style>
