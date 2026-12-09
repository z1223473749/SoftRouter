<script setup>
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { Activity, ArrowDown, ArrowLeftRight, ArrowRight, ArrowUp, ChevronLeft, ChevronRight, CircleHelp, ExternalLink, Globe2, LayoutGrid, ListFilter, Monitor, Network, RadioTower, RefreshCw, Search, Server, X } from '@lucide/vue'
import TrafficChart from './TrafficChart.vue'

const data = ref(null)
const range = ref('24h')
const refreshing = ref(false)
const failure = ref('')
const notice = ref('')
const ipTarget = ref(null)
const ipError = ref('')
const cancelIP = ref(null)
const selected = ref(null)
const filter = ref('')
const nodeFilter = ref('')
const pageSizes = [5, 10, 20, 30]
const pageSizeKey = 'softrouter.connections.pageSize'
const pageSize = ref(10)
const page = ref(1)
const section = ref('overview')
const changing = ref(false)
let timer, ipTrigger, requestID = 0

const links = [
  { id: 'overview', label: '网络概览', icon: LayoutGrid },
  { id: 'nodes', label: '出口节点', icon: RadioTower },
  { id: 'connections', label: '连接记录', icon: ArrowLeftRight },
]
const ranges = [{ value: '1h', label: '1 小时' }, { value: '24h', label: '24 小时' }, { value: '7d', label: '7 天' }]
const nodes = computed(() => data.value?.nodes || [])
const rows = computed(() => {
  const query = filter.value.trim().toLowerCase()
  return (data.value?.connections || []).filter(row =>
    (!nodeFilter.value || row.node === nodeFilter.value) &&
    (!query || [row.source, row.target, row.protocol, row.node].some(value => value?.toLowerCase().includes(query))))
})
const pageCount = computed(() => Math.max(1, Math.ceil(rows.value.length / pageSize.value)))
const rowOffset = computed(() => (page.value - 1) * pageSize.value)
const visibleRows = computed(() => rows.value.slice(rowOffset.value, rowOffset.value + pageSize.value))

watch([filter, nodeFilter, pageSize], () => { page.value = 1 })
watch(pageCount, count => { page.value = Math.min(page.value, count) })
watch(pageSize, size => {
  try { localStorage.setItem(pageSizeKey, String(size)) } catch {}
})

const healthy = computed(() => nodes.value.filter(n => n.health === 'healthy').length)
const zone = { timeZone: 'Asia/Shanghai' }
function date(value, formats = { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }) {
  if (!value || new Date(value).getTime() <= 0) return '—'
  return new Intl.DateTimeFormat('zh-CN', { ...zone, ...formats }).format(new Date(value))
}
function size(value, decimals = 1) {
  if (value == null) return { value: '—', unit: '' }
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const exponent = value > 0 ? Math.min(4, Math.floor(Math.log10(value) / 3)) : 0
  return { value: (value / (1000 ** exponent)).toFixed(exponent ? decimals : 0), unit: units[exponent] }
}
const bytes = (value) => Object.values(size(value)).join(' ').trim()
const quotaNumber = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 })
const quotaGB = (value) => value == null ? '—' : quotaNumber.format(value / 1e9) + ' GB'
const quotaUsage = (value) => value != null && value < 1e9 ? Object.values(size(value, 2)).join(' ') : quotaGB(value)
function quotaPlan(value) {
  const gb = value / 1e9
  return gb >= 1024 && gb % 1024 === 0 ? quotaNumber.format(gb / 1024) + ' TB' : quotaGB(value)
}
const speed = (value) => value == null ? '—' : (value * 8 / 1e6).toFixed(1)
const percent = (node) => node.quota?.allocated ? Math.min(100, (100 * node.quota.used / node.quota.allocated)) : 0
const healthText = { healthy: '正常', degraded: '线路偏慢', down: '不可用', unknown: '待检测' }
const nodeName = (id) => nodes.value.find(n => n.id === id)?.name || id || '直连'
const meterClass = (node) => percent(node) >= 90 ? 'warning' : ''
const pendingIP = (node) => node.dialIp && node.ip && node.dialIp !== node.ip
const cards = computed(() => [
  { label: '今日总流量', ...size(data.value?.today), icon: Activity, tone: 'mint', meta: data.value?.today != null ? '自今日 00:00 累计' : '等待路由采集' },
  { label: '实时下载', value: speed(data.value?.downloadRate), unit: 'Mbps', icon: ArrowDown, tone: 'blue', meta: '当前下行速率' },
  { label: '实时上传', value: speed(data.value?.uploadRate), unit: 'Mbps', icon: ArrowUp, tone: 'violet', meta: '当前上行速率' },
  { label: '活跃设备', value: data.value?.devices ?? '—', unit: '台', icon: Monitor, tone: 'sand', meta: '近 5 分钟 · 来源 IP 去重' },
])

