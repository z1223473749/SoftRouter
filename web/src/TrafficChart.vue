<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps({ points: Array, interval: Number, range: String })
const canvas = ref()
const tooltip = ref(null)
let observer
let layout
const time = (date, format) => new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', ...format,
}).format(new Date(date))
const rate = (bytes) => bytes * 8 / props.interval / 1e6

function draw() {
  const element = canvas.value
  if (!element) return
  const width = element.clientWidth
  const height = element.clientHeight
  if (!width || !height) return
  const density = window.devicePixelRatio || 1
  element.width = width * density
  element.height = height * density
  const ctx = element.getContext('2d')
  ctx.scale(density, density)
  const left = 43, right = width - 14, top = 15, bottom = height - 28
  const points = props.points || []
  const peak = Math.max(1, ...points.map(p => Math.max(rate(p.down), rate(p.up))))
  const magnitude = 10 ** Math.floor(Math.log10(peak / 4))
  const step = Math.ceil(peak / 4 / magnitude) * magnitude
  const ceiling = step * 4
  const x = (i) => left + i * (right - left) / Math.max(1, points.length - 1)
  const y = (bytes) => bottom - rate(bytes) * (bottom - top) / ceiling
  layout = { left, right, x }
  ctx.font = '11px Manrope Variable, sans-serif'
  ctx.fillStyle = '#7a8988'
  ctx.strokeStyle = '#e9efed'
  for (let tick = 0; tick <= 4; tick++) {
    const line = bottom - tick * (bottom - top) / 4
    ctx.beginPath()
    ctx.moveTo(left, line)
    ctx.lineTo(right, line)
    ctx.stroke()
    ctx.textAlign = 'right'
    ctx.fillText(Number((tick * step).toPrecision(3)), left - 10, line + 4)
  }
  if (!points.length) return
  const ticks = width < 440 ? 4 : 6
  for (let tick = 0; tick < ticks; tick++) {
    const index = Math.round(tick * (points.length - 1) / (ticks - 1))
    const label = time(points[index].time, props.range === '7d'
      ? { month: 'numeric', day: 'numeric' }
      : { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
    ctx.textAlign = tick === 0 ? 'left' : tick === ticks - 1 ? 'right' : 'center'
    ctx.fillText(label, x(index), height - 8)
  }
  const path = (key) => {
    if (points.length === 1) {
      ctx.moveTo(left, y(points[0][key]))
      ctx.lineTo(right, y(points[0][key]))
      return
    }
    ctx.moveTo(x(0), y(points[0][key]))
    for (let i = 1; i < points.length; i++) {
      const middle = (x(i) + x(i - 1)) / 2
      ctx.bezierCurveTo(middle, y(points[i - 1][key]), middle, y(points[i][key]), x(i), y(points[i][key]))
    }
  }
  const gradient = ctx.createLinearGradient(0, top, 0, bottom)
  gradient.addColorStop(0, '#a8e1d5a0')
  gradient.addColorStop(1, '#e4f5ef24')
  ctx.beginPath()
  path('down')
  ctx.lineTo(right, bottom)
  ctx.lineTo(left, bottom)
  ctx.closePath()
  ctx.fillStyle = gradient
  ctx.fill()
  for (const [key, color] of [['down', '#138977'], ['up', '#7b94bb']]) {
    ctx.beginPath()
    path(key)
    ctx.lineWidth = 2.3
    ctx.strokeStyle = color
    if (key === 'up') ctx.setLineDash([4, 4])
    ctx.stroke()
    ctx.setLineDash([])
  }
}

function hover(event) {
  const points = props.points || []
  if (!layout || !points.length) return
  const index = Math.round(Math.min(1, Math.max(0, (event.offsetX - layout.left) / (layout.right - layout.left))) * (points.length - 1))
  tooltip.value = {
    x: Math.min(canvas.value.clientWidth - 152, Math.max(2, layout.x(index) - 70)),
    time: time(points[index].time, { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' }),
    down: rate(points[index].down).toFixed(2), up: rate(points[index].up).toFixed(2),
  }
}

onMounted(() => {
  observer = new ResizeObserver(draw)
  observer.observe(canvas.value)
  draw()
})
onBeforeUnmount(() => observer?.disconnect())
watch(() => props.points, () => { tooltip.value = null; nextTick(draw) })
</script>

<template>
  <div class="chart-area">
    <canvas ref="canvas" role="img" aria-label="上传和下载流量趋势，单位 Mbps" @pointermove="hover" @pointerleave="tooltip = null"></canvas>
    <div v-if="!points?.length" class="chart-empty">等待流量样本</div>
    <div v-if="tooltip" class="chart-tooltip" :style="{ left: tooltip.x + 'px' }">
      <strong>{{ tooltip.time }}</strong>
      <span>下载 {{ tooltip.down }} Mbps</span>
      <span>上传 {{ tooltip.up }} Mbps</span>
    </div>
  </div>
</template>
