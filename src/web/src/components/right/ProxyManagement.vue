<template>
  <component
    :is="props.inline ? 'div' : ElDialog"
    v-bind="dialogBindings"
    class="responsive-dialog"
    :class="props.inline ? 'inline-panel' : ''"
  >
    <div class="proxy-header">
      <el-input
        v-model="keyword"
        placeholder="名称 / IP / 语言 / 时区"
        clearable
        class="proxy-search"
        @keydown.enter="onSearchClick"
        @clear="onSearchClick"
      >
        <template #append>
          <el-button :icon="Search" @click="onSearchClick"></el-button>
        </template>
      </el-input>
      <el-button type="primary" :icon="Plus" @click="onAddClick">添加代理</el-button>
    </div>

    <div class="proxy-table-wrap">
      <el-table
        v-loading="loading"
        :data="list"
        class="proxy-table"
        highlight-current-row
        stripe
        @row-click="onSelectClick"
      >
        <el-table-column
          prop="name"
          label="代理名称"
          width="auto"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column
          v-if="!isTablet"
          prop="ip"
          label="IP"
          width="120"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column
          v-if="!isCompact"
          prop="lang"
          label="语言"
          width="80"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column
          v-if="!isCompact"
          prop="timezone"
          label="时区"
          width="140"
          show-overflow-tooltip
        ></el-table-column>
        <el-table-column v-if="!isMobile" label="位置" width="60" align="center">
          <template #default="scope">
            <el-icon
              v-if="scope.row.location"
              class="location-icon"
              @click.stop="viewMapLocation(scope.row.location)"
            >
              <Location />
            </el-icon>
          </template>
        </el-table-column>
        <el-table-column
          :fixed="isMobile ? false : 'right'"
          label="操作"
          :width="isMobile ? 176 : 200"
        >
          <template #default="scope">
            <el-button
              size="small"
              :loading="testingId === scope.row._id"
              @click.stop="onTestClick(scope.row)"
            >
              检测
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

    <el-pagination
      v-model:current-page="page.current"
      v-model:page-size="page.size"
      :total="page.total"
      layout="total, prev, pager, next"
      class="proxy-pagination"
      @current-change="handleCurrentChange"
    ></el-pagination>

    <DataPlaneManagement />

    <!-- Form for Add/Edit Proxy -->
    <el-dialog
      v-model="formDialog"
      :title="form._id ? '编辑代理' : '添加代理'"
      width="650"
      class="responsive-dialog"
      append-to-body
      :before-close="onFormCancel"
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto">
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item label="代理名称" prop="name">
              <el-input v-model="form.name" placeholder="请输入代理名称"></el-input>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item prop="url">
              <template #label>
                <span class="label-with-help">
                  代理地址
                  <el-tooltip placement="top" effect="dark" trigger="click" :show-after="0">
                    <template #content>
                      <div class="proxy-scheme-tip">
                        <p>
                          <b>标准协议：</b>
                          http、https、socks4、socks4a、socks5、socks5h，可直接用。
                        </p>
                        <p>
                          <b>加密协议：</b>
                          ss、vmess、vless、trojan、hysteria2、hy2、tuic，需先在下方「数据面」安装
                          sing-box / Xray，否则只能保存、启动时会提示先安装。
                        </p>
                      </div>
                    </template>
                    <el-icon class="help-icon"><QuestionFilled /></el-icon>
                  </el-tooltip>
                </span>
              </template>
              <el-input
                v-model="form.url"
                placeholder="如 http://127.0.0.1:7890 或 socks5://user:pass@host:1080"
              ></el-input>
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item label="语言">
              <el-select
                v-model="form.lang"
                filterable
                clearable
                placeholder="请选择语言"
                style="width: 100%"
              >
                <el-option
                  v-for="lang in languages"
                  :key="lang"
                  :label="lang"
                  :value="lang"
                ></el-option>
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item label="时区">
              <el-select
                v-model="form.timezone"
                filterable
                clearable
                :fit-input-width="true"
                placeholder="请选择时区"
                style="width: 100%"
              >
                <el-option v-for="tz in timezones" :key="tz" :label="tz" :value="tz"></el-option>
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item label="位置" prop="location">
              <el-input v-model="form.location" placeholder="请输入或选择位置">
                <template #suffix>
                  <el-icon class="location-pick-icon" @click.stop="onPickLocation">
                    <Location />
                  </el-icon>
                </template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>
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
import { Plus, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox, ElLoading, ElDialog } from 'element-plus'
import { getProxies, getProxy, addProxy, updateProxy, deleteProxy, testProxy } from '@/api'
import { languages, timezones } from '@/utils/constants'
import { openMapPicker, viewMapLocation } from '@/utils/mapPicker'
import { Location, QuestionFilled } from '@element-plus/icons-vue'
import { useBreakpoint } from '@/utils/useBreakpoint'
import DataPlaneManagement from './DataPlaneManagement.vue'

const { isMobile, isTablet, isCompact } = useBreakpoint()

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
        title: '代理列表',
        width: 800,
        beforeClose: handleClose
      }
)

const emit = defineEmits(['update:modelValue', 'change', 'select'])

const visible = ref(false)
const loading = ref(false)
const testingId = ref('')
const list = ref([])
const page = reactive({ current: 1, size: 8, total: 0 })
const keyword = ref('')