async function load(showSpinner = false) {
  const id = ++requestID
  if (showSpinner) refreshing.value = true
  try {
    const response = await fetch('/api/overview?range=' + range.value, { cache: 'no-store' })
    if (!response.ok) throw new Error('读取失败')
    const result = await response.json()
    if (id === requestID) { data.value = result; failure.value = '' }
  } catch {
    if (id === requestID) failure.value = '暂时无法读取数据，稍后将自动重试。'
  } finally {
    if (id === requestID) refreshing.value = false
  }
}

function setRange(value) { range.value = value; load(true) }

function navigate(id) {
  section.value = id
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

async function confirmNodeIP(node, event) {
  ipTrigger = event.currentTarget
  ipTarget.value = { id: node.id, name: node.name, currentIp: node.dialIp, newIp: node.ip }
  ipError.value = ''
  await nextTick()
  cancelIP.value?.focus()
}

function closeNodeIP() {
  ipTarget.value = null
  nextTick(() => ipTrigger?.focus())
}

async function applyNodeIP() {
  if (!ipTarget.value || changing.value) return
  changing.value = true
  notice.value = ''
  ipError.value = ''
  const { id, name, currentIp, newIp } = ipTarget.value
  try {
    const response = await fetch('/api/node-ip', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ node: id, currentIp, newIp }),
    })
    const result = await response.json()
    if (!response.ok) throw new Error(result.error || '应用 IP 失败')
    notice.value = `${name} 已应用 ${newIp}`
    closeNodeIP()
    await load()
  } catch (error) {
    ipError.value = error.message || '无法读取应用结果，请刷新后检查当前拨号 IP。'
  } finally {
    changing.value = false
  }
}

function closeOnEscape(event) {
  if (event.key !== 'Escape' || changing.value) return
  if (ipTarget.value) closeNodeIP()
  selected.value = null
}
onMounted(() => {
  try {
    const savedPageSize = Number(localStorage.getItem(pageSizeKey))
    if (pageSizes.includes(savedPageSize)) pageSize.value = savedPageSize
  } catch {}
  load()
  timer = window.setInterval(load, 5000)
  window.addEventListener('keydown', closeOnEscape)
})
onUnmounted(() => { clearInterval(timer); window.removeEventListener('keydown', closeOnEscape) })
</script>

