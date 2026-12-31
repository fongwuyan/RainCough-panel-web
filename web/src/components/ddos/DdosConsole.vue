<template>
  <div class="ddos-page">
    <div class="ddos-head">
      <div>
        <h2>DDoS 压力测试台</h2>
        <p class="ddos-sub">RainCough 自有任务下发与监控 · 方法目录来自各节点 capabilities / method_specs</p>
      </div>
      <div class="ddos-head-actions">
        <span v-if="key" class="ddos-key-ok">X-RC-Key ready</span>
        <span v-else class="ddos-key-wait">读取访问密钥…</span>
        <button class="btn btn-sm" :disabled="loading" @click="refreshAll">刷新目录</button>
      </div>
    </div>

    <div v-if="err" class="ddos-alert bad">{{ err }}</div>
    <div v-if="notice" class="ddos-alert ok">{{ notice }}</div>

    <div class="ddos-workbench">
      <aside class="ddos-methods">
        <div class="ddos-methods-head">
          <b>方法目录</b><span>{{ filteredMethods.length }} / {{ methods.length }}</span>
        </div>
        <input v-model.trim="methodQuery" class="ddos-input" placeholder="搜索 ID / 名称 / 分类 / target" />
        <select v-model="methodCategory" class="ddos-input">
          <option value="">全部分类</option>
          <option v-for="c in categories" :key="c" :value="c">{{ c }}</option>
        </select>
        <div class="ddos-method-list">
          <button v-for="m in filteredMethods" :key="m.id" class="ddos-method" :class="{ active: m.id === selectedId }" @click="selectMethod(m.id)">
            <span><b>{{ m.name || m.id }}</b><code>{{ m.id }}</code></span>
            <em :class="{ no: !(m.available_nodes || []).length }">{{ (m.available_nodes || []).length || '无' }} 节点</em>
          </button>
          <div v-if="!filteredMethods.length" class="ddos-empty">没有匹配方法</div>
        </div>
      </aside>

      <section class="ddos-form-panel">
        <div v-if="selectedMethod" class="ddos-method-title">
          <div>
            <h3>{{ selectedMethod.name || selectedMethod.id }}</h3>
            <code>{{ selectedMethod.id }}</code>
          </div>
          <div class="ddos-chips">
            <span>{{ selectedMethod.category }}</span><span>{{ selectedMethod.target_kind }}</span><span>{{ selectedMethod.unit }}</span><span>{{ selectedMethod.priority }}</span>
          </div>
        </div>
        <div v-if="selectedMethod && !(selectedMethod.available_nodes || []).length" class="ddos-alert bad">当前没有在线节点声明此方法。请检查节点能力开关或使用远程 Python 节点（如 TLS 重协商）。</div>
        <p v-if="selectedMethod && selectedMethod.description" class="ddos-sub">{{ selectedMethod.description }}</p>

        <template v-if="selectedMethod">
          <h4>任务参数</h4>
          <div class="ddos-grid">
            <label class="ddos-field span2"><span>目标 Target</span><input v-model.trim="form.target" class="ddos-input" :placeholder="targetPlaceholder" /></label>
            <label class="ddos-field"><span>时长（秒）</span><input v-model.number="form.duration_sec" type="number" min="1" max="300" class="ddos-input" /></label>
            <label class="ddos-field"><span>并发</span><input v-model.number="form.concurrency" type="number" min="1" max="64" class="ddos-input" /></label>
            <label class="ddos-field"><span>速率 PPS（0=不限）</span><input v-model.number="form.rate_pps" type="number" min="0" class="ddos-input" /></label>
            <label class="ddos-field"><span>Payload size</span><input v-model.number="form.payload_size" type="number" min="0" max="65507" class="ddos-input" /></label>
            <label class="ddos-field"><span>分发</span><select v-model="form.distribution" class="ddos-input"><option value="round_robin">round_robin</option></select></label>
            <label class="ddos-field span2"><span>请求体 Body（可选）</span><input v-model="form.body" class="ddos-input" placeholder="HTTP body / gRPC payload 填充" /></label>
          </div>

          <h4>执行节点</h4>
          <div class="ddos-node-picks">
            <label v-for="id in availableNodeIds" :key="id" class="ddos-check"><input v-model="form.node_ids" type="checkbox" :value="id" /> {{ id }}</label>
            <span v-if="!availableNodeIds.length" class="ddos-sub">无可用节点</span>
          </div>

          <template v-if="isReflection">
            <h4>反射 / 源地址</h4>
            <div class="ddos-grid">
              <label class="ddos-field span2"><span>Reflectors（逗号或换行分隔{{ selectedId === 'reflection_multi' ? '，必须带端口' : '，可省略默认端口' }}）</span><textarea v-model="reflectorsText" class="ddos-input" rows="2" placeholder="198.51.100.53:53, 198.51.100.123:123"></textarea></label>
              <label class="ddos-field"><span>spoof_source（可选）</span><input v-model.trim="spoofSource" class="ddos-input" placeholder="192.0.2.10" /></label>
              <label class="ddos-field"><span>spoof_range（可选）</span><input v-model.trim="spoofRange" class="ddos-input" placeholder="192.0.2.0/24" /></label>
            </div>
          </template>

          <template v-if="selectedId === 'reflection_multi'">
            <h4>混合向量 Vectors</h4>
            <div class="ddos-vectors">
              <div v-for="(v, i) in vectors" :key="i" class="ddos-vector-row">
                <select v-model="v.method" class="ddos-input">
                  <option v-for="m in amplificationMethods" :key="m.id" :value="m.id">{{ m.id }}</option>
                </select>
                <input v-model.number="v.weight" type="number" min="1" class="ddos-input ddos-weight" title="weight" />
                <input v-model="v.optionsText" class="ddos-input" placeholder='独立 options JSON，例如 {"dns":{"qname":"example.com"}}' />
                <button class="btn btn-sm btn-danger" @click="vectors.splice(i, 1)">删</button>
              </div>
              <button class="btn btn-sm" @click="vectors.push({ method: 'dns_amplification', weight: 1, optionsText: '{}' })">+ 添加向量</button>
            </div>
          </template>

          <template v-if="schemaFields.length">
            <h4>方法专属参数（Schema 驱动）</h4>
            <div class="ddos-grid">
              <label v-for="f in schemaFields" :key="f.key" class="ddos-field" :class="{ span2: f.wide }">
                <span>{{ f.key }} <em>{{ f.type }}</em><b v-if="f.required">必填</b></span>
                <label v-if="f.type === 'bool'" class="ddos-check"><input v-model="optionValues[f.key]" type="checkbox" /> 启用</label>
                <select v-else-if="f.enum && f.enum.length" v-model="optionValues[f.key]" class="ddos-input"><option v-for="x in f.enum" :key="x" :value="x">{{ x }}</option></select>
                <input v-else-if="f.type === 'int' || f.type === 'number'" v-model.number="optionValues[f.key]" type="number" class="ddos-input" :min="f.min" :max="f.max" />
                <textarea v-else v-model="optionValues[f.key]" class="ddos-input" :rows="f.wide ? 2 : 1"></textarea>
                <small v-if="f.default !== undefined">默认：{{ formatDefault(f.default) }}</small>
                <small v-if="f.description">{{ f.description }}</small>
              </label>
            </div>
          </template>
          <p v-else class="ddos-sub">此方法没有 method-specific options。</p>

          <div class="ddos-submit-row">
            <button class="btn btn-primary" :disabled="loading || !key || !availableNodeIds.length" @click="submit">下发任务</button>
            <button v-if="attackId && attack && isRunning(attack.state)" class="btn btn-danger" :disabled="loading" @click="stopAttack">停止当前任务</button>
            <span class="ddos-sub">实际下发 POST /api/ddos/jobs · 请求头 X-RC-Key · 不写入 localStorage</span>
          </div>
        </template>
        <div v-else class="ddos-empty">请选择左侧方法</div>
      </section>
    </div>

    <section class="ddos-result-panel">
      <div class="ddos-result-head">
        <h3>当前任务</h3><span v-if="attackId" class="ddos-sub">{{ attackId }}</span>
        <span v-if="attack" class="ddos-state" :class="attack.state">{{ attack.state }}</span>
      </div>
      <template v-if="attack">
        <div class="ddos-totals">
          <div><span>Requests Sent</span><b>{{ attack.totals?.requests_sent ?? 0 }}</b></div>
          <div><span>Success OK</span><b>{{ attack.totals?.requests_ok ?? 0 }}</b></div>
          <div><span>Errors</span><b>{{ attack.totals?.requests_err ?? 0 }}</b></div>
          <div><span>Bytes</span><b>{{ attack.totals?.bytes_sent ?? 0 }}</b></div>
          <div><span>Current PPS</span><b>{{ Number(attack.totals?.current_pps || 0).toFixed(2) }}</b></div>
        </div>
        <table class="ddos-table">
          <thead><tr><th>节点</th><th>Job</th><th>状态</th><th>Sent</th><th>OK</th><th>Err</th><th>Bytes</th><th>PPS</th><th>错误</th></tr></thead>
          <tbody><tr v-for="n in attack.nodes || []" :key="n.node_id + n.job_id"><td>{{ n.node_id }}</td><td><code>{{ n.job_id }}</code></td><td>{{ n.state }}</td><td>{{ n.requests_sent || 0 }}</td><td>{{ n.requests_ok || 0 }}</td><td>{{ n.requests_err || 0 }}</td><td>{{ n.bytes_sent || 0 }}</td><td>{{ Number(n.current_pps || 0).toFixed(2) }}</td><td class="ddos-err">{{ n.error || n.stop_reason || '' }}</td></tr></tbody>
        </table>
      </template>
      <div v-else class="ddos-empty">尚未下发任务</div>
    </section>

    <section class="ddos-result-panel">
      <div class="ddos-result-head"><h3>历史摘要</h3><button class="btn btn-sm" :disabled="!key" @click="loadHistory">刷新历史</button></div>
      <table v-if="history.length" class="ddos-table">
        <thead><tr><th>Attack</th><th>方法</th><th>目标</th><th>状态</th><th>节点</th><th>Sent</th><th>OK</th><th>Err</th><th>Bytes</th><th>开始</th></tr></thead>
        <tbody><tr v-for="h in history" :key="h.attack_id"><td><code>{{ h.attack_id }}</code></td><td>{{ h.method }}</td><td>{{ h.target }}</td><td>{{ h.state }}</td><td>{{ h.node_count }}</td><td>{{ h.requests_sent || 0 }}</td><td>{{ h.requests_ok || 0 }}</td><td>{{ h.requests_err || 0 }}</td><td>{{ h.bytes_sent || 0 }}</td><td>{{ timeText(h.started_at) }}</td></tr></tbody>
      </table>
      <div v-else class="ddos-empty">暂无历史</div>
    </section>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { api } from '../../api'

