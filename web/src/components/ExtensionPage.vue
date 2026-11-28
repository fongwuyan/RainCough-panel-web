<script setup>
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'

const route = useRoute()
const ext = ref(null)
const err = ref('')
const frame = ref('')

function uiEntry(rec) {
  const pages = rec && rec.contributes && rec.contributes.ui_pages
  if (Array.isArray(pages) && pages.length) {
    return pages[0].entry || pages[0].path || 'ui/index.html'
  }
  return 'ui/index.html'
}

onMounted(async () => {
  try {
    const d = await api.extensions()
    const id = String(route.params.id || '')
    ext.value = (d.installed || []).find((x) => x.id === id) || null
    if (!ext.value) {
      err.value = '扩展未安装或已停用'
      return
    }
    frame.value = `/api/extensions/${encodeURIComponent(id)}/ui/${String(uiEntry(ext.value)).replace(/^\/+/, '')}`
  } catch (e) {
    err.value = e.message || String(e)
  }
})
</script>

<template>
  <div class="ext-host">
    <div v-if="err" class="hint" style="padding:20px">{{ err }}</div>
    <iframe v-else-if="frame" :src="frame" class="ext-host-frame" sandbox="allow-scripts allow-forms"></iframe>
    <div v-else class="hint" style="padding:20px">加载扩展…</div>
  </div>
</template>

<style scoped>
.ext-host { height: calc(100vh - 66px); padding: 12px; }
.ext-host-frame { width: 100%; height: 100%; border: 0; border-radius: 10px; background: #111; }
</style>