<template>
  <div class="shell">
    <aside class="sidebar">
      <a class="brand" href="#overview" @click.prevent="navigate('overview')">
        <span class="brand-icon"><Network :size="24" :stroke-width="1.9" /></span>
        <span>SoftRouter<small>软路由管理</small></span>
      </a>
      <nav aria-label="主导航">
        <div class="nav-label">工作台</div>
        <button v-for="link in links" :key="link.id" :class="{ current: section === link.id }" @click="navigate(link.id)">
          <component :is="link.icon" :size="19" :stroke-width="1.85" /><span>{{ link.label }}</span>
        </button>
      </nav>
      <div class="sidebar-foot">
        <div class="gateway"><span class="gateway-icon"><Server :size="17" /></span><div><strong>本地网关</strong><small>{{ data?.gateway || '192.168.8.23' }}</small></div><i class="dot" :class="data?.routerOnline ? 'green' : 'gray'"></i></div>
        <a class="docs-link" href="https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-faq-data-transfer-allowance.html" target="_blank" rel="noreferrer"><CircleHelp :size="17" /> AWS 流量计费 <ExternalLink :size="13" /></a>
      </div>
    </aside>

    <main id="overview">
      <header class="topbar">
        <div class="breadcrumb"><span>工作台</span><span class="crumb-slash">/</span><h1>{{ links.find(link => link.id === section)?.label }}</h1></div>
        <div class="topbar-actions">
          <span v-if="data?.demo" class="demo-badge"><i class="dot"></i>演示数据</span>
          <span v-else-if="data" class="live-badge"><i class="dot" :class="data.routerOnline ? 'green' : 'gray'"></i>{{ data.routerOnline ? '采集在线' : '待连接路由' }}</span>
          <button class="icon-button" aria-label="刷新数据" title="刷新数据" :disabled="refreshing" @click="load(true)"><RefreshCw :size="17" :class="{ spin: refreshing }" /></button>
        </div>
      </header>
      <div class="content">
        <p v-if="failure || notice || data?.message" class="notice" role="status">{{ failure || notice || data.message }}</p>
        <div class="metrics">
          <article v-for="card in cards" :key="card.label" class="metric panel">
            <div class="metric-top"><span>{{ card.label }}</span><span class="metric-icon" :class="card.tone"><component :is="card.icon" :size="20" :stroke-width="1.85" /></span></div>
            <div class="metric-number">{{ card.value }} <small>{{ card.unit }}</small></div>
            <div class="muted metric-caption">{{ card.meta }}</div>
          </article>
        </div>

        <div class="overview-grid">
          <section class="panel traffic-panel" aria-labelledby="traffic-heading">
            <div class="panel-heading">
              <div><h2 id="traffic-heading">流量趋势</h2><p>软路由上传与下载</p></div>
              <div class="segmented" aria-label="趋势时间范围">
                <button v-for="item in ranges" :key="item.value" :class="{ active: range === item.value }" :aria-pressed="range === item.value" @click="setRange(item.value)">{{ item.label }}</button>
              </div>
            </div>
            <div class="chart-meta"><span>Mbps</span><div class="legend"><span><i class="legend-down"></i>下载</span><span><i class="legend-up"></i>上传</span></div></div>
            <TrafficChart :points="data?.traffic" :interval="data?.interval || 3600" :range="range" />
            <div class="chart-footer"><span role="status"><i class="dot" :class="data?.routerOnline && healthy ? 'green' : 'gray'"></i>{{ data?.routingLabel || '等待路由数据' }}</span><small>北京时间 UTC+8</small></div>
          </section>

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
                  <div class="quota-track" role="meter" aria-label="月度流量已用百分比" :aria-valuenow="Math.round(percent(node))"><span :class="meterClass(node)" :style="{ width: percent(node) + '%' }"></span></div>
                  <div class="quota-totals">
                    <span>双向已用 <strong>{{ quotaUsage(node.quota.used) }}</strong></span>
                    <span>剩余（估算） <strong>{{ quotaUsage(Math.max(0, node.quota.allocated - node.quota.used)) }}</strong></span>
                  </div>
                </template>
                <div v-if="pendingIP(node)" class="node-action">
                  <button v-if="data?.ipEditable && pendingIP(node)" type="button" class="node-ip-action" @click="confirmNodeIP(node, $event)">
                    <span class="ip-action-icon"><ArrowLeftRight :size="13" :stroke-width="1.8" /></span>
                    应用 AWS 新 IP
                  </button>
                  <span v-else-if="pendingIP(node)" class="ip-pending">AWS 新 IP {{ node.ip }} 待应用</span>
                </div>
              </article>
            </div>
          </section>
        </div>

        <section id="connections" class="panel connections" aria-labelledby="connections-heading">
          <div class="panel-heading">
            <div><h2 id="connections-heading">最近连接</h2><p>按最近观测时间排列 · 仅保存在内存</p></div>
            <div class="filters">
              <label class="search"><Search :size="16" /><input v-model="filter" aria-label="搜索来源或目标" placeholder="搜索来源或目标"></label>
              <label class="select"><ListFilter :size="16" /><select v-model="nodeFilter" aria-label="按出口筛选"><option value="">全部出口</option><option v-for="node in nodes" :key="node.id" :value="node.id">{{ node.name }}</option></select></label>
            </div>
          </div>
          <div class="table-scroll">
            <table>
              <thead><tr><th>来源设备</th><th>目标</th><th>协议</th><th>出口节点</th><th class="right">已传输</th><th class="right">最近活动</th></tr></thead>
              <tbody>
                <tr v-for="row in visibleRows" :key="row.id" @click="selected = row">
                  <td><button class="table-link" @click.stop="selected = row"><Monitor :size="16" />{{ row.source }}</button></td>
                  <td class="target-cell" :title="row.target">{{ row.target }}</td><td><span class="protocol">{{ row.protocol }}</span></td>
                  <td>{{ nodeName(row.node) }}</td><td class="right mono">{{ bytes(row.up + row.down) }}</td><td class="right mono muted">{{ date(row.seen) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-if="!rows.length" class="empty-state">{{ filter || nodeFilter ? '没有匹配的连接' : '暂时没有观测到连接' }}</div>
          <div class="connections-footer">
            <span class="connection-count mono">
              {{ rows.length ? `第 ${rowOffset + 1}–${rowOffset + visibleRows.length} 条，共 ${rows.length} 条` : '共 0 条' }}
            </span>
            <div class="connection-pages" role="group" aria-label="连接列表分页">
              <label class="select page-size">
                每页
                <select v-model="pageSize" aria-label="每页条数">
                  <option v-for="size in pageSizes" :key="size" :value="size">{{ size }} 条</option>
                </select>
              </label>
              <button type="button" class="icon-button" aria-label="上一页" :disabled="page === 1" @click="page--"><ChevronLeft :size="16" /></button>
              <span class="page-number mono">{{ page }} / {{ pageCount }}</span>
              <button type="button" class="icon-button" aria-label="下一页" :disabled="page === pageCount" @click="page++"><ChevronRight :size="16" /></button>
            </div>
          </div>
        </section>
        <footer class="page-footer"><span>流量来自 sing-box · 额度来自 AWS Lightsail 指标</span><span>SoftRouter</span></footer>
      </div>
    </main>

    <div v-if="ipTarget" class="overlay" @click.self="!changing && closeNodeIP()">
      <section class="dialog ip-dialog" role="dialog" aria-modal="true" aria-labelledby="ip-dialog-title">
        <button class="icon-button close" aria-label="关闭" :disabled="changing" @click="closeNodeIP"><X :size="18" /></button>
        <span class="modal-icon"><ArrowLeftRight :size="23" :stroke-width="1.8" /></span>
        <h2 id="ip-dialog-title">应用 AWS 新 IP</h2>
        <p>{{ ipTarget.name }} · 新地址通过检测后才会更新。加载配置时，已有连接可能短暂重连。</p>
        <dl class="ip-diff">
          <div><dt>当前拨号 IP</dt><dd>{{ ipTarget.currentIp }}</dd></div>
          <ArrowRight :size="17" aria-hidden="true" />
          <div><dt>AWS 新 IP</dt><dd>{{ ipTarget.newIp }}</dd></div>
        </dl>
        <p v-if="ipError" class="ip-error" role="alert">{{ ipError }}</p>
        <div class="dialog-actions">
          <button ref="cancelIP" class="subtle-button" :disabled="changing" @click="closeNodeIP">取消</button>
          <button class="primary-button" :disabled="changing" @click="applyNodeIP">{{ changing ? '正在验证并应用…' : '应用新 IP' }}</button>
        </div>
      </section>
    </div>

    <div v-else-if="selected" class="overlay" @click.self="selected = null">
      <section class="dialog" role="dialog" aria-modal="true" aria-labelledby="detail-title">
        <button class="icon-button close" aria-label="关闭" @click="selected = null"><X :size="18" /></button>
        <span class="modal-icon"><Network :size="23" /></span><h2 id="detail-title">连接详情</h2>
        <dl><div><dt>来源</dt><dd>{{ selected.source }}</dd></div><div><dt>目标</dt><dd>{{ selected.target }}</dd></div><div><dt>出口</dt><dd>{{ nodeName(selected.node) }}</dd></div><div><dt>上传 / 下载</dt><dd>{{ bytes(selected.up) }} / {{ bytes(selected.down) }}</dd></div><div><dt>最近活动</dt><dd>{{ date(selected.seen) }}</dd></div></dl>
      </section>
    </div>
  </div>
</template>
