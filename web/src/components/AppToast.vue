<script setup>
import { watch } from 'vue'
import { CircleAlert, CircleCheck, X } from '@lucide/vue'

const props = defineProps({ notice: Object })
const emit = defineEmits(['dismiss'])

watch(() => props.notice, (notice, _, onCleanup) => {
  if (!notice) return
  const timer = window.setTimeout(() => emit('dismiss'), 4000)
  onCleanup(() => window.clearTimeout(timer))
}, { immediate: true })
</script>

<template>
  <Teleport to="body">
    <div class="toast-viewport">
      <Transition name="toast">
        <div v-if="notice" class="toast" :class="notice.tone">
          <CircleAlert v-if="notice.tone === 'warning'" :size="17" aria-hidden="true" />
          <CircleCheck v-else :size="17" aria-hidden="true" />
          <span :role="notice.tone === 'warning' ? 'alert' : 'status'">{{ notice.message }}</span>
          <button type="button" class="icon-button" aria-label="关闭通知" @click="emit('dismiss')"><X :size="14" /></button>
        </div>
      </Transition>
    </div>
  </Teleport>
</template>
