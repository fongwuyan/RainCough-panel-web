<template>
  <div class="nodes-page">
    <div class="np-toolbar">
      <div class="np-summary">
        <span class="np-count">{{ nodes.length }}</span><span class="np-muted">节点</span>
        <span class="np-divider"></span>
        <span class="np-online">{{ nodes.filter((n) => n.status === 'online').length }}</span><span class="np-muted">在线</span>
      </div>
      <div class="np-toolbar-actions">
        <button class="btn btn-sm" :disabled="busy" @click="load">刷新</button>
        <button class="btn btn-sm btn-primary" @click="showForm = !showForm">{{ showForm ? '收起' : '添加节点' }}</button>
      </div>
    </div>

    <div v-if="err" class="np-error">{{ err }}</div>

    <section v-if="showForm" class="node-form">
      <div class="node-form-head">
        <b>添加节点</b>
        <button class="btn btn-sm btn-ghost" @click="showForm = false">×</button>
      </div>
      <div class="node-form-grid">
        <label class="np-field"><span>名称</span><input v-model="form.name" placeholder="节点名称" /></label>
        <label class="np-field"><span>地址</span><input v-model="form.host" placeholder="192.168.2.143" /></label>
        <label class="np-field"><span>端口</span><input v-model.number="form.port" type="number" placeholder="8000" /></label>
        <label class="np-field"><span>分组</span><input v-model="form.group" placeholder="internal" /></label>
        <label class="np-field span2"><span>节点 Token</span><input v-model="form.token" type="password" placeholder="data/node_token" /></label>
        <label class="np-field"><span>SSH 用户</span><input v-model="form.ssh_user" placeholder="root" /></label>
        <label class="np-field"><span>SSH 密码</span><input v-model="form.ssh_password" type="password" placeholder="可留空" /></label>
        <label class="np-field span2"><span>MAC 地址（开机用）</span><input v-model="form.mac" placeholder="AA:BB:CC:DD:EE:FF" /></label>
        <label class="np-field"><span>权重</span><input v-model.number="form.weight" type="number" placeholder="1" /></label>
        <label class="np-field"><span>区域</span><input v-model="form.region" placeholder="office / cn-east" /></label>
        <label class="np-field"><span>角色（逗号）</span><input v-model="rolesText" placeholder="panel,ddos,rain-ai" /></label>
        <label class="np-field"><span>标签（逗号）</span><input v-model="tagsText" placeholder="prod,local" /></label>
        <label class="np-field span2"><span>DDoS Methods（逗号）</span><input v-model="methodsText" placeholder="http_get,http_post" /></label>
        <label class="np-field"><span>DDoS MaxConcurrency</span><input v-model.number="form.ddos.max_concurrency" type="number" /></label>
        <label class="np-field"><span>DDoS MaxPPS</span><input v-model.number="form.ddos.max_pps" type="number" /></label>
        <label class="np-field"><span>DDoS MaxDurationSec</span><input v-model.number="form.ddos.max_duration_sec" type="number" /></label>
        <label class="np-field"><span>DDoS MaxJobs</span><input v-model.number="form.ddos.max_jobs" type="number" /></label>
      </div>
      <div class="node-form-foot">
        <label class="np-check"><input v-model="form.publish" type="checkbox" /> 参与发布</label>
        <label class="np-check"><input v-model="form.enabled" type="checkbox" /> 启用</label>
        <label class="np-check"><input v-model="form.ddos.enabled" type="checkbox" /> 启用 DDoS capability</label>
        <span class="np-hint">f 节点请保持不参与发布</span>
        <span class="np-grow"></span>
        <button class="btn btn-sm" :disabled="busy" @click="sshTest">测试 SSH</button>
        <button class="btn btn-sm btn-primary" :disabled="busy" @click="save">保存节点</button>
      </div>
      <pre v-if="sshOut" class="np-pre">{{ sshOut }}</pre>
    </section>

    <div class="node-grid">
      <article v-for="n in nodes" :key="n.id" class="node-card" :class="n.status">
        <div class="node-head">
          <span class="node-dot" :class="n.status"></span>
          <div class="node-ident">
            <b>{{ n.name }}</b>
            <span class="node-host">{{ n.host }}:{{ n.port }}</span>
          </div>
          <span class="node-badge" :class="n.status">{{ statusText(n.status) }}</span>
        </div>
        <div class="node-badges">
          <span v-if="n.local" class="node-badge local">本地节点</span>
          <span v-if="n.local || n.panel_managed" class="node-badge panel">Panel</span>
          <span v-if="!n.publish" class="node-badge warn">不参与发布</span>
          <span v-if="!n.enabled" class="node-badge">已停用</span>
          <span v-if="n.group" class="node-badge">{{ n.group }}</span>
          <span v-for="r in (n.roles || [])" :key="'r'+r" class="node-badge">{{ r }}</span>
          <span v-if="(n.capabilities || []).includes('ddos')" class="node-badge ddos">DDoS</span>
          <span v-if="n.ddos" class="node-badge" :class="n.ddos.ready ? 'online' : 'warn'">DDoS {{ n.ddos.ready ? 'ready' : 'not ready' }}</span>
          <span v-for="c in ddosCaps(n)" :key="'c'+c" class="node-badge caps">{{ c }}</span>
        </div>
        <div class="node-facts">
          <div><span>版本</span><b>{{ n.version || '-' }}</b></div>
          <div><span>GPU</span><b>{{ n.gpu || '-' }}</b></div>
          <div><span>最近</span><b>{{ n.last_seen ? timeText(n.last_seen) : '-' }}</b></div>
          <div v-if="n.ddos"><span>DDoS Jobs</span><b>{{ n.ddos.current_jobs || 0 }} / {{ n.ddos.max_jobs || '-' }}</b></div>
          <div v-if="n.ddos"><span>DDoS Limits</span><b>{{ n.ddos.max_concurrency || 0 }}c / {{ n.ddos.max_pps || 0 }}pps</b></div>
          <div v-if="n.ddos"><span>DDoS Methods</span><b>{{ (n.ddos.methods || []).join(', ') || '-' }}</b></div>
        </div>
        <div v-if="n.ddos && (n.ddos.method_specs || []).length" class="node-msg" style="color:var(--text-muted)">
          方法数：{{ (n.ddos.methods || []).length }} · 分类：{{ [...new Set((n.ddos.method_specs || []).map(x => x.category))].join('/') }}
        </div>
        <div v-if="n.ddos && (n.ddos.unavailable_methods || []).length" class="node-msg">
          不可用：{{ (n.ddos.unavailable_methods || []).slice(0, 5).map(x => x.id).join(', ') }}{{ (n.ddos.unavailable_methods || []).length > 5 ? ' …' : '' }}
        </div>
        <div v-if="n.message" class="node-msg">{{ n.message }}</div>
        <div class="node-actions">
          <button class="btn btn-sm" :disabled="busy" @click="test(n)">测试</button>
          <button class="btn btn-sm" :disabled="busy" @click="edit(n)">编辑</button>
          <button class="btn btn-sm" v-if="!n.local" :disabled="busy" @click="install(n)">部署/升级</button>
          <button class="btn btn-sm" v-if="!n.local" :disabled="busy" @click="preflight(n)">预检</button>
          <button class="btn btn-sm" v-if="!n.local" :disabled="busy" @click="power(n, 'reboot')">重启</button>
          <button class="btn btn-sm" v-if="!n.local" :disabled="busy" @click="power(n, 'shutdown')">关机</button>
          <button class="btn btn-sm" v-if="!n.local" :disabled="busy" @click="power(n, 'poweron')">开机</button>
          <button class="btn btn-sm" :disabled="busy" @click="detailNode(n)">详情</button>
          <button class="btn btn-sm" v-if="n.ddos" :disabled="!(n.ddos.method_specs || []).length" :title="(n.ddos.method_specs || []).length ? '查看节点声明的 DDoS 方法与参数 Schema' : '先测试节点以拉取 DDoS capability 元数据'" @click="openMethods(n)">DDoS 方法</button>
          <button class="btn btn-sm btn-danger" v-if="!n.local && !n.panel_managed" :disabled="busy" @click="remove(n)">删除</button>
        </div>
      </article>
      <div v-if="!nodes.length" class="node-empty">还没有节点，点「添加节点」接入。</div>
    </div>

    <div v-if="detail" class="np-mask" @click.self="detail = null">
      <aside class="np-drawer">
        <div class="np-drawer-head">
          <b>{{ detailName }} · 状态</b>
          <button class="btn btn-sm btn-ghost" @click="detail = null">×</button>
        </div>
        <pre>{{ detail }}</pre>
      </aside>
    </div>

    <div v-if="methodsNode" class="np-mask" @click.self="methodsNode = null">
      <aside class="np-drawer ddos-drawer">
        <div class="np-drawer-head">
          <b>{{ methodsNode.name }} · DDoS 方法与参数</b>
          <button class="btn btn-sm btn-ghost" @click="methodsNode = null">×</button>
        </div>
        <div class="ddos-meta">
          <div><span>节点</span><b>{{ methodsNode.id }} · {{ methodsNode.host }}:{{ methodsNode.port }}</b></div>
          <div><span>可用方法</span><b>{{ (methodsNode.ddos.methods || []).length }} / {{ methodSpecs.length }}</b></div>
          <div><span>能力</span><b>{{ ddosCaps(methodsNode).join(' / ') || '-' }}</b></div>
          <div><span>不可用</span><b>{{ (methodsNode.ddos.unavailable_methods || []).length }}</b></div>
        </div>
        <div class="ddos-filters">
          <input v-model.trim="methodQuery" placeholder="搜索方法 ID / 名称 / 分类" />
          <select v-model="methodCategory">
            <option value="">全部分类</option>
            <option v-for="c in methodCategories" :key="c" :value="c">{{ c }}</option>
          </select>
          <span class="np-muted">匹配 {{ filteredMethods.length }} 项</span>
        </div>
        <div class="ddos-method-layout">
          <div class="ddos-method-list">
            <button v-for="sp in filteredMethods" :key="sp.id" class="ddos-method-item" :class="{ active: sp.id === selectedMethodId }" @click="selectedMethodId = sp.id">
              <span class="ddos-method-name"><b>{{ sp.name }}</b><code>{{ sp.id }}</code></span>
              <span class="ddos-method-tags"><em>{{ sp.category }}</em><em v-if="methodUnavailable(sp)" class="warn">不可用</em></span>
            </button>
            <div v-if="!filteredMethods.length" class="ddos-empty">没有匹配的方法</div>
          </div>
          <section v-if="selectedMethod" class="ddos-method-detail">
            <h3>{{ selectedMethod.name }}</h3>
            <code class="ddos-id">{{ selectedMethod.id }}</code>
            <div class="ddos-detail-badges">
              <span>{{ selectedMethod.category }}</span>
              <span>target: {{ selectedMethod.target_kind }}</span>
              <span>unit: {{ selectedMethod.unit }}</span>
              <span>priority: {{ selectedMethod.priority }}</span>
              <span v-if="selectedMethod.coming_soon" class="warn">coming soon</span>
            </div>
            <div v-if="methodUnavailable(selectedMethod)" class="ddos-reason">当前节点不可用：{{ methodUnavailable(selectedMethod) }}</div>
            <p v-if="selectedMethod.description" class="ddos-desc">{{ selectedMethod.description }}</p>
            <h4>能力要求</h4>
            <div v-if="(selectedMethod.requires || []).length" class="ddos-req-list"><span v-for="r in selectedMethod.requires" :key="r">{{ r }}</span></div>
            <div v-else class="np-muted">无额外能力要求</div>
            <h4>参数 Schema</h4>
            <table v-if="schemaRows(selectedMethod).length" class="ddos-schema-table">
              <thead><tr><th>参数</th><th>类型</th><th>默认值</th><th>约束</th><th>说明</th></tr></thead>
              <tbody>
                <tr v-for="row in schemaRows(selectedMethod)" :key="row.key">
                  <td><code>{{ row.key }}</code><span v-if="row.required" class="ddos-required">必填</span></td>
                  <td>{{ row.type }}</td>
                  <td class="ddos-default">{{ row.defaultValue }}</td>
                  <td>{{ row.constraints || '-' }}</td>
                  <td>{{ row.description || '-' }}</td>
                </tr>
              </tbody>
            </table>
            <div v-else class="np-muted">该方法没有额外参数，按 target 与通用 duration/concurrency/rate 运行。</div>
            <p class="ddos-footnote">Schema 来自节点 <code>/node/v1/ddos/capabilities</code> 的 <code>method_specs</code>。节点管理页只展示元数据；实际任务通过 <code>/api/ddos/jobs</code> 或后续 FRTool 表单发送。</p>
          </section>
          <section v-else class="ddos-method-detail ddos-empty">选择左侧方法查看参数</section>
        </div>
      </aside>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../../api'

