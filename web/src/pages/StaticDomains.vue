<script setup>
import { onMounted, ref } from 'vue'
import { Globe2, Pencil, Plus, Power, Trash2 } from '@lucide/vue'
import AppDialog from '../components/AppDialog.vue'

const emit = defineEmits(['notify'])
const data = ref(null)
const busy = ref(false)
const loadError = ref('')
const actionError = ref('')
const form = ref(null)
const editing = ref('')
const removing = ref(null)

async function load(acknowledge = false) {
  if (busy.value) return
  busy.value = true
  loadError.value = ''
  try {
    const response = await fetch('/api/static-domains', { cache: 'no-store' })
    if (!response.ok) throw new Error('读取静态域名失败')
    data.value = await response.json()
    if (acknowledge) emit('notify', '数据已刷新')
  } catch {
    loadError.value = '读取静态域名失败，请刷新后重试。'
  } finally {
    busy.value = false
  }
}

function openEditor(record) {
  actionError.value = ''
  editing.value = record?.domain || ''
  form.value = record ? { ...record } : { domain: '', ip: '', enabled: true }
}

function confirmDelete(record) {
  actionError.value = ''
  removing.value = record
}

async function change(method, domain, record, message) {
  if (busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    const path = domain ? '/' + encodeURIComponent(domain) : ''
    const options = { method }
    if (record) {
      options.headers = { 'Content-Type': 'application/json' }
      options.body = JSON.stringify(record)
    }
    const response = await fetch('/api/static-domains' + path, options)
    const result = await response.json().catch(() => null)
    if (!response.ok || !result) throw new Error(result?.error || '更新失败，请刷新后重试。')
    data.value = result
    loadError.value = ''
    form.value = null
    removing.value = null
    emit('notify', message)
  } catch (error) {
    if (form.value || removing.value) actionError.value = error.message
    else emit('notify', error.message, 'warning')
  } finally {
    busy.value = false
  }
}

function save() {
  change(editing.value ? 'PUT' : 'POST', editing.value, form.value, editing.value ? '映射已更新' : '映射已新增')
}

function toggle(record) {
  change('PUT', record.domain, { ...record, enabled: !record.enabled }, record.enabled ? '映射已停用' : '映射已启用')
}

onMounted(() => load())
defineExpose({ busy, load })
</script>

