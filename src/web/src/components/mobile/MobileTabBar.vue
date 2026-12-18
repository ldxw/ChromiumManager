<template>
  <nav class="mobile-tabbar">
    <div
      v-for="tab in tabs"
      :key="tab.key"
      class="mobile-tabbar-item"
      :class="{ active: active === tab.key }"
      @click="$emit('update:active', tab.key)"
    >
      <el-icon class="mobile-tabbar-icon"><component :is="tab.icon" /></el-icon>
      <span class="mobile-tabbar-label">{{ tab.label }}</span>
    </div>
  </nav>
</template>

<script setup>
import { computed, inject, reactive } from 'vue'
import { Setting, Folder, Connection, User } from '@element-plus/icons-vue'

defineProps({
  active: {
    type: String,
    default: 'config'
  }
})
defineEmits(['update:active'])

const features = inject('features', reactive({ mcp: true, key: true }))

const allTabs = [
  { key: 'config', label: '配置', icon: Setting },
  { key: 'group', label: '分组', icon: Folder },
  { key: 'proxy', label: '代理', icon: Connection },
  { key: 'mine', label: '我的', icon: User }
]

const tabs = computed(() =>
  allTabs.filter((t) => t.key !== 'mine' || features.key)
)
</script>

<style lang="scss" scoped>
.mobile-tabbar {
  // 作为 flex 子项参与布局，不覆盖滚动区，避免固定遮挡底部按钮。
  flex: 0 0 auto;
  z-index: 100;
  display: flex;
  align-items: stretch;
  height: calc(56px + env(safe-area-inset-bottom));
  padding-bottom: env(safe-area-inset-bottom);
  box-sizing: border-box;
  background-color: $white-color;
  border-top: $border1;
}

.mobile-tabbar-item {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  color: $text-color2;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;

  &.active {
    color: $blue-color;
  }
}

.mobile-tabbar-icon {
  font-size: 22px;
}

.mobile-tabbar-label {
  font-size: 11px;
  line-height: 1;
}
</style>