const nodes = ref([])
const busy = ref(false)
const err = ref('')
const showForm = ref(false)
const detail = ref('')
const detailName = ref('')
const methodsNode = ref(null)
const methodQuery = ref('')
const methodCategory = ref('')
const selectedMethodId = ref('')
const methodSpecs = computed(() => (methodsNode.value && methodsNode.value.ddos && methodsNode.value.ddos.method_specs) || [])
const methodCategories = computed(() => [...new Set(methodSpecs.value.map((x) => x.category).filter(Boolean))].sort())
const filteredMethods = computed(() => {
  const q = methodQuery.value.toLowerCase()
  return methodSpecs.value.filter((sp) => {
    if (methodCategory.value && sp.category !== methodCategory.value) return false
    if (!q) return true
    return [sp.id, sp.name, sp.category, sp.target_kind, sp.unit].some((v) => String(v || '').toLowerCase().includes(q))
  })
})
const selectedMethod = computed(() => methodSpecs.value.find((sp) => sp.id === selectedMethodId.value) || null)
const unavailableMethodMap = computed(() => {
  const out = {}
  for (const x of ((methodsNode.value && methodsNode.value.ddos && methodsNode.value.ddos.unavailable_methods) || [])) out[x.id] = x.reason || 'unavailable'
  return out
})
const sshOut = ref('')
const trainNode = ref('')
const trainState = ref(null)
const trainDatasets = ref([])
const trainMsg = ref('')
const trainDataset = ref('')
const trainBase = ref('realistic')
const trainSteps = ref(800)
const trainRank = ref(16)
const trainAlpha = ref(16)
const trainLr = ref(0.0001)
const dsName = ref('')
const dsCaption = ref('')
const dsFiles = ref(null)
const dsMsg = ref('')
let trainTimer = null
const rolesText = ref('')
const tagsText = ref('')
const methodsText = ref('http_get,http_post,udp_flood,tcp_connect')
const form = reactive({
  id: '', name: 'f', host: '192.168.2.143', port: 8000, group: 'internal',
  token: '', ssh_user: 'f', ssh_password: '', publish: false, enabled: true,
  mac: '', weight: 1, region: '', tags: [],
  ddos: { enabled: false, methods: ['http_get', 'http_post', 'udp_flood', 'tcp_connect'], max_concurrency: 64, max_pps: 0, max_duration_sec: 300, max_jobs: 4 },
})
function splitList(s) { return String(s || '').split(',').map((x) => x.trim()).filter(Boolean) }
function edit(n) {
  Object.assign(form, {
    id: n.id || '', name: n.name || '', host: n.host || '', port: n.port || 8000,
    group: n.group || '', token: '', ssh_user: n.ssh_user || '', ssh_password: '',
    publish: !!n.publish, enabled: !!n.enabled, mac: n.mac || '', weight: n.weight || 1,
    region: n.region || '', tags: n.tags || [],
    ddos: { enabled: false, methods: ['http_get', 'http_post', 'udp_flood', 'tcp_connect'], max_concurrency: 64, max_pps: 0, max_duration_sec: 300, max_jobs: 4, ...(n.ddos || {}) },
  })
  rolesText.value = (n.roles || []).join(',')
  tagsText.value = (n.tags || []).join(',')
  methodsText.value = ((n.ddos && n.ddos.methods) || ['http_get', 'http_post', 'udp_flood', 'tcp_connect']).join(',')
  showForm.value = true
}

