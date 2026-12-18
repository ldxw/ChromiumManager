<template>
  <div class="mobile-shell">
    <header v-if="active !== 'config'" class="mobile-header">{{ currentTitle }}</header>
    <main class="mobile-main">
      <div v-show="active === 'config'" class="mobile-page">
        <RightIndex />
      </div>
      <div v-show="active === 'group'" class="mobile-page group-page">
        <div class="group-add-bar">
          <span>分组</span>
          <el-button type="primary" size="small" :icon="Plus" @click="groupRef?.onAddClick()">
            添加分组
          </el-button>
        </div>
        <div class="group-list-wrap">
          <LeftContent ref="groupRef" @select="onGroupSelect" />
        </div>
      </div>
      <div v-show="active === 'proxy'" class="mobile-page">
        <ProxyManagement inline />
      </div>
      <div v-show="active === 'mine' && features.key" class="mobile-page mine-page">
        <KeyManagement inline />
        <MasterKeySetup inline />
      </div>
    </main>
    <MobileTabBar v-model:active="active" />
  </div>
</template>

<script setup>
import { computed, inject, reactive, ref, watch } from 'vue'
import { Plus } from '@element-plus/icons-vue'

import RightIndex from '../right/RightIndex.vue'
import LeftContent from '../left/LeftContent.vue'
import ProxyManagement from '../right/ProxyManagement.vue'
import KeyManagement from '../right/KeyManagement.vue'
import MasterKeySetup from '../right/MasterKeySetup.vue'
import MobileTabBar from './MobileTabBar.vue'

const features = inject('features', reactive({ mcp: true, key: true }))
const active = ref('config')
const groupRef = ref(null)

// Windows 版没有「我的」页签，若开关关闭时正停在该页，切回配置页。
watch(
  features,
  (f) => {
    if (!f.key && active.value === 'mine') active.value = 'config'
  },
  { immediate: true }
)

const currentTitle = computed(() => {
  switch (active.value) {
    case 'group':
      return '分组管理'
    case 'proxy':
      return '代理管理'
    case 'mine':
      return '我的'
    default:
      return ''
  }
})

// LeftContent 内部已 updateActiveGroupId，切回配置页时 RightContent 的 watch 会按新分组刷新。
const onGroupSelect = () => {
  active.value = 'config'
}
</script>

<style lang="scss" scoped>
.mobile-shell {
  display: flex;
  flex-direction: column;
  height: 100%;
  overflow: hidden;
}

.mobile-header {
  flex: 0 0 52px;
  display: flex;
  align-items: center;
  padding: 0 16px;
  font-size: 18px;
  font-weight: 500;
  color: $text-color1;
  border-bottom: $border1;
  background-color: $white-color;
}

.mobile-main {
  position: relative;
  flex: 1;
  min-height: 0;
}

.mobile-page {
  position: absolute;
  inset: 0;
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  // 底部留出固定 TabBar（含安全区）的高度，避免最下方按钮被遮挡。
  padding-bottom: calc(56px + env(safe-area-inset-bottom));
  box-sizing: border-box;
}

.group-page {
  display: flex;
  flex-direction: column;

  .group-add-bar {
    flex: 0 0 52px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 16px;
    font-size: 16px;
    color: $text-color1;
    border-bottom: $border1;
    background-color: $white-color;
  }

  .group-list-wrap {
    flex: 1;
    min-height: 0;

    :deep(.content) {
      height: 100%;
    }
  }
}

.mine-page {
  // padding 简写会覆盖 .mobile-page 的 padding-bottom，这里重新留出 TabBar 高度。
  padding: 12px 12px calc(56px + env(safe-area-inset-bottom));
  display: flex;
  flex-direction: column;
  gap: 12px;

  :deep(.inline-panel) {
    background-color: $white-color;
    border-radius: 6px;
    border: $border1;
  }
}
</style>