const key = ref('')
const loading = ref(false)
const err = ref('')
const notice = ref('')
const nodes = ref([])
const methods = ref([])
const history = ref([])
const selectedId = ref('')
const methodQuery = ref('')
const methodCategory = ref('')
const optionValues = reactive({})
const vectors = ref([])
const reflectorsText = ref('')
const spoofSource = ref('')
const spoofRange = ref('')
const attackId = ref('')
const attack = ref(null)
let timer = null

const form = reactive({ target: '', duration_sec: 10, concurrency: 1, rate_pps: 10, payload_size: 0, body: '', distribution: 'round_robin', node_ids: [] })

const selectedMethod = computed(() => methods.value.find((m) => m.id === selectedId.value) || null)
const categories = computed(() => [...new Set(methods.value.map((m) => m.category).filter(Boolean))].sort())
const filteredMethods = computed(() => {
  const q = methodQuery.value.toLowerCase()
  return methods.value.filter((m) => (!methodCategory.value || m.category === methodCategory.value) &&
    (!q || [m.id, m.name, m.category, m.target_kind, m.unit].some((x) => String(x || '').toLowerCase().includes(q))))
})
const availableNodeIds = computed(() => (selectedMethod.value && selectedMethod.value.available_nodes) || [])
const amplificationMethods = computed(() => methods.value.filter((m) => m.category === 'amplification'))
const isReflection = computed(() => selectedMethod.value && (selectedMethod.value.category === 'amplification' || selectedMethod.value.id === 'reflection_multi'))
const targetPlaceholder = computed(() => selectedMethod.value && selectedMethod.value.target_kind === 'url' ? 'https://127.0.0.1:8443/path' : '192.0.2.10:443')
const schemaFields = computed(() => {
  const schema = (selectedMethod.value && selectedMethod.value.params_schema) || {}
  return Object.entries(schema).filter(([k]) => k !== 'vectors').map(([k, f]) => ({
    key: k, type: f.type || 'string', enum: f.enum || [], default: f.default, min: f.min, max: f.max, required: !!f.required,
    description: f.description || '', wide: f.type === 'string[]' || f.type === 'object' || String(f.default || '').length > 60 || k === 'coap.payload',
  }))
})

