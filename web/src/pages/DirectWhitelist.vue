<script setup>
import { onMounted, ref } from 'vue'
import { Pencil, Plus, Power, ShieldCheck, Trash2 } from '@lucide/vue'
import AppDialog from '../components/AppDialog.vue'
import { useManagedRecords } from '../managedRecords.js'

const emit = defineEmits(['notify'])
const { data, busy, loadError, load, update } = useManagedRecords('/api/direct-whitelist', '白名单', (...args) => emit('notify', ...args))
const actionError = ref('')
const form = ref(null)
const editing = ref('')
const removing = ref(null)

function openEditor(record) {
  actionError.value = ''
  editing.value = record?.target || ''
  form.value = { target: '', enabled: true, remark: '', ...record }
}

function confirmDelete(record) {
  actionError.value = ''
  removing.value = record
}

async function change(method, target, record, message) {
  if (busy.value) return
  actionError.value = ''
  try {
    await update(method, target, record)
    form.value = null
    removing.value = null
    emit('notify', message)
  } catch (error) {
    if (form.value || removing.value) actionError.value = error.message
    else emit('notify', error.message, 'warning')
  }
}

function save() {
  change(editing.value ? 'PUT' : 'POST', editing.value, form.value, editing.value ? '白名单已更新' : '白名单已添加')
}

function toggle(record) {
  change('PUT', record.target, { ...record, enabled: !record.enabled }, record.enabled ? '白名单已停用' : '白名单已启用')
}

onMounted(() => load())
defineExpose({ busy, load })
</script>

<template>
  <section class="panel connections managed-records" aria-labelledby="direct-whitelist-heading">
    <div class="panel-heading">
      <div>
        <h2 id="direct-whitelist-heading">直连白名单</h2>
        <p>已启用的目标走直连，适用于 Windows 远程桌面</p>
      </div>
      <button v-if="data?.editable" type="button" class="primary-button record-add" :disabled="busy" @click="openEditor()"><Plus :size="15" aria-hidden="true" /> 添加白名单</button>
      <span v-else-if="data?.configured" class="provider">只读</span>
    </div>
    <div class="table-scroll" tabindex="0" role="region" aria-label="白名单列表">
      <table>
        <thead><tr><th>IP / 域名</th><th class="record-status">状态</th><th v-if="data?.editable" class="record-actions right">操作</th></tr></thead>
        <tbody>
          <tr v-for="record in data?.records" :key="record.target">
            <td class="record-value">
              <strong>{{ record.target }}</strong>
              <small v-if="record.remark" class="record-remark">{{ record.remark }}</small>
            </td>
            <td><span class="health" :class="{ healthy: record.enabled }"><i class="dot"></i>{{ record.enabled ? '已启用' : '未启用' }}</span></td>
            <td v-if="data.editable" class="right">
              <div class="record-buttons">
                <button type="button" class="icon-button" :aria-label="`编辑 ${record.target}`" title="编辑" :disabled="busy" @click="openEditor(record)"><Pencil :size="14" /></button>
                <button type="button" class="icon-button" :aria-label="`${record.enabled ? '停用' : '启用'} ${record.target}`" :title="record.enabled ? '停用' : '启用'" :disabled="busy" @click="toggle(record)"><Power :size="15" /></button>
                <button type="button" class="icon-button record-delete" :aria-label="`删除 ${record.target}`" title="删除" :disabled="busy" @click="confirmDelete(record)"><Trash2 :size="14" /></button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="loadError" class="empty-state" role="alert">{{ loadError }}</div>
    <div v-else-if="!data" class="empty-state">正在读取白名单…</div>
    <div v-else-if="!data.configured" class="empty-state">软路由尚未配置白名单规则</div>
    <div v-else-if="!data.records.length" class="empty-state">暂无白名单目标</div>
    <div v-if="data?.records.length" class="connections-footer"><span class="connection-count mono">共 {{ data.records.length }} 条</span></div>
  </section>

  <AppDialog v-if="form" :title="editing ? '编辑白名单' : '添加白名单'" :busy="busy" @close="form = null">
    <template #icon><ShieldCheck :size="23" /></template>
    <form class="record-form" @submit.prevent="save">
      <label>目标 IP 或域名<input v-model.trim="form.target" placeholder="例如 192.168.8.5 或 desktop.example.com" maxlength="254" autocapitalize="none" spellcheck="false" required autofocus :disabled="busy"></label>
      <label>备注（选填）<input v-model.trim="form.remark" :disabled="busy"></label>
      <p>使用域名连接远程桌面时，Windows 的 DNS 查询需要经过软路由。</p>
      <label class="record-check"><input v-model="form.enabled" type="checkbox" :disabled="busy">启用直连</label>
      <p v-if="actionError" class="record-error" role="alert">{{ actionError }}</p>
      <div class="dialog-actions">
        <button type="button" class="subtle-button" :disabled="busy" @click="form = null">取消</button>
        <button type="submit" class="primary-button" :disabled="busy">{{ busy ? '正在保存…' : '保存' }}</button>
      </div>
    </form>
  </AppDialog>

  <AppDialog v-if="removing" title="删除白名单" :busy="busy" @close="removing = null">
    <template #icon><Trash2 :size="21" /></template>
    <p class="record-summary">删除 <strong>{{ removing.target }}</strong> 后，新连接按原有分流规则处理。</p>
    <p v-if="actionError" class="record-error" role="alert">{{ actionError }}</p>
    <template #actions>
      <button type="button" class="subtle-button" :disabled="busy" autofocus @click="removing = null">取消</button>
      <button type="button" class="primary-button record-confirm-delete" :disabled="busy" @click="change('DELETE', removing.target, null, '白名单已删除')">确认删除</button>
    </template>
  </AppDialog>
</template>
