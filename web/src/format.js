const timeFormat = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})

export function date(value) {
  if (!value || new Date(value).getTime() <= 0) return '—'
  return timeFormat.format(new Date(value))
}

export function size(value, decimals = 1) {
  if (value == null) return { value: '—', unit: '' }
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const exponent = value > 0 ? Math.min(4, Math.floor(Math.log10(value) / 3)) : 0
  return { value: (value / (1000 ** exponent)).toFixed(exponent ? decimals : 0), unit: units[exponent] }
}