function formatDefault(v) {
  if (Array.isArray(v)) return v.join(', ')
  if (v && typeof v === 'object') return JSON.stringify(v)
  return String(v)
}
function defaultText(f) {
  if (f.default === undefined) return f.type === 'bool' ? false : ''
  if (Array.isArray(f.default)) return f.default.join(', ')
  if (f.type === 'object' || (f.default && typeof f.default === 'object')) return JSON.stringify(f.default)
  return f.default
}
function selectMethod(id) {
  selectedId.value = id
  for (const k of Object.keys(optionValues)) delete optionValues[k]
  const m = methods.value.find((x) => x.id === id)
  if (!m) return
  for (const f of schemaFields.value) optionValues[f.key] = defaultText(f)
  form.node_ids = [...((m.available_nodes) || [])]
  if (!form.target) form.target = m.target_kind === 'url' ? 'https://127.0.0.1:443/' : '192.0.2.10:443'
  if (id === 'reflection_multi') {
    vectors.value = [
      { method: 'dns_amplification', weight: 2, optionsText: '{"dns":{"qname":"example.com","qtype":"ANY"}}' },
      { method: 'ntp_amplification', weight: 1, optionsText: '{"ntp":{"mode":"monlist"}}' },
    ]
    reflectorsText.value ||= '198.51.100.53:53, 198.51.100.123:123'
    if (!spoofSource.value && !spoofRange.value) spoofSource.value = '192.0.2.10'
  }
}
function splitParam(key) {
  const i = key.indexOf('.')
  return i > 0 ? [key.slice(0, i), key.slice(i + 1)] : ['options', key]
}
function convertValue(f, raw) {
  if (f.type === 'bool') return !!raw
  if (f.type === 'int' || f.type === 'number') return raw === '' || raw === null || raw === undefined ? undefined : Number(raw)
  if (f.type === 'string[]') return String(raw || '').split(',').map((x) => x.trim()).filter(Boolean)
  if (f.type === 'object') return raw && typeof raw === 'object' ? raw : undefined
  return raw === undefined || raw === null ? '' : String(raw)
}
function buildOptions() {
  const out = {}
  for (const f of schemaFields.value) {
    let v = convertValue(f, optionValues[f.key])
    if (v === undefined) continue
    if (f.type === 'string' && v === '' && f.default === undefined) continue
    const [section, name] = splitParam(f.key)
    if (!out[section] || typeof out[section] !== 'object') out[section] = {}
    out[section][name] = v
  }
  return out
}
function isRunning(state) { return state === 'running' || state === 'stopping' || state === 'queued' }
function timeText(ts) { return ts ? new Date(ts * 1000).toLocaleString() : '-' }