async function load() {
  err.value = ''
  try {
    const d = await api.nodes()
    nodes.value = (d && d.nodes) || []
  } catch (e) { err.value = e.message || String(e) }
}

async function save() {
  if (!form.name || !form.host) { err.value = '名称和地址必填'; return }
  busy.value = true
  try {
    const payload = { ...form, roles: splitList(rolesText.value), tags: splitList(tagsText.value), ddos: { ...form.ddos, methods: splitList(methodsText.value) } }
    if (payload.ddos && !payload.ddos.enabled && payload.capabilities && !payload.capabilities.includes('ddos')) {
      // keep explicit capabilities supplied by install flow; DDoS is appended by backend only when enabled
    }
    await api.nodeSave(payload)
    showForm.value = false
    form.id = ''
    form.token = ''
    form.ssh_password = ''
    await load()
  } catch (e) { err.value = e.message || String(e) } finally { busy.value = false }
}

async function test(n) {
  busy.value = true
  err.value = ''
  try {
    const d = await api.nodeTest(n.id)
    if (d && d.node) {
      const i = nodes.value.findIndex((x) => x.id === n.id)
      if (i >= 0) nodes.value[i] = d.node
      if (d.node.status !== 'online') err.value = (d.node.message || '节点离线')
    }
  } catch (e) { err.value = e.message || String(e) } finally { busy.value = false }
}

