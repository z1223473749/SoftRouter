import { ref } from 'vue'

export function useManagedRecords(endpoint, name, notify) {
  const data = ref(null)
  const busy = ref(false)
  const loadError = ref('')

  async function load(acknowledge = false) {
    if (busy.value) return
    busy.value = true
    loadError.value = ''
    try {
      const response = await fetch(endpoint, { cache: 'no-store' })
      if (!response.ok) throw new Error()
      data.value = await response.json()
      if (acknowledge) notify('数据已刷新')
    } catch {
      loadError.value = `读取${name}失败，请刷新后重试。`
    } finally {
      busy.value = false
    }
  }

  async function update(method, key, record) {
    busy.value = true
    try {
      const path = key ? '/' + encodeURIComponent(key) : ''
      const options = { method }
      if (record) {
        options.headers = { 'Content-Type': 'application/json' }
        options.body = JSON.stringify(record)
      }
      const response = await fetch(endpoint + path, options)
      const result = await response.json().catch(() => null)
      if (!response.ok || !result) throw new Error(result?.error || '更新失败，请刷新后重试。')
      data.value = result
      loadError.value = ''
    } finally {
      busy.value = false
    }
  }

  return { data, busy, loadError, load, update }
}