<template>
  <section class="panel connections static-domains" aria-labelledby="static-domains-heading">
    <div class="panel-heading">
      <div>
        <h2 id="static-domains-heading">域名映射</h2>
        <p>通过软路由查询时，将指定域名解析到固定 IP 地址</p>
      </div>
      <button v-if="data?.editable" type="button" class="primary-button add-domain" :disabled="busy" @click="openEditor()">
        <Plus :size="15" aria-hidden="true" /> 新增映射
      </button>
      <span v-else-if="data?.configured" class="provider">只读</span>
    </div>
    <div class="table-scroll" tabindex="0" role="region" aria-label="域名映射列表">
      <table>
        <thead><tr><th class="domain-name">域名<span class="domain-mobile-ip"> / IP 地址</span></th><th class="domain-address">IP 地址</th><th class="domain-status">状态</th><th v-if="data?.editable" class="domain-actions right">操作</th></tr></thead>
        <tbody>
          <tr v-for="record in data?.records" :key="record.domain">
            <td class="domain-value"><strong>{{ record.domain }}</strong><small class="domain-mobile-ip mono">{{ record.ip }}</small></td>
            <td class="domain-value domain-address mono">{{ record.ip }}</td>
            <td><span class="health" :class="{ healthy: record.enabled }"><i class="dot"></i>{{ record.enabled ? '已启用' : '已停用' }}</span></td>
            <td v-if="data.editable" class="right">
              <div class="domain-buttons">
                <button type="button" class="icon-button" :aria-label="`编辑 ${record.domain}`" title="编辑" :disabled="busy" @click="openEditor(record)"><Pencil :size="14" /></button>
                <button type="button" class="icon-button" :aria-label="`${record.enabled ? '停用' : '启用'} ${record.domain}`" :title="record.enabled ? '停用' : '启用'" :disabled="busy" @click="toggle(record)"><Power :size="15" /></button>
                <button type="button" class="icon-button delete-domain" :aria-label="`删除 ${record.domain}`" title="删除" :disabled="busy" @click="confirmDelete(record)"><Trash2 :size="14" /></button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="loadError" class="empty-state" role="alert">{{ loadError }}</div>
    <div v-else-if="!data" class="empty-state">正在读取静态域名…</div>
    <div v-else-if="!data.configured" class="empty-state">软路由尚未配置静态域名解析</div>
    <div v-else-if="!data.records.length" class="empty-state">暂无域名映射</div>
    <div v-if="data?.records.length" class="connections-footer"><span class="connection-count mono">共 {{ data.records.length }} 条</span></div>
  </section>

  <AppDialog v-if="form" :title="editing ? '编辑域名映射' : '新增域名映射'" :busy="busy" @close="form = null">
    <template #icon><Globe2 :size="23" /></template>
    <form class="domain-form" @submit.prevent="save">
      <label>域名<input v-model.trim="form.domain" placeholder="nas.example.com" maxlength="254" autocapitalize="none" spellcheck="false" required autofocus :disabled="busy"></label>
      <label>IP 地址<input v-model.trim="form.ip" placeholder="IPv4 或 IPv6" maxlength="45" autocapitalize="none" spellcheck="false" required :disabled="busy"></label>
      <label class="domain-check"><input v-model="form.enabled" type="checkbox" :disabled="busy">启用映射</label>
      <p v-if="actionError" class="domain-error" role="alert">{{ actionError }}</p>
      <div class="dialog-actions">
        <button type="button" class="subtle-button" :disabled="busy" @click="form = null">取消</button>
        <button type="submit" class="primary-button" :disabled="busy">{{ busy ? '正在保存…' : '保存' }}</button>
      </div>
    </form>
  </AppDialog>

  <AppDialog v-if="removing" title="删除域名映射" :busy="busy" @close="removing = null">
    <template #icon><Trash2 :size="21" /></template>
    <p class="domain-summary">删除 <strong>{{ removing.domain }}</strong> → {{ removing.ip }} 后，该域名将按原有 DNS 规则解析。</p>
    <p v-if="actionError" class="domain-error" role="alert">{{ actionError }}</p>
    <template #actions>
      <button type="button" class="subtle-button" :disabled="busy" autofocus @click="removing = null">取消</button>
      <button type="button" class="primary-button confirm-delete" :disabled="busy" @click="change('DELETE', removing.domain, null, '映射已删除')">{{ busy ? '正在删除…' : '确认删除' }}</button>
    </template>
  </AppDialog>
</template>

<style scoped>
.add-domain { display: inline-flex; align-items: center; gap: 5px; white-space: nowrap; }
.static-domains table { min-width: 0; }
.static-domains tbody tr:hover { cursor: default; }
.domain-value { white-space: normal; overflow-wrap: anywhere; }
.domain-mobile-ip { display: none; }
.domain-status { width: 14%; }
.domain-actions { width: 124px; }
.static-domains .health { display: inline-flex; }
.domain-buttons { display: flex; gap: 5px; justify-content: flex-end; }
.domain-buttons .icon-button { width: 29px; height: 29px; border-radius: 8px; }
.delete-domain:hover, .dialog .domain-error { color: #944a46; }
.confirm-delete { background: #a44a46; border-color: #a44a46; }
.domain-form { margin-top: 15px; }
.domain-form label { display: grid; gap: 6px; margin-top: 11px; font-size: 12px; font-weight: 680; }
.domain-form input:not([type='checkbox']) { width: 100%; padding: 8px 10px; border: 1px solid var(--line); border-radius: 8px; background: #f9fbfa; color: var(--ink); }
.domain-form .domain-check { display: flex; align-items: center; gap: 7px; }
.domain-check input { margin: 0; accent-color: var(--accent); }
.domain-summary { overflow-wrap: anywhere; }
@media (max-width: 540px) {
  .static-domains .panel-heading { flex-wrap: nowrap; }
  .static-domains th, .static-domains td { padding-inline: 8px; }
  .domain-address { display: none; }
  .domain-name .domain-mobile-ip { display: inline; }
  .domain-value .domain-mobile-ip { display: block; margin-top: 3px; color: var(--muted); }
  .domain-status { width: auto; }
  .domain-actions { width: 99px; }
  .domain-buttons { gap: 3px; }
  .domain-buttons .icon-button { width: 25px; height: 28px; }
}
</style>
