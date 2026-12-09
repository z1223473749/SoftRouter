<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight, ListFilter, Monitor, Network, Search } from '@lucide/vue'
import AppDialog from '../components/AppDialog.vue'
import { date, size } from '../format.js'

const props = defineProps({ data: Object })
const pageSizes = [10, 25, 50, 100]
const pageSizeKey = 'softrouter.connectionRecords.pageSize'
const pageSize = ref(50)
const page = ref(1)
const filter = ref('')
const nodeFilter = ref('')
const selected = ref(null)
const table = ref(null)

const nodes = computed(() => props.data?.nodes || [])
const rows = computed(() => {
  const query = filter.value.trim().toLowerCase()
  return (props.data?.connections || []).filter(row =>
    (!nodeFilter.value || row.node === nodeFilter.value) &&
    (!query || [row.source, row.target, row.protocol, row.node].some(value => value?.toLowerCase().includes(query))))
})
const pageCount = computed(() => Math.max(1, Math.ceil(rows.value.length / pageSize.value)))
const rowOffset = computed(() => (page.value - 1) * pageSize.value)
const visibleRows = computed(() => rows.value.slice(rowOffset.value, rowOffset.value + pageSize.value))
const nodeName = (id) => nodes.value.find(node => node.id === id)?.name || id || '直连'
const bytes = (value) => Object.values(size(value)).join(' ').trim()

function scrollTableToTop() {
  if (table.value) table.value.scrollTop = 0
}
watch([filter, nodeFilter, pageSize], () => {
  page.value = 1
  scrollTableToTop()
})
watch(page, scrollTableToTop)
watch(pageCount, count => { page.value = Math.min(page.value, count) })
watch(pageSize, value => {
  try { localStorage.setItem(pageSizeKey, String(value)) } catch {}
})
onMounted(() => {
  try {
    const value = Number(localStorage.getItem(pageSizeKey))
    if (pageSizes.includes(value)) pageSize.value = value
  } catch {}
})
</script>

<template>
  <section id="connections" class="panel connections" aria-labelledby="connections-heading">
    <div class="panel-heading">
      <div><h2 id="connections-heading">最近连接</h2><p>按最近活动排序 · 内存最多保留 1,000 条</p></div>
      <div class="filters">
        <label class="search"><Search :size="16" /><input v-model="filter" aria-label="搜索来源或目标" placeholder="搜索来源或目标"></label>
        <label class="select"><ListFilter :size="16" /><select v-model="nodeFilter" aria-label="按出口筛选"><option value="">全部出口</option><option v-for="node in nodes" :key="node.id" :value="node.id">{{ node.name }}</option></select></label>
      </div>
    </div>
    <div ref="table" class="table-scroll" tabindex="0" role="region" aria-label="连接记录列表">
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
    <div v-if="data?.connections == null" class="empty-state">正在读取连接记录…</div>
    <div v-else-if="!rows.length" class="empty-state">{{ filter || nodeFilter ? '没有匹配的连接' : '暂时没有观测到连接' }}</div>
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

  <AppDialog v-if="selected" title="连接详情" @close="selected = null">
    <template #icon><Network :size="23" /></template>
    <dl>
      <div><dt>来源</dt><dd>{{ selected.source }}</dd></div>
      <div><dt>目标</dt><dd>{{ selected.target }}</dd></div>
      <div><dt>出口</dt><dd>{{ nodeName(selected.node) }}</dd></div>
      <div><dt>上传 / 下载</dt><dd>{{ bytes(selected.up) }} / {{ bytes(selected.down) }}</dd></div>
      <div><dt>最近活动</dt><dd>{{ date(selected.seen) }}</dd></div>
    </dl>
  </AppDialog>
</template>
