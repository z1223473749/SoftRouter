<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import { CircleHelp, Globe2, Pencil, Plus, Power, Trash2 } from '@lucide/vue'
import AppDialog from '../components/AppDialog.vue'
import { useManagedRecords } from '../managedRecords.js'

const emit = defineEmits(['notify'])
const { data, busy, loadError, load, update } = useManagedRecords('/api/static-domains', '静态域名', (...args) => emit('notify', ...args))
const actionError = ref('')
const form = ref(null)
const editing = ref('')
const removing = ref(null)

function openEditor(record) {
  actionError.value = ''
  editing.value = record?.domain || ''
  form.value = { domain: '', ip: '', openvpn_ip: '', enabled: true, remark: '', ...record }
}

function confirmDelete(record) {
  actionError.value = ''
  removing.value = record
}

async function change(method, domain, record, message) {
  if (busy.value) return
  actionError.value = ''
  try {
    await update(method, domain, record)
    form.value = null
    removing.value = null
    emit('notify', message)
  } catch (error) {
    if (form.value || removing.value) actionError.value = error.message
    else emit('notify', error.message, 'warning')
  }
}

function save() {
  change(editing.value ? 'PUT' : 'POST', editing.value, form.value, editing.value ? '映射已更新' : '映射已新增')
}

function toggle(record) {
  change('PUT', record.domain, { ...record, enabled: !record.enabled }, record.enabled ? '映射已停用' : '映射已启用')
}

function status(record) {
  if (!record.enabled) return '已停用'
  if (!record.openvpn_ip) return '已启用'
  return record.using_openvpn ? 'OpenVPN' : '主地址'
}

let timer
onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!document.hidden && !form.value && !removing.value && data.value?.records.some(r => r.enabled && r.openvpn_ip)) load()
  }, 5000)
})
onUnmounted(() => window.clearInterval(timer))
defineExpose({ busy, load })
</script>