const formDialog = ref(false)
const formRef = ref(null)
const form = reactive({})
const rules = {
  name: [{ required: true, message: '请输入代理名称', trigger: 'blur' }],
  url: [
    { required: true, message: '请输入代理地址', trigger: 'blur' },
    {
      validator: (rule, value, callback) => {
        // 标准代理要求 host:port，加密协议（ss/vmess 等）载荷是 base64/JSON，
        // 只校验 scheme + 非空载荷，具体结构交给数据面阶段处理
        const pattern =
          /^(https?|socks4a?|socks5h?|ss|vmess|vless|trojan|hysteria2|hy2|tuic):\/\/.+/
        if (value && !pattern.test(value)) {
          callback(new Error('代理地址格式不正确'))
        } else {
          callback()
        }
      },
      trigger: 'blur'
    }
  ]
}

watch(
  () => props.modelValue,
  (val) => {
    visible.value = val
    if (val) {
      keyword.value = ''
      page.current = 1
      fetchList()
    }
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
    const res = await getProxies({
      page: page.current,
      pageSize: page.size,
      keyword: keyword.value
    })
    if (res) {
      list.value = res.list || []
      page.total = res.total || 0
    }
  } catch (err) {
    console.error(err)
  }
  loading.value = false
}

const handleCurrentChange = (val) => {
  page.current = val
  fetchList()
}

const onSearchClick = () => {
  page.current = 1
  fetchList()
}

const onAddClick = () => {
  Object.assign(form, { _id: undefined, name: '', url: '', lang: '', timezone: '', location: '' })
  formDialog.value = true
  nextTick(() => {
    formRef.value && formRef.value.clearValidate()
  })
}

const onEditClick = async (row) => {
  try {
    const data = await getProxy(row._id)
    Object.assign(form, data)
    formDialog.value = true
    nextTick(() => {
      formRef.value && formRef.value.clearValidate()
    })
  } catch (err) {
    if (!err?.silent) ElMessage.error('获取失败: ' + (err?.message || err))
  }
}

const onFormCancel = () => {
  formDialog.value = false
}

const onPickLocation = async () => {
  const loc = await openMapPicker(form.location || '')
  if (loc) form.location = loc
}

const onSelectClick = (row) => {
  emit('select', row._id)
  emit('update:modelValue', false)
}

const onFormConfirm = async () => {
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (valid) {
      const loadingInstance = ElLoading.service({ fullscreen: true })
      try {
        if (form._id) {
          await updateProxy(form)
          ElMessage.success('编辑成功')
        } else {
          await addProxy(form)
          ElMessage.success('添加成功')
        }
        formDialog.value = false
        fetchList()
        emit('change')
      } catch (err) {
        if (!err?.silent)
          ElMessage.error((form._id ? '编辑失败：' : '添加失败：') + (err?.message || err))
      } finally {
        loadingInstance.close()
      }
    }
  })
}

const onTestClick = async (row) => {
  testingId.value = row._id
  try {
    const res = await testProxy(row._id)
    const data = res || {}
    if (data.ok) {
      const geo = [data.lang, data.timezone].filter(Boolean).join(' / ')
      ElMessage.success(
        `检测通过 · 出口 IP ${data.ip || '未知'}${geo ? ' · ' + geo : ''} · 耗时 ${data.latencyMs ?? '?'} ms`
      )
      // 后端已把出口 IP、语言、时区、位置写回记录，刷新列表让这些列持久显示
      await fetchList()
      emit('change')
    } else {
      ElMessage.error('检测失败：' + (data.error || '未知错误'))
    }
  } catch (err) {
    if (!err?.silent) ElMessage.error('检测失败：' + (err?.message || err))
  } finally {
    testingId.value = ''
  }
}

const onDeleteClick = (row) => {
  ElMessageBox.confirm('是否删除该代理？', '提示', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning'
  })
    .then(async () => {
      try {
        await deleteProxy(row._id)
        ElMessage.success('删除成功')
        fetchList()
        emit('change')
      } catch (err) {
        if (!err?.silent) ElMessage.error('删除失败')
      }
    })
    .catch(() => {})
}
</script>

<style lang="scss">
.proxy-table {
  .el-table__body-wrapper .el-scrollbar__view {
    height: 100%;
  }
}
.proxy-scheme-tip {
  max-width: 320px;
  line-height: 1.6;
  font-size: 12px;

  p {
    margin: 0 0 6px;

    &:last-child {
      margin-bottom: 0;
    }
  }
}
</style>

<style lang="scss" scoped>
.proxy-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.proxy-search {
  width: 260px;
  max-width: 100%;
  min-width: 0;
  flex: 1 1 220px;
}
.proxy-table-wrap {
  height: min(386px, 46vh);
  margin-top: 15px;
  overflow: hidden;
}
.label-with-help {
  display: inline-flex;
  align-items: center;
  gap: 4px;

  .help-icon {
    color: var(--el-text-color-secondary);
    cursor: pointer;
    font-size: 14px;

    &:hover {
      color: var(--el-color-primary);
    }
  }
}
.proxy-table {
  width: 100%;
  height: 100%;
}
.proxy-pagination {
  padding: 15px 0 20px;
  justify-content: center;
  flex-wrap: wrap;
  row-gap: 6px;
}
.delete {
  color: $red-color;
}

@media (max-width: 767px) {
  .proxy-header {
    flex-wrap: wrap;

    .el-button {
      width: 100%;
    }
  }

  .proxy-search {
    width: 100%;
    flex: 1 1 100%;
  }

  .proxy-table-wrap {
    height: min(386px, 40vh);
  }

  .proxy-pagination {
    padding: 10px 0 14px;
  }
}
</style>
