<script setup>
import { computed, ref } from 'vue'
import { Activity, ArrowDown, ArrowLeftRight, ArrowRight, ArrowUp, Globe2, Monitor, RadioTower } from '@lucide/vue'
import AppDialog from '../components/AppDialog.vue'
import TrafficStatistics from '../components/TrafficStatistics.vue'
import TrafficChart from '../TrafficChart.vue'
import { date, size } from '../format.js'

const props = defineProps({
  data: Object,
  range: { type: String, required: true },
})
const emit = defineEmits(['set-range', 'reload', 'notify'])
const ipTarget = ref(null)
const ipError = ref('')
const changing = ref(false)

const ranges = [{ value: '1h', label: '1 小时' }, { value: '24h', label: '24 小时' }, { value: '7d', label: '7 天' }]
const nodes = computed(() => props.data?.nodes || [])
const healthy = computed(() => nodes.value.filter(node => node.health === 'healthy').length)
const quotaNumber = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })
const quotaGB = (value) => value == null ? '—' : quotaNumber.format(value / 1e9) + ' GB'
const quotaUsage = (value) => value != null && value < 1e9 ? Object.values(size(value, 2)).join(' ') : quotaGB(value)
function quotaPlan(value) {
  const gb = value / 1e9
  return gb >= 1024 && gb % 1024 === 0 ? quotaNumber.format(gb / 1024) + ' TB' : quotaGB(value)
}
const speed = (value) => value == null ? '—' : (value * 8 / 1e6).toFixed(1)
const percent = (node) => node.quota?.allocated ? Math.min(100, 100 * node.quota.used / node.quota.allocated) : 0
const healthText = { healthy: '正常', degraded: '线路偏慢', down: '不可用', unknown: '待检测' }
const pendingIP = (node) => node.dialIp && node.ip && node.dialIp !== node.ip
const cards = computed(() => [
  { label: '今日总流量', ...size(props.data?.today), icon: Activity, tone: 'mint', meta: props.data?.today != null ? '自今日 00:00 累计' : '等待路由采集' },
  { label: '实时下载', value: speed(props.data?.downloadRate), unit: 'Mbps', icon: ArrowDown, tone: 'blue', meta: '当前下行速率' },
  { label: '实时上传', value: speed(props.data?.uploadRate), unit: 'Mbps', icon: ArrowUp, tone: 'violet', meta: '当前上行速率' },
  { label: '活跃设备', value: props.data?.devices ?? '—', unit: '台', icon: Monitor, tone: 'sand', meta: '近 5 分钟 · 来源 IP 去重' },
])

function confirmNodeIP(node) {
  ipTarget.value = { id: node.id, name: node.name, currentIp: node.dialIp, newIp: node.ip }
  ipError.value = ''
}

async function applyNodeIP() {
  if (!ipTarget.value || changing.value) return
  changing.value = true
  ipError.value = ''
  const { id, name, currentIp, newIp } = ipTarget.value
  try {
    const response = await fetch('/api/node-ip', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ node: id, currentIp, newIp }),
    })
    const result = await response.json()
    if (!response.ok) throw new Error(result.error || '应用 IP 失败')
    ipTarget.value = null
    emit('notify', `${name} 已应用 ${newIp}`)
    emit('reload')
  } catch (error) {
    ipError.value = error.message || '无法读取应用结果，请刷新后检查当前拨号 IP。'
  } finally {
    changing.value = false
  }
}
</script>

