<template>
  <component :is="props.inline ? 'div' : ElDialog" v-bind="dialogBindings" class="responsive-dialog" :class="props.inline ? 'inline-panel' : ''">
    <div class="key-header">
      <el-alert type="info" :closable="false" show-icon class="key-tip">
        每个 key 对应一个独立配置，外部使用方只能操作自己那一个。key 以 AES-GCM 加密存储，列表只显示脱敏前缀。
      </el-alert>
      <el-button type="primary" :icon="Plus" @click="onAddClick">添加 Key</el-button>
    </div>

    <div class="key-table-wrap">
      <el-table v-loading="loading" :data="list" class="key-table" highlight-current-row stripe>
        <el-table-column prop="maskedKey" label="Key" width="120" show-overflow-tooltip></el-table-column>
        <el-table-column prop="groupName" label="分组" width="110" show-overflow-tooltip></el-table-column>
        <el-table-column prop="name" label="配置名" show-overflow-tooltip></el-table-column>
        <el-table-column prop="slug" label="下载后缀" width="120" show-overflow-tooltip></el-table-column>
        <el-table-column prop="source" label="来源" width="70" align="center"></el-table-column>
        <el-table-column label="操作" :width="isMobile ? 200 : 220" :fixed="isMobile ? false : 'right'">
          <template #default="scope">
            <el-button size="small" type="primary" plain @click.stop="onReissueClick(scope.row)">续期</el-button>
            <el-button size="small" @click.stop="onEditClick(scope.row)">编辑</el-button>
            <el-button size="small" class="delete" @click.stop="onDeleteClick(scope.row)">删除</el-button>
          </template>
        </el-table-column>
        <template #empty>
          <el-empty description="暂无数据"></el-empty>
        </template>
      </el-table>
    </div>

    <div v-if="envBindingCount > 0" class="env-hint">
      另有 {{ envBindingCount }} 个来自环境变量 MCP_KEYS 的绑定，需在容器启动参数里修改。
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
          ></el-input>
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
      </el-form>
      <template #footer>
        <span class="dialog-footer">
          <el-button @click="onFormCancel">取消</el-button>
          <el-button type="primary" @click="onFormConfirm">确定</el-button>
        </span>
      </template>
    </el-dialog>
  </component>
</template>

<script setup>
import { ref, reactive, computed, watch, nextTick, onMounted } from 'vue'
import { Plus } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, ElLoading, ElDialog } from 'element-plus'
import { getMCPKeys, addMCPKey, updateMCPKey, deleteMCPKey, reissueMCPKeyTicket } from '@/api'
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
const envBindingCount = ref(0)

const formDialog = ref(false)
const formRef = ref(null)
const form = reactive({})

const rules = computed(() => ({
  name: [{ required: true, message: '请输入配置名', trigger: 'blur' }],
  key: form._id ? [] : [{ required: true, message: '请输入 MCP key', trigger: 'blur' }]
}))

watch(
  () => props.modelValue,
  (val) => {
    visible.value = val
    if (val) fetchList()
  }
)

const handleClose = () => {
  emit('update:modelValue', false)
}

onMounted(() => {
  if (props.inline) fetchList()
})

const fetchList = async () => {
  loading.value = true
  try {
    const res = await getMCPKeys()
    if (res) {
      list.value = res.dbKeys || []
      envBindingCount.value = res.envBindingCount || 0
    }
  } catch (err) {
    console.error(err)
  }
  loading.value = false
}

const onAddClick = () => {
  Object.assign(form, { _id: undefined, key: '', groupName: '', name: '', slug: '' })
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
    slug: row.slug
  })
  formDialog.value = true
  nextTick(() => {
    formRef.value && formRef.value.clearValidate()
  })
}

const onFormCancel = () => {
  formDialog.value = false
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
        slug: form.slug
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

const onReissueClick = async (row) => {
  // env 来源的 key 只在进程启动时从环境变量读取，DB 里没有密文，无法在此续期。
  if (row.source !== 'db') {
    ElMessage.info('环境变量来源的 key 需在容器启动参数里更新票据')
    return
  }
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
.key-table-wrap {
  height: min(386px, 46vh);
  margin-top: 15px;
  overflow: hidden;
}
.key-table {
  width: 100%;
  height: 100%;
}
.env-hint {
  margin-top: 12px;
  color: $text-color2;
  font-size: 13px;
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