async function loadCatalog() {
  const [n, m] = await Promise.all([api.ddosNodes(key.value), api.ddosMethods(key.value)])
  nodes.value = (n && n.nodes) || []
  methods.value = (m && m.methods) || []
  if (!selectedId.value || !methods.value.some((x) => x.id === selectedId.value)) {
    const first = methods.value.find((x) => (x.available_nodes || []).length) || methods.value[0]
    if (first) selectMethod(first.id)
  }
}
async function loadHistory() {
  try { history.value = ((await api.ddosHistory(key.value, 50)) || {}).history || [] } catch (e) { err.value = e.message || String(e) }
}
async function refreshAll() {
  if (!key.value) return
  loading.value = true; err.value = ''; notice.value = ''
  try { await loadCatalog(); await loadHistory(); notice.value = `方法目录 ${methods.value.length} 项，在线节点 ${nodes.value.length} 个` }
  catch (e) { err.value = e.message || String(e) } finally { loading.value = false }
}
async function boot() {
  loading.value = true; err.value = ''
  try {
    const r = await api.panelRestKey()
    key.value = r.key || ''
    if (!key.value) throw new Error('面板未返回 X-RC-Key')
    await loadCatalog(); await loadHistory()
  } catch (e) { err.value = '读取 REST key / DDoS 控制面失败：' + (e.message || e) } finally { loading.value = false }
}

