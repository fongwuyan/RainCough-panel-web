<script setup>
import { ref, computed, onMounted } from 'vue'
import { api } from '../../api'

const loading = ref(false)
const err = ref('')
const catalog = ref({ catalog_version: '', codes: [], sources: {} })
const q = ref('')

const filtered = computed(() => {
  const s = q.value.trim().toLowerCase()
  const list = catalog.value.codes || []
  if (!s) return list
  return list.filter((c) => (c.code + ' ' + (c.message || '') + ' ' + (c.message_key || '')).toLowerCase().includes(s))
})
const pluginSources = computed(() => Object.entries(catalog.value.sources || {}).filter(([k]) => k !== 'core'))

async function load() {
  loading.value = true
  err.value = ''
  try {
    catalog.value = await api.responseCodesCatalog()
  } catch (e) {
    err.value = e.message || String(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="rc-page">
    <div class="rc-head">
      <div>
        <h1>响应码</h1>
        <p class="sub">面板内置码表 · 插件可注册自己的响应码</p>
      </div>
      <button class="btn btn-sm" :disabled="loading" @click="load">刷新</button>
    </div>

    <div v-if="err" class="error">{{ err }}</div>

    <div class="rc-cards">
      <div class="rc-card">
        <div class="rc-k">目录版本</div>
        <div class="rc-v">{{ catalog.catalog_version || '—' }}</div>
      </div>
      <div class="rc-card">
        <div class="rc-k">响应码</div>
        <div class="rc-v">{{ (catalog.codes || []).length }}</div>
      </div>
      <div class="rc-card">
        <div class="rc-k">插件注册源</div>
        <div class="rc-v">{{ pluginSources.length }}</div>
      </div>
    </div>

    <div class="rc-panel">
      <div class="rc-panel-hd">
        <strong>插件注册入口</strong>
        <span>插件 manifest 增加 response_codes，或调用 API 注册</span>
      </div>
      <pre class="rc-pre">POST /api/response-codes/register
{
  "plugin": "myplugin",
  "codes": [
    { "code": "RC-MYPLUGIN-001", "kind": "error", "http": 502, "message": "..." }
  ]
}</pre>
      <div v-if="pluginSources.length" class="rc-sources">
        <span v-for="[name, n] in pluginSources" :key="name" class="rc-chip">{{ name }} · {{ n }}</span>
      </div>
      <div v-else class="muted">暂无插件注册响应码</div>
    </div>

    <div class="rc-toolbar">
      <input v-model="q" class="input" placeholder="筛选 code / 说明" />
      <span class="muted">{{ filtered.length }} 条</span>
    </div>

    <div class="rc-table">
      <div class="rc-row rc-th">
        <span>Code</span><span>HTTP</span><span>类型</span><span>说明</span>
      </div>
      <div v-for="c in filtered" :key="c.code" class="rc-row">
        <code>{{ c.code }}</code>
        <span>{{ c.http }}</span>
        <span>{{ c.kind }}</span>
        <span>{{ c.message || c.message_key || '' }}</span>
      </div>
      <div v-if="!filtered.length" class="muted" style="padding:18px 0">没有匹配的响应码</div>
    </div>
  </div>
</template>

<style scoped>
.rc-page { padding: 18px 22px 28px; }
.rc-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
.rc-head h1 { margin: 0; font-size: 22px; }
.rc-head .sub { margin: 4px 0 0; color: var(--text-muted); font-size: 12px; }
.rc-cards { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; margin: 16px 0; }
.rc-card { border: 1px solid var(--border); border-radius: 10px; background: var(--surface); padding: 12px 14px; }
.rc-k { color: var(--text-muted); font-size: 11px; }
.rc-v { font-size: 22px; font-weight: 700; margin-top: 5px; }
.rc-panel { border: 1px solid var(--border); border-radius: 10px; background: var(--surface); padding: 12px 14px; }
.rc-panel-hd { display: flex; gap: 8px; align-items: baseline; flex-wrap: wrap; }
.rc-panel-hd span { color: var(--text-muted); font-size: 12px; }
.rc-pre { background: var(--surface-2); border-radius: 8px; padding: 10px 12px; font-size: 12px; overflow: auto; color: var(--text-muted); }
.rc-sources { display: flex; gap: 6px; flex-wrap: wrap; margin-top: 8px; }
.rc-chip { border: 1px solid var(--border); border-radius: 999px; padding: 2px 8px; font-size: 11px; color: var(--text-muted); }
.rc-toolbar { display: flex; align-items: center; gap: 10px; margin: 16px 0 8px; }
.rc-toolbar .input { max-width: 320px; }
.rc-table { border: 1px solid var(--border); border-radius: 10px; overflow: hidden; background: var(--surface); }
.rc-row { display: grid; grid-template-columns: 170px 70px 90px 1fr; gap: 10px; padding: 7px 12px; border-bottom: 1px solid var(--border); font-size: 12px; align-items: center; }
.rc-row:last-child { border-bottom: 0; }
.rc-th { color: var(--text-muted); background: var(--surface-2); font-size: 11px; }
.rc-row code { color: var(--accent); }
.muted { color: var(--text-muted); font-size: 12px; }
</style>