<template>
  <section class="panel connections managed-records" aria-labelledby="static-domains-heading">
    <div class="panel-heading">
      <div>
        <h2 id="static-domains-heading">域名映射</h2>
        <p>通过软路由查询时，将指定域名解析到配置的 IP 地址</p>
      </div>
      <button v-if="data?.editable" type="button" class="primary-button record-add" :disabled="busy" @click="openEditor()">
        <Plus :size="15" aria-hidden="true" /> 新增映射
      </button>
      <span v-else-if="data?.configured" class="provider">只读</span>
    </div>
    <div class="table-scroll" tabindex="0" role="region" aria-label="域名映射列表">
      <table>
        <thead><tr><th class="domain-name">域名<span class="domain-mobile-ip"> / IP 地址</span></th><th class="domain-address">IP 地址</th><th class="record-status">状态</th><th v-if="data?.editable" class="record-actions right">操作</th></tr></thead>
        <tbody>
          <tr v-for="record in data?.records" :key="record.domain">
            <td class="record-value">
              <strong>{{ record.domain }}</strong><small class="domain-mobile-ip mono">{{ record.ip }}</small>
              <small v-if="record.openvpn_ip" class="domain-mobile-ip mono">VPN {{ record.openvpn_ip }}</small>
              <small v-if="record.remark" class="record-remark">{{ record.remark }}</small>
            </td>
            <td class="record-value domain-address mono">
              {{ record.ip }}
              <small v-if="record.openvpn_ip" class="record-remark">OpenVPN {{ record.openvpn_ip }}</small>
            </td>
            <td><span class="health" :class="{ healthy: record.enabled }"><i class="dot"></i>{{ status(record) }}</span></td>
            <td v-if="data.editable" class="right">
              <div class="record-buttons">
                <button type="button" class="icon-button" :aria-label="`编辑 ${record.domain}`" title="编辑" :disabled="busy" @click="openEditor(record)"><Pencil :size="14" /></button>
                <button type="button" class="icon-button" :aria-label="`${record.enabled ? '停用' : '启用'} ${record.domain}`" :title="record.enabled ? '停用' : '启用'" :disabled="busy" @click="toggle(record)"><Power :size="15" /></button>
                <button type="button" class="icon-button record-delete" :aria-label="`删除 ${record.domain}`" title="删除" :disabled="busy" @click="confirmDelete(record)"><Trash2 :size="14" /></button>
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
    <form class="record-form" @submit.prevent="save">
      <label>域名<input v-model.trim="form.domain" placeholder="nas.example.com" maxlength="254" autocapitalize="none" spellcheck="false" required autofocus :disabled="busy"></label>
      <label>IP 地址<input v-model.trim="form.ip" placeholder="IPv4 或 IPv6" maxlength="45" autocapitalize="none" spellcheck="false" required :disabled="busy"></label>
      <div class="vpn-field">
        <div class="vpn-title">
          <label for="vpn-address">OpenVPN 地址（选填）</label>
          <span class="vpn-help">
            <button type="button" aria-label="OpenVPN 切换说明" aria-describedby="vpn-hint"><CircleHelp :size="15" aria-hidden="true" /></button>
            <span id="vpn-hint" role="tooltip">留空时只使用主地址。填写后，每 5 秒检测一次 TCP 80 端口。主地址连续 3 次连接失败且备用地址可用时切换，主地址连续 3 次连接成功后切回。</span>
          </span>
        </div>
        <input id="vpn-address" v-model.trim="form.openvpn_ip" placeholder="例如 10.8.0.3" maxlength="45" autocapitalize="none" spellcheck="false" :disabled="busy" aria-describedby="vpn-hint">
      </div>
      <label>备注（选填）<input v-model.trim="form.remark" :disabled="busy"></label>
      <label class="record-check"><input v-model="form.enabled" type="checkbox" :disabled="busy">启用映射</label>
      <p v-if="actionError" class="record-error" role="alert">{{ actionError }}</p>
      <div class="dialog-actions">
        <button type="button" class="subtle-button" :disabled="busy" @click="form = null">取消</button>
        <button type="submit" class="primary-button" :disabled="busy">{{ busy ? '正在保存…' : '保存' }}</button>
      </div>
    </form>
  </AppDialog>

  <AppDialog v-if="removing" title="删除域名映射" :busy="busy" @close="removing = null">
    <template #icon><Trash2 :size="21" /></template>
    <p class="record-summary">删除 <strong>{{ removing.domain }}</strong> → {{ removing.ip }}{{ removing.openvpn_ip ? ' / ' + removing.openvpn_ip : '' }} 后，该域名将按原有 DNS 规则解析。</p>
    <p v-if="actionError" class="record-error" role="alert">{{ actionError }}</p>
    <template #actions>
      <button type="button" class="subtle-button" :disabled="busy" autofocus @click="removing = null">取消</button>
      <button type="button" class="primary-button record-confirm-delete" :disabled="busy" @click="change('DELETE', removing.domain, null, '映射已删除')">{{ busy ? '正在删除…' : '确认删除' }}</button>
    </template>
  </AppDialog>
</template>

<style scoped>
.vpn-field { margin-top: 11px; font-size: 12px; font-weight: 680; }
.vpn-title { position: relative; display: flex; align-items: center; gap: 2px; margin-bottom: 6px; }
.vpn-title label { margin: 0; }
.vpn-help { display: flex; }
.vpn-help button { display: grid; place-items: center; padding: 2px; border: 0; background: transparent; color: var(--muted); border-radius: 50%; }
.vpn-help [role="tooltip"] {
  display: none; position: absolute; z-index: 1; bottom: 100%; left: 0;
  width: min(300px, 100%); padding: 10px 12px; border-radius: 9px;
  background: var(--ink); color: white; font-weight: 500; line-height: 1.65;
  box-shadow: 0 4px 16px #1c332226;
}
.vpn-help:hover button, .vpn-help button:focus-visible { color: var(--accent); }
.vpn-help:hover [role="tooltip"], .vpn-help button:focus-visible + [role="tooltip"] { display: block; }
</style>
