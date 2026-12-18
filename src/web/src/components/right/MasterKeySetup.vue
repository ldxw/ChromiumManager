<template>
  <component
    :is="props.inline ? 'div' : ElDialog"
    v-bind="dialogBindings"
    class="responsive-dialog"
    :class="props.inline ? 'inline-panel' : ''"
  >
    <el-alert type="info" :closable="false" show-icon class="mk-tip">
      主密钥用于加密后台添加的 MCP key。一键生成会同时写入主文件和 .bak 备份（权限
      0600），每次启动自动读取，无需在启动参数里配置任何环境变量。主文件误删时会自动从备份恢复；两份都丢了才需要强制重建，但那样原有加密
      key 会全部作废、需重新添加。
    </el-alert>

    <div v-loading="loading" class="mk-body">
      <el-descriptions :column="1" border class="mk-desc">
        <el-descriptions-item label="状态">
          <el-tag :type="status.configured ? 'success' : 'danger'" size="small">
            {{ status.configured ? '已初始化' : '未初始化' }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="来源">{{ sourceText }}</el-descriptions-item>
        <el-descriptions-item label="指纹">
          <span class="mk-mono">{{ status.fingerprint || '—' }}</span>
          <span class="mk-hint">（用于识别当前密钥，不是密钥本身）</span>
        </el-descriptions-item>
        <el-descriptions-item label="依赖 key 数">
          {{ status.dbCipherCount ?? '—' }}
        </el-descriptions-item>
        <el-descriptions-item label="主文件">
          <span class="mk-mono">{{ status.defaultPath || '—' }}</span>
          <el-tag :type="status.fileExists ? 'success' : 'info'" size="small" class="mk-file-tag">
            {{ status.fileExists ? '存在' : '缺失' }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="备份文件">
          <span class="mk-mono">{{ status.defaultPath ? status.defaultPath + '.bak' : '—' }}</span>
          <el-tag
            :type="status.backupExists ? 'success' : 'warning'"
            size="small"
            class="mk-file-tag"
          >
            {{ status.backupExists ? '存在' : '缺失' }}
          </el-tag>
        </el-descriptions-item>
      </el-descriptions>

      <el-alert
        v-if="status.envManaged"
        type="warning"
        :closable="false"
        show-icon
        class="mk-state-alert"
        title="当前主密钥由环境变量托管"
        description="属手动管理。要改由本页托管，请先从启动参数移除相关环境变量并重启，且库中无加密 key 时才能初始化。"
      ></el-alert>
      <el-alert
        v-else-if="!status.configured && status.dbCipherCount > 0"
        type="error"
        :closable="false"
        show-icon
        class="mk-state-alert"
        title="主密钥丢失，库中加密 key 已无法解开"
        :description="
          (status.blockedReason || status.message) +
          ' 主文件误删会自动从 .bak 恢复；若主文件和备份都已丢失，才可在下方强制重建——但所有加密 key 将作废，需要逐一重新添加。'
        "
      ></el-alert>
      <el-alert
        v-else-if="status.configured && (status.source === 'file' || status.source === 'backup')"
        type="success"
        :closable="false"
        show-icon
        class="mk-state-alert"
        title="主密钥已就绪"
        :description="
          status.source === 'backup'
            ? '主文件缺失，已从 .bak 备份临时恢复。建议检查数据目录权限，确保备份可写。'
            : '重启后自动读取，无需环境变量。主文件与 .bak 备份请一并保管好。'
        "
      ></el-alert>
      <el-alert
        v-else-if="status.blockedReason"
        type="warning"
        :closable="false"
        show-icon
        class="mk-state-alert"
        :description="status.blockedReason"
      ></el-alert>

      <div class="mk-actions">
        <el-button type="primary" :disabled="!status.canInitialize" @click="onInitClick">
          一键生成主密钥
        </el-button>
        <el-button type="danger" plain :disabled="!status.canRebuild" @click="onRebuildClick">
          强制重建主密钥
        </el-button>
        <span
          v-if="!status.canInitialize && !status.canRebuild && !status.configured"
          class="mk-hint"
        >
          {{ status.blockedReason }}
        </span>
      </div>
    </div>
  </component>
</template>

<script setup>
import { ref, reactive, computed, watch, onMounted } from 'vue'
import { ElMessage, ElMessageBox, ElLoading, ElDialog } from 'element-plus'
import { getMCPEncKeyStatus, initMCPEncKey, rebuildMCPEncKey } from '@/api'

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
const emit = defineEmits(['update:modelValue'])

const dialogBindings = computed(() =>
  props.inline
    ? {}
    : {
        modelValue: visible.value,
        'onUpdate:modelValue': (v) => {
          visible.value = v
          emit('update:modelValue', v)
        },
        title: '加密主密钥',
        width: 640,
        beforeClose: handleClose
      }
)

onMounted(() => {
  if (props.inline) fetchStatus()
})

const visible = ref(false)
const loading = ref(false)
const status = reactive({
  configured: false,
  source: 'none',
  envManaged: false,
  fingerprint: '',
  dbCipherCount: 0,
  fileExists: false,
  backupExists: false,
  defaultPath: '',
  canInitialize: false,
  canRebuild: false,
  blockedReason: '',
  message: ''
})

const sourceText = computed(() => {
  switch (status.source) {
    case 'env':
      return '环境变量 MCP_KEY_ENC_KEY'
    case 'envfile':
      return '环境变量 MCP_KEY_ENC_KEY_FILE 指向的文件'
    case 'file':
      return '数据目录密钥文件'
    case 'backup':
      return '数据目录 .bak 备份（主文件缺失时自动恢复）'
    default:
      return '—'
  }
})

watch(
  () => props.modelValue,
  (val) => {
    visible.value = val
    if (val) fetchStatus()
  }
)

const handleClose = () => emit('update:modelValue', false)

const fetchStatus = async () => {
  loading.value = true
  try {
    const res = await getMCPEncKeyStatus()
    if (res) Object.assign(status, res)
  } catch (err) {
    if (!err?.silent) ElMessage.error('读取状态失败：' + (err?.message || err))
  }
  loading.value = false
}

const onInitClick = () => {
  ElMessageBox.confirm(
    '生成后主密钥会同时写入数据目录的主文件和 .bak 备份（权限 0600），此后每次启动自动读取，无需环境变量。主文件误删会自动从备份恢复；两份都丢失时所有加密 key 将无法恢复，只能强制重建。是否继续？',
    '初始化加密主密钥',
    { confirmButtonText: '确认生成', cancelButtonText: '取消', type: 'warning' }
  )
    .then(async () => {
      const loadingInstance = ElLoading.service({ fullscreen: true, text: '正在生成主密钥...' })
      try {
        const res = await initMCPEncKey()
        ElMessage.success(res?.message || '主密钥已初始化')
        fetchStatus()
      } catch (err) {
        if (!err?.silent) ElMessage.error('初始化失败：' + (err?.message || err))
      } finally {
        loadingInstance.close()
      }
    })
    .catch(() => {})
}

const onRebuildClick = () => {
  ElMessageBox.confirm(
    '强制重建会清除所有已加密的 MCP key，并生成一把全新的主密钥，同时重写主文件和 .bak 备份。原有加密 key 将永久失效、无法恢复，必须逐一重新添加；请确认主文件和备份都已无法找回。是否继续？',
    '强制重建加密主密钥',
    { confirmButtonText: '确认重建', cancelButtonText: '取消', type: 'error' }
  )
    .then(async () => {
      const loadingInstance = ElLoading.service({ fullscreen: true, text: '正在重建主密钥...' })
      try {
        const res = await rebuildMCPEncKey()
        ElMessage.success(res?.message || '主密钥已重建，请重新添加加密 key')
        fetchStatus()
      } catch (err) {
        if (!err?.silent) ElMessage.error('重建失败：' + (err?.message || err))
      } finally {
        loadingInstance.close()
      }
    })
    .catch(() => {})
}
</script>

<style lang="scss" scoped>
.mk-tip {
  margin-bottom: 16px;
}
.mk-body {
  min-height: 120px;
}
.mk-desc {
  font-size: 13px;
}
.mk-mono {
  font-family: monospace;
  word-break: break-all;
}
.mk-file-tag {
  margin-left: 8px;
}
.mk-hint {
  color: $text-color2;
  font-size: 12px;
}
.mk-state-alert {
  margin-top: 14px;
}
.mk-actions {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 18px;
}
</style>