async function sshTest() {
  if (!form.host || !form.ssh_user || !form.ssh_password) { err.value = 'SSH 测试需要地址、用户、密码'; return }
  busy.value = true; err.value = ''; sshOut.value = '连接中…'
  try {
    const d = await api.nodeSSHTest({
      host: form.host, port: 22, user: form.ssh_user, password: form.ssh_password,
    })
    sshOut.value = d.ok ? d.output : ('失败：' + (d.error || '') + '\n' + (d.output || ''))
  } catch (e) { sshOut.value = '失败：' + (e.message || e) } finally { busy.value = false }
}

async function install(n) {
  if (!confirm(`通过 SSH 部署/升级节点「${n.name}」？节点服务会重启。`)) return
  busy.value = true; err.value = ''; sshOut.value = '部署中（上传节点包 → 解压 → 重启 → 健康检查）…'
  try {
    const d = await api.nodeInstall(n.id)
    sshOut.value = d.ok ? (d.output || '部署成功') : ('部署失败：' + (d.error || '') + '\n' + (d.output || ''))
    await load()
  } catch (e) { sshOut.value = '部署失败：' + (e.message || e) } finally { busy.value = false }
}

async function preflight(n) {
  busy.value = true; err.value = ''; sshOut.value = '预检中…'
  try {
    const d = await api.nodePreflight(n.id)
    sshOut.value = d.ok ? d.output : ('预检失败：' + (d.error || '') + '\n' + (d.output || ''))
  } catch (e) { sshOut.value = '预检失败：' + (e.message || e) } finally { busy.value = false }
}