<template>
  <div class="metrics">
    <article v-for="card in cards" :key="card.label" class="metric panel">
      <div class="metric-top"><span>{{ card.label }}</span><span class="metric-icon" :class="card.tone"><component :is="card.icon" :size="20" :stroke-width="1.85" /></span></div>
      <div class="metric-number">{{ card.value }} <small>{{ card.unit }}</small></div>
      <div class="muted metric-caption">{{ card.meta }}</div>
    </article>
  </div>

  <div class="traffic-grid">
    <section class="panel traffic-panel" aria-labelledby="traffic-heading">
      <div class="panel-heading">
        <div><h2 id="traffic-heading">流量趋势</h2><p>软路由上传与下载</p></div>
        <div class="segmented" aria-label="趋势时间范围">
          <button v-for="item in ranges" :key="item.value" :class="{ active: range === item.value }" :aria-pressed="range === item.value" @click="emit('set-range', item.value)">{{ item.label }}</button>
        </div>
      </div>
      <div class="chart-meta"><span>Mbps</span><div class="legend"><span><i class="legend-down"></i>下载</span><span><i class="legend-up"></i>上传</span></div></div>
      <TrafficChart :points="data?.traffic" :interval="data?.interval || 3600" :range="range" />
      <div class="chart-footer"><span role="status"><i class="dot" :class="data?.routerOnline && healthy ? 'green' : 'gray'"></i>{{ data?.routingLabel || '等待路由数据' }}</span><small>北京时间 UTC+8</small></div>
    </section>
    <TrafficStatistics :points="data?.dailyTraffic" />
  </div>

  <section id="nodes" class="panel nodes-panel" aria-labelledby="nodes-heading">
    <div class="panel-heading">
      <div><h2 id="nodes-heading">出口节点</h2><p>{{ healthy }} / {{ nodes.length }} 节点可用</p></div>
      <span class="provider"><Globe2 :size="14" /> Lightsail</span>
    </div>
    <div v-if="!nodes.length" class="empty-state">尚未配置出口节点</div>
    <div class="node-list">
      <article v-for="node in nodes" :key="node.id" class="node">
        <div class="node-head">
          <span class="node-icon"><RadioTower :size="20" :stroke-width="1.65" /></span>
          <div class="node-title">
            <strong>{{ node.name }}</strong>
            <div class="node-meta">
              <span>{{ node.location || node.region }}</span>
              <span v-if="node.dialIp || node.ip" class="node-ip" :title="node.dialIp ? '当前拨号 IP' : 'AWS 公网 IP'">{{ node.dialIp || node.ip }}</span>
              <span v-else>IP 待同步</span>
              <span v-if="node.latency">{{ node.latency }} ms</span>
              <span v-if="node.active">分流中</span>
            </div>
          </div>
          <span class="health" :class="node.health"><i class="dot"></i>{{ healthText[node.health] || healthText.unknown }}</span>
        </div>
        <div class="quota-label">
          <span :title="node.quota?.updatedAt ? '上次同步 ' + date(node.quota.updatedAt) : ''">{{ node.quota?.shared ? '本月共享额度' : '本月套餐额度' }}</span>
          <strong v-if="node.quota" :title="'AWS 原始额度 ' + quotaGB(node.quota.allocated)">{{ quotaPlan(node.quota.allocated) }}</strong>
          <strong v-else>待同步</strong>
        </div>
        <template v-if="node.quota">
          <dl class="quota-directions" aria-label="本月上下行流量">
            <div><dt title="AWS NetworkIn"><ArrowDown :size="12" /> 入站流量</dt><dd>{{ quotaUsage(node.quota.inbound) }}</dd></div>
            <div><dt title="AWS NetworkOut"><ArrowUp :size="12" /> 出站流量</dt><dd>{{ quotaUsage(node.quota.outbound) }}</dd></div>
          </dl>
          <div class="quota-track" role="meter" aria-label="月度流量已用百分比" :aria-valuenow="Math.round(percent(node))"><span :class="{ warning: percent(node) >= 90 }" :style="{ width: percent(node) + '%' }"></span></div>
          <div class="quota-totals">
            <span>双向已用 <strong>{{ quotaUsage(node.quota.used) }}</strong></span>
            <span>剩余（估算） <strong>{{ quotaUsage(Math.max(0, node.quota.allocated - node.quota.used)) }}</strong></span>
          </div>
        </template>
        <div v-if="pendingIP(node)" class="node-action">
          <button v-if="data?.ipEditable" type="button" class="node-ip-action" @click="confirmNodeIP(node)">
            <span class="ip-action-icon"><ArrowLeftRight :size="13" :stroke-width="1.8" /></span>
            应用 AWS 新 IP
          </button>
          <span v-else class="ip-pending">AWS 新 IP {{ node.ip }} 待应用</span>
        </div>
      </article>
    </div>
  </section>

  <AppDialog v-if="ipTarget" title="应用 AWS 新 IP" :busy="changing" class="ip-dialog" @close="ipTarget = null">
    <template #icon><ArrowLeftRight :size="23" :stroke-width="1.8" /></template>
    <p>{{ ipTarget.name }} · 新地址通过检测后才会更新。加载配置时，已有连接可能短暂重连。</p>
    <dl class="ip-diff">
      <div><dt>当前拨号 IP</dt><dd>{{ ipTarget.currentIp }}</dd></div>
      <ArrowRight :size="17" aria-hidden="true" />
      <div><dt>AWS 新 IP</dt><dd>{{ ipTarget.newIp }}</dd></div>
    </dl>
    <p v-if="ipError" class="ip-error" role="alert">{{ ipError }}</p>
    <template #actions>
      <button type="button" class="subtle-button" :disabled="changing" autofocus @click="ipTarget = null">取消</button>
      <button type="button" class="primary-button" :disabled="changing" @click="applyNodeIP">{{ changing ? '正在验证并应用…' : '应用新 IP' }}</button>
    </template>
  </AppDialog>
</template>
