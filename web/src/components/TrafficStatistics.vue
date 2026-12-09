<script setup>
import { computed, ref } from 'vue'
import { size } from '../format.js'

const props = defineProps({ points: Array })
const ranges = [3, 7]
const days = ref(7)
const rows = computed(() => (props.points || []).slice(-days.value).reverse())
const recorded = computed(() => rows.value.filter(day => day.total != null))
const peak = computed(() => Math.max(1, ...recorded.value.map(day => day.total)))
const cumulative = computed(() => size(recorded.value.length
  ? recorded.value.reduce((total, day) => total + day.total, 0)
  : null))

function formatTotal(bytes) {
  const { value, unit } = size(bytes)
  return `${value} ${unit}`
}
</script>

<template>
  <section class="panel statistics-panel" aria-labelledby="statistics-heading">
    <div class="panel-heading">
      <div><h2 id="statistics-heading">流量统计</h2><p>每日上传 + 下载 · 北京时间</p></div>
      <div class="segmented" role="group" aria-label="累计统计范围">
        <button v-for="range in ranges" :key="range" type="button" :class="{ active: range === days }"
          :aria-pressed="range === days" @click="days = range">{{ range }} 天</button>
      </div>
    </div>
    <div class="traffic-total" aria-live="polite">
      <span>近 {{ days }} 天累计</span>
      <strong>{{ cumulative.value }}<small v-if="cumulative.unit">&nbsp;{{ cumulative.unit }}</small></strong>
    </div>
    <ul v-if="rows.length" class="daily-traffic" aria-label="每日总流量">
      <li v-for="(day, index) in rows" :key="day.date">
        <time :datetime="day.date">{{ day.date.slice(5).replace('-', '/') }}<small v-if="index === 0">今天</small></time>
        <span class="daily-track" aria-hidden="true"><i :style="{ width: 100 * (day.total ?? 0) / peak + '%' }"></i></span>
        <strong v-if="day.total != null">{{ formatTotal(day.total) }}</strong>
        <span v-else class="muted">无记录</span>
      </li>
    </ul>
    <div v-else class="empty-state">正在读取流量记录…</div>
  </section>
</template>

<style scoped>
.traffic-total { display: flex; justify-content: space-between; align-items: baseline; flex-wrap: wrap; gap: 4px 10px; margin-top: 14px; padding: 8px 11px; border: 1px solid #e3ede8; border-radius: 10px; background: #f2f8f5; color: #526d64; font-size: 12px; }
.traffic-total strong { color: var(--ink); font-size: 23px; font-weight: 820; font-variant-numeric: tabular-nums; line-height: 1.25; }
.traffic-total small { font-size: 12px; }
.daily-traffic { margin: 6px 0 0; padding: 0; list-style: none; }
.daily-traffic li { display: grid; grid-template-columns: 62px minmax(0, 1fr) minmax(57px, auto); align-items: center; gap: 9px; min-height: 28px; padding: 5px 2px; border-bottom: 1px solid #edf1ef; font-size: 11px; font-variant-numeric: tabular-nums; }
.daily-traffic li:last-child { border-bottom: 0; }
.daily-traffic time { display: flex; align-items: baseline; gap: 4px; color: #526d64; }
.daily-traffic time small { color: var(--accent); font-size: 9px; }
.daily-traffic li > :last-child { text-align: right; white-space: nowrap; }
.daily-track { display: block; height: 5px; border-radius: 8px; overflow: hidden; background: #edf3ef; }
.daily-track i { display: block; height: 100%; border-radius: inherit; background: #57aa95; }
</style>