async function detailNode(n) {  busy.value = true
  err.value = ''
  try {
    const d = await api.nodeStatus(n.id)
    detailName.value = n.name
    detail.value = JSON.stringify(d, null, 2)
  } catch (e) { err.value = e.message || String(e) } finally { busy.value = false }
}

async function power(n, action) {
  const label = action === 'shutdown' ? '关机' : action === 'reboot' ? '重启' : 'Wake-on-LAN 开机'
  if (!confirm(`对节点「${n.name}」执行${label}？`)) return
  busy.value = true; err.value = ''
  try {
    const d = await api.nodePower(n.id, action)
    if (d && d.ok === false) {
      err.value = `${label}失败：${d.error || ''}\n${d.output || ''}`
    } else {
      sshOut.value = `${label}：${(d && d.message) || '指令已发送'}`
      await load()
    }
  } catch (e) {
    err.value = `${label}失败：` + (e.message || e)
  } finally { busy.value = false }
}

async function remove(n) {
  if (!confirm(`删除节点「${n.name}」？`)) return
  busy.value = true
  try {
    await api.nodeDelete(n.id)
    await load()
  } catch (e) { err.value = e.message || String(e) } finally { busy.value = false }
}

function statusText(s) {
  return s === 'online' ? '在线' : s === 'offline' ? '离线' : '未检测'
}
function ddosCaps(n) {
  const c = (n.ddos && n.ddos.caps) || {}
  const out = []
  if (c.http) out.push('HTTP')
  if (c.tls) out.push('TLS')
  if (c.http2) out.push('HTTP/2')
  if (c.http3) out.push('HTTP/3')
  if (c.quic) out.push('QUIC')
  if (c.raw_socket) out.push('RAW')
  if (c.can_spoof_source) out.push('SPOOF')
  if (c.ipv6) out.push('IPv6')
  if (c.ipv6_raw) out.push('IPv6-RAW')
  if (c.ipv6_raw_hdrincl) out.push('IPv6-HDRINCL')
  if (c.l2_access) out.push('L2')
  return out
}
function openMethods(n) {
  methodsNode.value = n
  methodQuery.value = ''
  methodCategory.value = ''
  const specs = (n.ddos && n.ddos.method_specs) || []
  selectedMethodId.value = specs.length ? specs[0].id : ''
}
function methodUnavailable(sp) {
  return unavailableMethodMap.value[sp.id] || ''
}
function schemaRows(sp) {
  return Object.entries((sp && sp.params_schema) || {}).map(([key, raw]) => {
    const f = raw || {}
    const constraints = []
    if (Array.isArray(f.enum) && f.enum.length) constraints.push('enum: ' + f.enum.join(' | '))
    if (f.min !== undefined && f.min !== null) constraints.push('min ' + f.min)
    if (f.max !== undefined && f.max !== null) constraints.push('max ' + f.max)
    let defaultValue = '-'
    if (f.default !== undefined) {
      if (typeof f.default === 'string') defaultValue = f.default === '' ? '""' : f.default
      else defaultValue = JSON.stringify(f.default)
    }
    return {
      key, type: f.type || '-', required: !!f.required, description: f.description || '',
      constraints: constraints.join(', '), defaultValue,
    }
  })
}
function timeText(ts) {
  const d = new Date(ts * 1000)
  return d.toLocaleString()
}

