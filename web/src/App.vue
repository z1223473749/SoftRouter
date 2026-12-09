<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ArrowLeftRight, CircleHelp, ExternalLink, Globe2, LayoutGrid, Network, RefreshCw, Server, ShieldCheck } from '@lucide/vue'
import AppToast from './components/AppToast.vue'
import ConnectionRecords from './pages/ConnectionRecords.vue'
import DirectWhitelist from './pages/DirectWhitelist.vue'
import NetworkOverview from './pages/NetworkOverview.vue'
import StaticDomains from './pages/StaticDomains.vue'

const links = [
  { id: 'overview', href: '#/overview', label: '网络概览', icon: LayoutGrid },
  { id: 'connections', href: '#/connections', label: '连接记录', icon: ArrowLeftRight },
  { id: 'static-domains', href: '#/static-domains', label: '静态域名', icon: Globe2 },
  { id: 'direct-whitelist', href: '#/direct-whitelist', label: '白名单', icon: ShieldCheck },
]
const activePage = ref(pageFromHash())
const pageTitle = computed(() => links.find(link => link.id === activePage.value).label)
const data = ref(null)
const range = ref('24h')
const refreshing = ref(false)
const managedPage = ref(null)
const pageRefreshing = computed(() => managedPage.value?.busy ?? refreshing.value)
const problem = ref('')
const notice = ref(null)
let timer
let requestID = 0

function pageFromHash() {
  const id = window.location.hash.replace(/^#\/?/, '')
  return links.find(link => link.id === id)?.id || 'overview'
}

function notify(message, tone = 'success') {
  notice.value = { message, tone }
}

function reportProblem(message) {
  if (message && message !== problem.value) notify(message, 'warning')
  problem.value = message
}

async function load({ spinner = false, acknowledge = false } = {}) {
  const id = ++requestID
  if (spinner) refreshing.value = true
  try {
    const query = new URLSearchParams({ range: range.value, connections: activePage.value === 'connections' ? '1' : '0' })
    const response = await fetch('/api/overview?' + query, { cache: 'no-store' })
    if (!response.ok) throw new Error('读取失败')
    const result = await response.json()
    if (id === requestID) {
      data.value = result
      reportProblem(result.message || '')
      if (acknowledge && !problem.value) notify('数据已刷新')
    }
  } catch {
    if (id === requestID) reportProblem('暂时无法读取数据，稍后将自动重试。')
  } finally {
    if (id === requestID) refreshing.value = false
  }
}

function setRange(value) {
  range.value = value
  load({ spinner: true })
}

function refresh() {
  if (managedPage.value) {
    managedPage.value.load(true)
  } else {
    load({ spinner: true, acknowledge: true })
  }
}

function navigate() {
  const next = pageFromHash()
  if (next === activePage.value) return
  activePage.value = next
  window.scrollTo({ top: 0, behavior: 'instant' })
  load()
}

onMounted(() => {
  load()
  timer = window.setInterval(load, 5000)
  window.addEventListener('hashchange', navigate)
})
onUnmounted(() => {
  window.clearInterval(timer)
  window.removeEventListener('hashchange', navigate)
})
</script>

<template>
  <div class="shell" :class="{ 'connections-page': activePage === 'connections' }">
    <aside class="sidebar">
      <a class="brand" href="#/overview">
        <span class="brand-icon"><Network :size="24" :stroke-width="1.9" /></span>
        <span>SoftRouter<small>软路由管理</small></span>
      </a>
      <nav aria-label="主导航">
        <div class="nav-label">工作台</div>
        <a v-for="link in links" :key="link.id" :href="link.href" :aria-current="activePage === link.id ? 'page' : undefined">
          <component :is="link.icon" :size="19" :stroke-width="1.85" /><span>{{ link.label }}</span>
        </a>
      </nav>
      <div class="sidebar-foot">
        <div class="gateway"><span class="gateway-icon"><Server :size="17" /></span><div><strong>本地网关</strong><small>{{ data?.gateway || '192.168.8.23' }}</small></div><i class="dot" :class="data?.routerOnline ? 'green' : 'gray'"></i></div>
        <a class="docs-link" href="https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-faq-data-transfer-allowance.html" target="_blank" rel="noreferrer"><CircleHelp :size="17" /> AWS 流量计费 <ExternalLink :size="13" /></a>
      </div>
    </aside>

    <main>
      <header class="topbar">
        <div class="breadcrumb"><span>工作台</span><span class="crumb-slash">/</span><h1>{{ pageTitle }}</h1></div>
        <div class="topbar-actions">
          <span v-if="problem" class="live-badge" :title="problem"><i class="dot amber"></i>同步异常</span>
          <span v-else-if="data?.demo" class="demo-badge"><i class="dot"></i>演示数据</span>
          <span v-else-if="data" class="live-badge"><i class="dot" :class="data.routerOnline ? 'green' : 'gray'"></i>{{ data.routerOnline ? '采集在线' : '待连接路由' }}</span>
          <button class="icon-button" aria-label="刷新数据" title="刷新数据" :disabled="pageRefreshing" @click="refresh"><RefreshCw :size="17" :class="{ spin: pageRefreshing }" /></button>
        </div>
      </header>
      <div class="content">
        <NetworkOverview v-if="activePage === 'overview'" :data="data" :range="range" @set-range="setRange" @reload="load()" @notify="notify" />
        <ConnectionRecords v-else-if="activePage === 'connections'" :data="data" />
        <StaticDomains v-else-if="activePage === 'static-domains'" ref="managedPage" @notify="notify" />
        <DirectWhitelist v-else ref="managedPage" @notify="notify" />
        <footer class="page-footer"><span>{{ activePage === 'overview' ? '流量来自 sing-box · 额度来自 AWS Lightsail 指标' : activePage === 'connections' ? '连接记录来自 sing-box' : '' }}</span><span>SoftRouter</span></footer>
      </div>
    </main>
    <AppToast :notice="notice" @dismiss="notice = null" />
  </div>
</template>