function parseJsonObject(text, label) {
  try { const v = JSON.parse(text || '{}'); if (!v || Array.isArray(v) || typeof v !== 'object') throw new Error('必须是 JSON 对象'); return v }
  catch (e) { throw new Error(label + ' JSON 无效：' + e.message) }
}
async function submit() {
  err.value = ''; notice.value = ''
  const m = selectedMethod.value
  if (!m) return err.value = '请选择方法'
  if (!form.target) return err.value = '请填写 target'
  if (!availableNodeIds.value.length) return err.value = '当前方法没有可用节点'
  const nodeIds = form.node_ids.filter((id) => availableNodeIds.value.includes(id))
  if (!nodeIds.length) return err.value = '至少选择一个支持此方法的节点'
  if (!confirm(`确认向 ${nodeIds.join(', ')} 下发 ${m.id}？目标 ${form.target}，持续 ${form.duration_sec}s。`)) return
  let payload
  try {
    payload = { target: form.target, method: m.id, duration_sec: Number(form.duration_sec), concurrency: Number(form.concurrency), rate_pps: Number(form.rate_pps), distribution: form.distribution, node_ids: nodeIds }
    if (Number(form.payload_size) > 0) payload.payload_size = Number(form.payload_size)
    if (form.body) payload.body = form.body
    if (isReflection.value) {
      const refs = reflectorsText.value.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean)
      if (!refs.length) throw new Error('反射方法必须填写 reflectors')
      payload.reflectors = refs
      if (spoofSource.value) payload.spoof_source = spoofSource.value
      if (spoofRange.value) payload.spoof_range = spoofRange.value
    }
    if (m.id === 'reflection_multi') {
      if (!vectors.value.length) throw new Error('reflection_multi 至少需要一个向量')
      payload.vectors = vectors.value.map((v, i) => ({ method: v.method, weight: Number(v.weight) || 1, options: parseJsonObject(v.optionsText, `向量 ${i + 1} options`) }))
    }
    const opts = buildOptions()
    if (Object.keys(opts).length) payload.options = opts
  } catch (e) { return err.value = e.message || String(e) }
  loading.value = true
  try {
    const r = await api.ddosStart(key.value, payload)
    attackId.value = r.attack_id
    notice.value = `任务已下发：${r.attack_id}，节点 ${ (r.targets || []).length } 个`
    await pollAttack()
  } catch (e) { err.value = '下发失败：' + (e.message || e) } finally { loading.value = false }
}
async function pollAttack() {
  if (!attackId.value) return
  try {
    attack.value = await api.ddosJob(key.value, attackId.value)
    if (isRunning(attack.value.state)) {
      clearTimeout(timer); timer = setTimeout(pollAttack, 1000)
    } else {
      clearTimeout(timer); timer = null; await loadHistory()
    }
  } catch (e) { err.value = '刷新任务状态失败：' + (e.message || e); clearTimeout(timer); timer = setTimeout(pollAttack, 2000) }
}
async function stopAttack() {
  if (!attackId.value || !confirm('停止当前任务？')) return
  loading.value = true; err.value = ''
  try { await api.ddosStop(key.value, attackId.value); notice.value = '停止指令已发送'; await pollAttack() }
  catch (e) { err.value = '停止失败：' + (e.message || e) } finally { loading.value = false }
}