async function loadTrain() {
  const nid = trainNode.value || (nodes.value[0] && nodes.value[0].id)
  if (!nid) return
  trainNode.value = nid
  try {
    const d = await api.nodeTrainState(nid)
    trainState.value = d.state || null
    trainDatasets.value = d.datasets || []
    if (!trainDataset.value && trainDatasets.value.length) trainDataset.value = trainDatasets.value[0].name || ''
    trainMsg.value = '已连接训练服务'
    await loadDatasets()
  } catch (e) { trainMsg.value = '训练服务不可用：' + (e.message || e) }
}
async function loadDatasets() {
  if (!trainNode.value) return
  try {
    const d = await api.nodeDatasets(trainNode.value)
    trainDatasets.value = d.datasets || []
    if (!trainDataset.value && trainDatasets.value.length) trainDataset.value = trainDatasets.value[0].name || ''
  } catch (e) { dsMsg.value = '数据集读取失败：' + (e.message || e) }
}
async function createDataset() {
  if (!dsName.value.trim()) { dsMsg.value = '数据集名不能为空'; return }
  try {
    await api.nodeDatasetCreate(trainNode.value, dsName.value.trim())
    trainDataset.value = dsName.value.trim()
    dsMsg.value = '已创建 ' + trainDataset.value
    dsName.value = ''
    await loadDatasets()
  } catch (e) { dsMsg.value = '创建失败：' + (e.message || e) }
}
function fileB64(f) {
  return new Promise((res, rej) => { const r = new FileReader(); r.onload = () => res(String(r.result)); r.onerror = rej; r.readAsDataURL(f) })
}
async function uploadDataset() {
  const files = dsFiles.value && dsFiles.value.files
  if (!trainDataset.value) { dsMsg.value = '先选择/新建数据集'; return }
  if (!files || !files.length) { dsMsg.value = '先选择图片'; return }
  dsMsg.value = '上传中…'
  let ok = 0
  for (const f of files) {
    try {
      const b64 = await fileB64(f)
      await api.nodeDatasetUpload(trainNode.value, trainDataset.value, f.name, b64, dsCaption.value)
      ok++
    } catch (e) { dsMsg.value = '上传失败 ' + f.name + '：' + (e.message || e) }
  }
  dsMsg.value = '已上传 ' + ok + ' 张到 ' + trainDataset.value
  if (dsFiles.value) dsFiles.value.value = ''
  await loadDatasets()
}
async function deleteDataset() {
  if (!trainDataset.value) return
  if (!confirm(`删除数据集「${trainDataset.value}」？`)) return
  try {
    await api.nodeDatasetDelete(trainNode.value, trainDataset.value)
    dsMsg.value = '已删除 ' + trainDataset.value
    trainDataset.value = ''
    await loadDatasets()
  } catch (e) { dsMsg.value = '删除失败：' + (e.message || e) }
}
async function startTrain() {
  if (!trainNode.value) { trainMsg.value = '先选节点'; return }
  if (!trainDataset.value) { trainMsg.value = '数据集不能为空'; return }
  trainMsg.value = '提交训练…'
  try {
    await api.nodeTrainStart(trainNode.value, {
      dataset: trainDataset.value, base_style: trainBase.value,
      steps: Number(trainSteps.value) || 800, rank: Number(trainRank.value) || 16,
      alpha: Number(trainAlpha.value) || 16, lr: Number(trainLr.value) || 1e-4,
    })
    trainMsg.value = '训练已启动'
    pollTrain()
  } catch (e) { trainMsg.value = '启动失败：' + (e.message || e) }
}
async function stopTrain() {
  try { await api.nodeTrainStop(trainNode.value); trainMsg.value = '已请求停止' } catch (e) { trainMsg.value = '停止失败：' + (e.message || e) }
}
function pollTrain() {
  if (trainTimer) clearInterval(trainTimer)
  trainTimer = setInterval(async () => {
    try {
      const d = await api.nodeTrainState(trainNode.value)
      trainState.value = d.state || null
      if (d.datasets && d.datasets.length) trainDatasets.value = d.datasets
      if (!trainState.value || !trainState.value.running) { clearInterval(trainTimer); trainTimer = null }
    } catch (e) { /* ignore */ }
  }, 2500)
}
function trainStatusText(s) {
  if (!s) return '未知'
  const m = { idle: '空闲', running: '训练中', stopping: '正在停止', done: '完成', error: '失败' }
  return m[s.status] || s.status
}

onMounted(load)
</script>

