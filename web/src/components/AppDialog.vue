<script setup>
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { X } from '@lucide/vue'

const props = defineProps({
  title: { type: String, required: true },
  busy: Boolean,
})
const emit = defineEmits(['close'])
const dialog = ref(null)
const titleId = useId()

function requestClose() {
  if (!props.busy) emit('close')
}

onMounted(() => dialog.value.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>

<template>
  <dialog ref="dialog" class="dialog" :aria-labelledby="titleId" @cancel.prevent="requestClose" @click.self="requestClose">
    <div class="dialog-content">
      <button type="button" class="icon-button close" aria-label="关闭" :disabled="busy" @click="requestClose">
        <X :size="18" />
      </button>
      <span v-if="$slots.icon" class="modal-icon"><slot name="icon" /></span>
      <h2 :id="titleId">{{ title }}</h2>
      <slot />
      <div v-if="$slots.actions" class="dialog-actions"><slot name="actions" /></div>
    </div>
  </dialog>
</template>