onMounted(boot)
onUnmounted(() => { clearTimeout(timer) })
</script>

<style scoped>
.ddos-page { padding: 18px 20px 40px; color: var(--text); max-width: 1600px; margin: 0 auto; }
.ddos-head { display: flex; justify-content: space-between; align-items: center; gap: 14px; margin-bottom: 12px; }
.ddos-head h2 { margin: 0; font-size: 19px; }
.ddos-sub { color: var(--text-muted); font-size: 11px; margin: 3px 0; line-height: 1.55; }
.ddos-head-actions { display: flex; gap: 8px; align-items: center; }
.ddos-key-ok, .ddos-key-wait { font-size: 10px; border: 1px solid var(--border); border-radius: 10px; padding: 2px 8px; color: var(--success, #2f9e44); }
.ddos-key-wait { color: var(--warning, #d9480f); }
.ddos-alert { padding: 8px 10px; border-radius: 6px; font-size: 12px; margin-bottom: 10px; border: 1px solid var(--border); }
.ddos-alert.bad { color: var(--danger); border-color: var(--danger); background: var(--danger-soft, rgba(245,83,79,.12)); }
.ddos-alert.ok { color: var(--success, #2f9e44); border-color: var(--success, #2f9e44); background: rgba(47,158,68,.08); }
.ddos-workbench { display: grid; grid-template-columns: 300px minmax(0, 1fr); gap: 12px; align-items: start; }
.ddos-methods, .ddos-form-panel, .ddos-result-panel { background: var(--surface-2); border: 1px solid var(--border); border-radius: 8px; }
.ddos-methods { padding: 10px; display: flex; flex-direction: column; gap: 7px; }
.ddos-methods-head { display: flex; justify-content: space-between; font-size: 12px; color: var(--text-muted); }
.ddos-methods-head b { color: var(--text); }
.ddos-input { width: 100%; min-width: 0; background: var(--surface); border: 1px solid var(--border); border-radius: 5px; color: var(--text); padding: 5px 7px; font-size: 12px; box-sizing: border-box; }
textarea.ddos-input { resize: vertical; font-family: var(--font-mono); font-size: 11px; }
.ddos-input:focus { outline: none; border-color: var(--accent); }
.ddos-method-list { max-height: 660px; overflow: auto; display: flex; flex-direction: column; gap: 3px; }
.ddos-method { display: flex; justify-content: space-between; align-items: center; gap: 6px; text-align: left; border: 1px solid transparent; border-radius: 6px; background: transparent; color: var(--text); padding: 6px 7px; cursor: pointer; }
.ddos-method:hover { background: var(--surface); }
.ddos-method.active { border-color: var(--accent); background: var(--surface); }
.ddos-method span { display: flex; flex-direction: column; gap: 1px; min-width: 0; }
.ddos-method b { font-size: 11px; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ddos-method code { font-family: var(--font-mono); font-size: 9px; color: var(--text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ddos-method em { font-style: normal; font-size: 9px; border: 1px solid var(--border); border-radius: 8px; padding: 1px 5px; color: var(--success, #2f9e44); white-space: nowrap; }
.ddos-method em.no { color: var(--danger); border-color: var(--danger); }
.ddos-form-panel { padding: 14px 16px; }
.ddos-method-title { display: flex; justify-content: space-between; gap: 10px; align-items: start; }
.ddos-method-title h3 { margin: 0 0 2px; font-size: 16px; }
.ddos-method-title code { color: var(--text-muted); font-size: 11px; }
.ddos-chips { display: flex; flex-wrap: wrap; gap: 4px; justify-content: flex-end; }
.ddos-chips span { border: 1px solid var(--border); border-radius: 10px; padding: 1px 7px; font-size: 10px; color: var(--text-muted); }
.ddos-form-panel h4 { margin: 16px 0 6px; font-size: 11px; color: var(--text-muted); letter-spacing: .03em; text-transform: uppercase; }
.ddos-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 9px 10px; }
.ddos-field { display: flex; flex-direction: column; gap: 4px; font-size: 11px; color: var(--text-muted); min-width: 0; }
.ddos-field.span2 { grid-column: span 2; }
.ddos-field > span em { font-style: normal; color: var(--text-faint, var(--text-muted)); font-size: 9px; }
.ddos-field > span b { color: var(--danger); font-size: 9px; margin-left: 4px; }
.ddos-field small { font-size: 9px; color: var(--text-muted); line-height: 1.45; }
.ddos-check { display: inline-flex; align-items: center; gap: 5px; font-size: 11px; color: var(--text); }
.ddos-node-picks { display: flex; flex-wrap: wrap; gap: 8px 14px; }
.ddos-vectors { display: flex; flex-direction: column; gap: 6px; }
.ddos-vector-row { display: grid; grid-template-columns: 190px 76px minmax(0, 1fr) auto; gap: 6px; align-items: center; }
.ddos-weight { text-align: right; }
.ddos-submit-row { display: flex; align-items: center; gap: 10px; margin-top: 16px; flex-wrap: wrap; }
.ddos-result-panel { margin-top: 12px; padding: 12px 14px; }
.ddos-result-head { display: flex; align-items: center; gap: 10px; }
.ddos-result-head h3 { margin: 0; font-size: 14px; }
.ddos-state { font-size: 10px; border: 1px solid var(--border); border-radius: 9px; padding: 1px 7px; margin-left: auto; }
.ddos-state.running { color: var(--warning, #d9480f); border-color: var(--warning, #d9480f); }
.ddos-state.completed { color: var(--success, #2f9e44); border-color: var(--success, #2f9e44); }
.ddos-state.failed { color: var(--danger); border-color: var(--danger); }
.ddos-totals { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 8px; margin: 10px 0; }
.ddos-totals div { border: 1px solid var(--border); border-radius: 6px; padding: 7px 9px; display: flex; flex-direction: column; gap: 2px; }
.ddos-totals span { font-size: 10px; color: var(--text-muted); }
.ddos-totals b { font-size: 15px; }
.ddos-table { width: 100%; border-collapse: collapse; font-size: 11px; margin-top: 8px; }
.ddos-table th { text-align: left; color: var(--text-muted); font-weight: 500; border-bottom: 1px solid var(--border); padding: 5px 6px; white-space: nowrap; }
.ddos-table td { border-bottom: 1px solid var(--border); padding: 6px; vertical-align: top; }
.ddos-table code { font-family: var(--font-mono); font-size: 10px; }
.ddos-err { color: var(--danger); overflow-wrap: anywhere; }
.ddos-empty { text-align: center; color: var(--text-muted); padding: 20px; font-size: 12px; }
@media (max-width: 1050px) { .ddos-workbench { grid-template-columns: 240px minmax(0, 1fr); } .ddos-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 760px) { .ddos-page { padding: 12px; } .ddos-head { align-items: flex-start; flex-direction: column; } .ddos-workbench { grid-template-columns: 1fr; } .ddos-method-list { max-height: 230px; } .ddos-grid { grid-template-columns: 1fr; } .ddos-field.span2 { grid-column: span 1; } .ddos-vector-row { grid-template-columns: 1fr; } .ddos-totals { grid-template-columns: repeat(2, minmax(0, 1fr)); } .ddos-result-panel { overflow-x: auto; } }
</style>