<style scoped>
.nodes-page { padding: 14px 18px 24px; color: var(--text); }
.np-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 10px; margin-bottom: 12px; }
.np-summary { display: flex; align-items: baseline; gap: 5px; font-size: 12px; color: var(--text-muted); }
.np-count, .np-online { font-size: 16px; font-weight: 700; color: var(--text); }
.np-online { color: var(--success, #2f9e44); }
.np-divider { width: 1px; height: 12px; background: var(--border); margin: 0 6px; }
.np-muted { color: var(--text-muted); font-size: 11px; }
.np-toolbar-actions { display: flex; align-items: center; gap: 6px; }
.np-error { color: var(--danger); border: 1px solid var(--danger); background: var(--danger-soft, rgba(245,83,79,.12)); padding: 7px 10px; border-radius: 6px; font-size: 12px; margin-bottom: 10px; }
.node-form { border: 1px solid var(--border); border-radius: 8px; background: var(--surface-2); padding: 12px; margin-bottom: 12px; }
.node-form-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 10px; font-size: 13px; }
.node-form-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px 10px; }
.np-field { display: flex; flex-direction: column; gap: 4px; font-size: 11px; color: var(--text-muted); }
.np-field.span2 { grid-column: span 2; }
.np-field input, .np-field select { height: 30px; background: var(--surface); border: 1px solid var(--border); border-radius: 5px; color: var(--text); padding: 5px 8px; font-size: 12px; min-width: 0; }
.np-field input:focus, .np-field select:focus { outline: none; border-color: var(--accent); }
.node-form-foot { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-top: 10px; font-size: 11px; }
.np-check { display: flex; align-items: center; gap: 5px; color: var(--text-muted); }
.np-hint { color: var(--text-muted); }
.np-grow { flex: 1; }
.np-pre { margin: 10px 0 0; max-height: 200px; overflow: auto; white-space: pre-wrap; background: var(--surface); border: 1px solid var(--border); border-radius: 6px; padding: 8px; font-size: 11px; }
.node-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(340px, 1fr)); gap: 10px; }
.node-card { border: 1px solid var(--border); border-radius: 8px; background: var(--surface-2); padding: 12px; min-width: 0; }
.node-head { display: flex; align-items: center; gap: 8px; min-width: 0; }
.node-dot { width: 7px; height: 7px; flex: 0 0 7px; border-radius: 50%; background: var(--text-faint); }
.node-dot.online { background: var(--success, #2f9e44); box-shadow: 0 0 0 3px rgba(47,158,68,.15); }
.node-dot.offline { background: var(--danger); }
.node-ident { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.node-ident b { font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node-host { font-family: var(--font-mono); font-size: 10px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node-badges { display: flex; gap: 4px; flex-wrap: wrap; margin: 7px 0; }
.node-badge { font-size: 10px; border: 1px solid var(--border); border-radius: 10px; padding: 1px 6px; color: var(--text-muted); }
.node-badge.online { color: var(--success, #2f9e44); border-color: var(--success, #2f9e44); }
.node-badge.offline { color: var(--danger); border-color: var(--danger); }
.node-badge.warn { color: var(--warning, #d9480f); border-color: var(--warning, #d9480f); }
.node-badge.local, .node-badge.panel { color: var(--accent); border-color: var(--accent); }
.node-badge.ddos { color: #a855f7; border-color: #a855f7; }
.node-facts { display: grid; grid-template-columns: repeat(3, 1fr); gap: 6px; border-top: 1px solid var(--border); border-bottom: 1px solid var(--border); padding: 7px 0; margin: 4px 0 8px; }
.node-facts div { min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.node-facts span { font-size: 10px; color: var(--text-muted); }
.node-facts b { font-size: 11px; font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node-msg { color: var(--danger); font-size: 11px; margin-bottom: 7px; line-height: 1.5; }
.node-actions { display: flex; flex-wrap: wrap; gap: 4px; }
.node-empty { grid-column: 1 / -1; text-align: center; color: var(--text-muted); border: 1px dashed var(--border); border-radius: 8px; padding: 28px; font-size: 12px; }
.np-mask { position: fixed; inset: 0; z-index: 90; background: rgba(0,0,0,.35); display: flex; justify-content: flex-end; }
.np-drawer { width: min(640px, 94vw); height: 100%; background: var(--bg, #11151c); border-left: 1px solid var(--border); display: flex; flex-direction: column; }
.np-drawer-head { display: flex; align-items: center; justify-content: space-between; padding: 10px 12px; border-bottom: 1px solid var(--border); font-size: 13px; }
.np-drawer pre { flex: 1; margin: 0; padding: 12px; overflow: auto; font-size: 11px; line-height: 1.55; }
.ddos-drawer { width: min(1040px, 97vw); }
.ddos-meta { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 14px; padding: 10px 12px; border-bottom: 1px solid var(--border); font-size: 11px; }
.ddos-meta div { display: flex; gap: 8px; min-width: 0; }
.ddos-meta span { color: var(--text-muted); flex: 0 0 64px; }
.ddos-meta b { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ddos-filters { display: flex; align-items: center; gap: 8px; padding: 8px 12px; border-bottom: 1px solid var(--border); }
.ddos-filters input, .ddos-filters select { height: 28px; background: var(--surface); border: 1px solid var(--border); border-radius: 5px; color: var(--text); padding: 4px 8px; font-size: 12px; }
.ddos-filters input { flex: 1; min-width: 0; }
.ddos-filters input:focus, .ddos-filters select:focus { outline: none; border-color: var(--accent); }
.ddos-method-layout { flex: 1; min-height: 0; display: grid; grid-template-columns: 290px minmax(0, 1fr); }
.ddos-method-list { overflow: auto; border-right: 1px solid var(--border); padding: 6px; display: flex; flex-direction: column; gap: 4px; }
.ddos-method-item { display: flex; align-items: center; justify-content: space-between; gap: 6px; width: 100%; text-align: left; background: transparent; border: 1px solid transparent; border-radius: 6px; color: var(--text); padding: 7px 8px; cursor: pointer; }
.ddos-method-item:hover { background: var(--surface-2); }
.ddos-method-item.active { background: var(--surface-2); border-color: var(--accent); }
.ddos-method-name { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.ddos-method-name b { font-size: 11px; font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ddos-method-name code { font-family: var(--font-mono); font-size: 9px; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ddos-method-tags { display: flex; gap: 3px; flex: 0 0 auto; }
.ddos-method-tags em { font-style: normal; font-size: 9px; border: 1px solid var(--border); border-radius: 8px; padding: 0 4px; color: var(--text-muted); }
.ddos-method-tags em.warn { color: var(--warning, #d9480f); border-color: var(--warning, #d9480f); }
.ddos-method-detail { overflow: auto; padding: 12px 14px; font-size: 12px; }
.ddos-method-detail h3 { margin: 0 0 2px; font-size: 15px; }
.ddos-method-detail h4 { margin: 14px 0 6px; font-size: 11px; color: var(--text-muted); font-weight: 600; }
.ddos-id { font-family: var(--font-mono); color: var(--text-muted); font-size: 11px; }
.ddos-detail-badges { display: flex; flex-wrap: wrap; gap: 4px; margin: 8px 0; }
.ddos-detail-badges span { font-size: 10px; border: 1px solid var(--border); border-radius: 9px; padding: 1px 6px; color: var(--text-muted); }
.ddos-detail-badges span.warn { color: var(--warning, #d9480f); border-color: var(--warning, #d9480f); }
.ddos-reason { background: var(--danger-soft, rgba(245,83,79,.12)); border: 1px solid var(--danger); color: var(--danger); border-radius: 6px; padding: 7px 9px; margin: 8px 0; }
.ddos-desc { color: var(--text-muted); line-height: 1.6; margin: 8px 0; }
.ddos-req-list { display: flex; flex-wrap: wrap; gap: 4px; }
.ddos-req-list span { background: var(--surface-2); border: 1px solid var(--border); border-radius: 5px; padding: 2px 6px; font-family: var(--font-mono); font-size: 10px; }
.ddos-schema-table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 11px; }
.ddos-schema-table th { text-align: left; color: var(--text-muted); font-weight: 500; border-bottom: 1px solid var(--border); padding: 5px 6px; }
.ddos-schema-table td { border-bottom: 1px solid var(--border); padding: 6px; vertical-align: top; overflow-wrap: anywhere; }
.ddos-schema-table th:nth-child(1) { width: 29%; } .ddos-schema-table th:nth-child(2) { width: 10%; } .ddos-schema-table th:nth-child(3) { width: 14%; } .ddos-schema-table th:nth-child(4) { width: 17%; } .ddos-schema-table th:nth-child(5) { width: 30%; }
.ddos-schema-table code { font-family: var(--font-mono); font-size: 10px; color: var(--text); }
.ddos-default { font-family: var(--font-mono); font-size: 10px; color: var(--accent); white-space: pre-wrap; }
.ddos-required { display: inline-block; margin-left: 5px; color: var(--danger); font-size: 9px; border: 1px solid var(--danger); border-radius: 3px; padding: 0 3px; }
.ddos-empty { color: var(--text-muted); padding: 16px; text-align: center; font-size: 12px; }
.ddos-footnote { margin: 16px 0 0; color: var(--text-muted); font-size: 10px; line-height: 1.6; border-top: 1px solid var(--border); padding-top: 10px; }
@media (max-width: 760px) { .ddos-method-layout { grid-template-columns: 1fr; } .ddos-method-list { max-height: 210px; border-right: 0; border-bottom: 1px solid var(--border); } .ddos-meta { grid-template-columns: 1fr; } }
@media (max-width: 900px) { .node-form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 560px) { .nodes-page { padding: 10px 12px 20px; } .node-form-grid { grid-template-columns: 1fr; } .np-field.span2 { grid-column: span 1; } .node-grid { grid-template-columns: 1fr; } }
</style>
