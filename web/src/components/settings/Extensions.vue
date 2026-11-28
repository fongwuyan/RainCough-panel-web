<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { api } from '../../api'

const tab = ref('installed')
const loading = ref(false)
const busy = ref('')
const err = ref('')
const ok = ref('')
const data = ref({ installed: [], available: [], updates: [], sources: [], feed: {}, catalog_version: '' })
const catalogOpen = ref(false)
const catalog = ref({ catalog_version: '', codes: [] })
const uiOpen = ref(false)
const uiUrl = ref('')
const settingsOpen = ref(false)
const settingsPage = ref({ title: '', description: '', sections: [] })
const configOpen = ref(false)
const configId = ref('')
const configText = ref('{}')
const auditEvents = ref([])
const auditLoading = ref(false)
const auditAction = ref('')
const auditId = ref('')
const dialog = reactive({
  open: false,
  title: '',
  message: '',
  details: [],
  danger: false,
  confirmLabel: '确认',
  input: false,
  inputLabel: '',
  inputValue: '',
  inputError: '',
})
let dialogResolve = null

function askDialog(opts) {
  return new Promise((resolve) => {
    dialog.title = opts.title || '确认'
    dialog.message = opts.message || ''
    dialog.details = opts.details || []
    dialog.danger = !!opts.danger
    dialog.confirmLabel = opts.confirmLabel || '确认'
    dialog.input = !!opts.input
    dialog.inputLabel = opts.inputLabel || ''
    dialog.inputValue = ''
    dialog.inputError = ''
    dialog.open = true
    dialogResolve = resolve
  })
}

function closeDialog(value) {
  dialog.open = false
  const resolve = dialogResolve
  dialogResolve = null
  if (resolve) resolve(value)
}

function confirmDialog() {
  if (dialog.input && !dialog.inputValue.trim()) {
    dialog.inputError = '请输入内容'
    return
  }
  closeDialog(dialog.input ? dialog.inputValue.trim() : true)
}

const editing = ref('')
const form = reactive({ name: '', urls: '', trust: 'trusted', public_key: '', priority: 0, enabled: true })

const installed = computed(() => data.value.installed || [])
const available = computed(() => data.value.available || [])
const updates = computed(() => data.value.updates || [])
const sources = computed(() => data.value.sources || [])
const conflicts = computed(() => data.value.conflicts || [])

function flash(msg, isOk = true) {
  if (isOk) { ok.value = msg; err.value = '' } else { err.value = msg; ok.value = '' }
  setTimeout(() => { if (ok.value === msg) ok.value = ''; if (err.value === msg) err.value = '' }, 4000)
}

async function load() {
  loading.value = true
  try {
    data.value = await api.extensions()
    window.dispatchEvent(new CustomEvent('rc-extensions-changed'))
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    loading.value = false
  }
}

async function refreshFeed() {
  busy.value = 'refresh'
  try {
    await api.extensionRefresh()
    await load()
    flash('官方源已刷新')
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function install(item) {
  const integrated = item.integration && item.integration.mode === 'integrated'
  const impacts = (item.integration && item.integration.impacts || []).join('、')
  const perms = (item.permissions || []).join('、')
  const highRisk = (item.permissions || []).some((p) => ['http.response.register', 'api.routes.register', 'filesystem.write', 'shell.exec'].includes(p))
  const accepted = await askDialog({
    title: integrated ? '安装集成扩展' : '安装扩展',
    message: integrated
      ? `「${item.name}」会影响面板主体：${impacts || '未声明影响点'}。`
      : `确认安装「${item.name}」？`,
    details: [
      `版本：${item.version}`,
      `来源：${item.source_id || '-'}`,
      `权限：${perms || '无'}`,
    ],
    input: highRisk,
    inputLabel: highRisk ? `高风险权限，请输入扩展 ID「${item.id}」确认` : '',
    confirmLabel: '安装',
  })
  if (!accepted) return
  if (highRisk && accepted !== item.id) {
    return flash('高风险权限确认未通过', false)
  }
  busy.value = 'install:' + item.id
  try {
    await api.extensionInstall(item.id, item.version, true, highRisk ? accepted : '')
    await load()
    flash(`已安装 ${item.name}`)
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

function isSidecar(rec) {
  return rec.runtime && rec.runtime.type === 'sidecar'
}

async function startStop(rec) {
  busy.value = 'runtime:' + rec.id
  try {
    if (rec.running) await api.extensionStop(rec.id)
    else await api.extensionStart(rec.id)
    await load()
    flash(rec.running ? '扩展已停止' : '扩展已启动')
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function toggle(rec) {
  busy.value = 'toggle:' + rec.id
  try {
    if (rec.enabled) await api.extensionDisable(rec.id)
    else await api.extensionEnable(rec.id)
    await load()
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function remove(rec) {
  const accepted = await askDialog({
    title: '卸载扩展',
    message: `确认卸载「${rec.name}」？`,
    details: ['会删除该扩展全部版本目录，配置保留。'],
    danger: true,
    confirmLabel: '卸载',
  })
  if (!accepted) return
  busy.value = 'remove:' + rec.id
  try {
    await api.extensionRemove(rec.id)
    await load()
    flash(`已卸载 ${rec.name}`)
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function rollback(rec) {
  const accepted = await askDialog({
    title: '回滚扩展',
    message: `回滚「${rec.name}」到 ${rec.previous}？`,
    details: ['当前版本会保留，可再次回滚。'],
    confirmLabel: '回滚',
  })
  if (!accepted) return
  busy.value = 'rollback:' + rec.id
  try {
    await api.extensionRollback(rec.id)
    await load()
    flash(`已回滚 ${rec.name}`)
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function pin(rec, sourceId) {
  try {
    await api.extensionPin(rec.id, sourceId)
    await load()
    flash(sourceId ? `已固定来源 ${sourceId}` : '已取消来源固定')
  } catch (e) {
    flash(e.message || String(e), false)
  }
}

async function openCatalog(rec) {
  try {
    catalog.value = await api.extensionCatalog(rec.id)
    catalogOpen.value = true
  } catch (e) {
    flash(e.message || String(e), false)
  }
}

function openExtension(rec) {
  const pages = rec.contributes && rec.contributes.ui_pages
  const entry = Array.isArray(pages) && pages.length ? pages[0].entry || pages[0].path : 'ui/index.html'
  if (!entry) return flash('这个扩展没有页面入口', false)
  uiUrl.value = `/api/extensions/${encodeURIComponent(rec.id)}/ui/${String(entry).replace(/^\/+/, '')}`
  uiOpen.value = true
}

async function openSettings(rec) {
  const pages = rec.contributes && rec.contributes.settings_pages
  if (!Array.isArray(pages) || !pages.length) return flash('这个扩展没有设置页', false)
  try {
    settingsPage.value = await api.extensionSettings(rec.id, pages[0].entry || 'page.json')
    settingsOpen.value = true
  } catch (e) {
    flash(e.message || String(e), false)
  }
}

async function openConfig(rec) {
  try {
    const d = await api.extensionConfig(rec.id)
    configId.value = rec.id
    configText.value = JSON.stringify(d.config || {}, null, 2)
    configOpen.value = true
  } catch (e) {
    flash(e.message || String(e), false)
  }
}

async function saveConfig() {
  try {
    const cfg = JSON.parse(configText.value || '{}')
    await api.extensionConfigSave(configId.value, cfg)
    configOpen.value = false
    flash('扩展配置已保存')
  } catch (e) {
    flash(e.message || '配置不是合法 JSON', false)
  }
}

async function loadAudit() {
  auditLoading.value = true
  try {
    const d = await api.extensionAudit(200, auditAction.value, auditId.value)
    auditEvents.value = d.events || []
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    auditLoading.value = false
  }
}

function exportAudit() {
  const blob = new Blob([JSON.stringify(auditEvents.value, null, 2)], { type: 'application/json' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = 'extension-audit.json'
  a.click()
  URL.revokeObjectURL(a.href)
}

function editSource(s) {
  editing.value = s.id
  form.name = s.name || ''
  form.urls = (s.urls || []).join('\n')
  form.trust = s.trust || 'trusted'
  form.public_key = s.public_key || ''
  form.priority = Number(s.priority) || 0
  form.enabled = s.enabled !== false
  tab.value = 'sources'
}

function resetSource() {
  editing.value = ''
  form.name = ''
  form.urls = ''
  form.trust = 'trusted'
  form.public_key = ''
  form.priority = 0
  form.enabled = true
}

async function saveSource() {
  const body = {
    name: form.name.trim(),
    urls: form.urls.split(/\s+/).map(x => x.trim()).filter(Boolean),
    trust: form.trust,
    public_key: form.public_key.trim(),
    priority: Number(form.priority) || 0,
    enabled: !!form.enabled,
  }
  if (!body.name || !body.urls.length) return flash('名称和 URL 不能为空', false)
  busy.value = 'source'
  try {
    if (editing.value) await api.extensionSourceUpdate(editing.value, body)
    else await api.extensionSourceCreate(body)
    resetSource()
    await load()
    flash('来源已保存')
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function testSource(s) {
  busy.value = 'test:' + s.id
  try {
    await api.extensionSourceTest(s.id)
    flash(`来源可用：${s.name}`)
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function refreshSource(s) {
  busy.value = 'source:' + s.id
  try {
    await api.extensionSourceRefresh(s.id)
    await load()
    flash(`已刷新：${s.name}`)
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

async function deleteSource(s) {
  if (s.id === 'official') return
  const accepted = await askDialog({
    title: '删除扩展来源',
    message: `确认删除来源「${s.name}」？`,
    details: [s.urls.join('、')],
    danger: true,
    confirmLabel: '删除',
  })
  if (!accepted) return
  busy.value = 'source:' + s.id
  try {
    await api.extensionSourceDelete(s.id)
    await load()
  } catch (e) {
    flash(e.message || String(e), false)
  } finally {
    busy.value = ''
  }
}

function modeLabel(rec) {
  return rec.integration && rec.integration.mode === 'integrated' ? '影响面板' : '独立扩展'
}

function modeClass(rec) {
  return rec.integration && rec.integration.mode === 'integrated' ? 'warn' : 'ok'
}

onMounted(load)
</script>

<template>
  <div class="page ext-page">
    <div class="ext-head">
      <div>
        <h1>扩展</h1>
        <p class="sub">官方与自定义签名源 · 独立扩展 / 影响面板</p>
      </div>
      <div class="flex" style="gap:8px;">
        <button class="btn" :disabled="loading" @click="load">刷新</button>
        <button class="btn btn-primary" :disabled="busy === 'refresh'" @click="refreshFeed">
          {{ busy === 'refresh' ? '刷新中…' : '刷新扩展源' }}
        </button>
      </div>
    </div>

    <div v-if="err" class="error">{{ err }}</div>
    <div v-if="ok" class="ok-msg">{{ ok }}</div>
    <div v-if="conflicts.length" class="warn-msg">
      来源冲突：{{ conflicts.join('；') }}
    </div>

    <div class="ext-tabs">
      <button :class="{ on: tab === 'installed' }" @click="tab = 'installed'">
        已安装 <b>{{ installed.length }}</b>
      </button>
      <button :class="{ on: tab === 'available' }" @click="tab = 'available'">
        可安装 <b>{{ available.length }}</b>
      </button>
      <button :class="{ on: tab === 'updates' }" @click="tab = 'updates'">
        更新 <b>{{ updates.length }}</b>
      </button>
      <button :class="{ on: tab === 'audit' }" @click="tab = 'audit'; loadAudit()">
        审计
      </button>
      <button :class="{ on: tab === 'sources' }" @click="tab = 'sources'">
        来源 <b>{{ sources.length }}</b>
      </button>
    </div>

    <div v-if="tab === 'installed'">
      <div v-if="!installed.length" class="empty">还没有安装扩展</div>
      <div v-for="rec in installed" :key="rec.id" class="ext-card">
        <div class="ext-main">
          <div class="ext-title">
            {{ rec.name || rec.id }}
            <span class="badge" :class="modeClass(rec)">{{ modeLabel(rec) }}</span>
            <span v-if="!rec.enabled" class="badge muted">已停用</span>
            <span v-if="isSidecar(rec)" class="badge" :class="rec.running ? 'ok' : 'warn'">{{ rec.running ? '运行中' : '已停止' }}</span>
          </div>
          <div class="ext-desc">{{ rec.summary || rec.id }} · v{{ rec.version }} · {{ rec.source_id }}</div>
          <div class="ext-meta">
            <span>影响点：{{ (rec.integration && rec.integration.impacts || []).join('、') || '无' }}</span>
            <span v-if="rec.catalog_version">目录：{{ rec.catalog_version }}</span>
          </div>
        </div>
        <div class="ext-actions">
          <button v-if="rec.id === 'response-codes'" class="btn btn-sm" @click="openCatalog(rec)">目录</button>
          <button v-if="rec.contributes && rec.contributes.settings_pages && rec.contributes.settings_pages.length" class="btn btn-sm" @click="openSettings(rec)">设置</button>
          <button class="btn btn-sm" @click="openConfig(rec)">配置</button>
          <button v-if="rec.contributes && rec.contributes.ui_pages && rec.contributes.ui_pages.length" class="btn btn-sm" @click="openExtension(rec)">打开</button>
          <button v-if="rec.previous" class="btn btn-sm" :disabled="!!busy" @click="rollback(rec)">回滚</button>
          <select v-if="sources.length > 1" class="select" :value="rec.source_id" @change="pin(rec, $event.target.value)">
            <option v-for="s in sources" :key="s.id" :value="s.id">{{ s.id }}</option>
          </select>
          <button v-if="isSidecar(rec)" class="btn btn-sm" :disabled="!!busy" @click="startStop(rec)">{{ rec.running ? '停止' : '启动' }}</button>
          <button class="btn btn-sm" :disabled="!!busy" @click="toggle(rec)">{{ rec.enabled ? '停用' : '启用' }}</button>
          <button class="btn btn-sm btn-danger" :disabled="!!busy" @click="remove(rec)">卸载</button>
        </div>
      </div>
    </div>

    <div v-if="tab === 'available'">
      <div v-if="!available.length" class="empty">没有可安装的扩展；先刷新扩展源</div>
      <div v-for="item in available" :key="item.source_id + ':' + item.id + ':' + item.version" class="ext-card">
        <div class="ext-main">
          <div class="ext-title">
            {{ item.name || item.id }}
            <span class="badge" :class="item.integration && item.integration.mode === 'integrated' ? 'warn' : 'ok'">
              {{ item.integration && item.integration.mode === 'integrated' ? '影响面板' : '独立扩展' }}
            </span>
          </div>
          <div class="ext-desc">{{ item.summary || item.description || item.id }} · v{{ item.version }}</div>
          <div class="ext-meta">
            <span>来源：{{ item.source_id }}</span>
            <span>影响点：{{ (item.integration && item.integration.impacts || []).join('、') || '无' }}</span>
          </div>
        </div>
        <div class="ext-actions">
          <button class="btn btn-sm btn-primary" :disabled="!!busy" @click="install(item)">安装</button>
        </div>
      </div>
    </div>

    <div v-if="tab === 'updates'">
      <div v-if="!updates.length" class="empty">没有可用更新</div>
      <div v-for="item in updates" :key="'u:' + item.id + ':' + item.version" class="ext-card">
        <div class="ext-main">
          <div class="ext-title">
            {{ item.name || item.id }}
            <span class="badge warn">更新</span>
          </div>
          <div class="ext-desc">v{{ item.version }} · {{ item.summary || item.description }}</div>
          <div class="ext-meta"><span>来源：{{ item.source_id }}</span></div>
        </div>
        <div class="ext-actions">
          <button class="btn btn-sm btn-primary" :disabled="!!busy" @click="install(item)">更新</button>
        </div>
      </div>
    </div>

    <div v-if="tab === 'audit'">
      <div class="flex" style="gap:8px;margin-bottom:10px;">
        <input v-model="auditAction" class="input" placeholder="动作，如 install" style="max-width:180px" />
        <input v-model="auditId" class="input" placeholder="扩展 ID" style="max-width:220px" />
        <button class="btn btn-sm" @click="loadAudit">筛选</button>
        <button class="btn btn-sm" @click="exportAudit">导出 JSON</button>
      </div>
      <div v-if="auditLoading" class="hint">加载审计…</div>
      <div v-else-if="!auditEvents.length" class="empty">暂无扩展审计记录</div>
      <div v-else class="ext-catalog">
        <div v-for="(ev, i) in auditEvents" :key="i" class="ext-code-row">
          <code>{{ new Date(ev.time * 1000).toLocaleString() }}</code>
          <strong>{{ ev.action }}</strong>
          <span>{{ ev.id }} · {{ ev.source_id || '-' }} · {{ ev.detail || '' }} · {{ ev.ok ? 'OK' : 'FAIL' }}</span>
        </div>
      </div>
    </div>

    <div v-if="tab === 'sources'">
      <div class="ext-card">
        <div class="ext-main">
          <div class="ext-title">{{ editing ? '编辑来源' : '添加来源' }}</div>
          <div class="ext-form">
            <input class="input" v-model="form.name" placeholder="名称" />
            <textarea class="input" v-model="form.urls" rows="2" placeholder="https://…/extensions/"></textarea>
            <select class="select" v-model="form.trust">
              <option value="trusted">自定义签名源</option>
              <option value="official">官方镜像</option>
              <option value="dev">开发源</option>
            </select>
            <textarea class="input" v-model="form.public_key" rows="2" placeholder="Ed25519 公钥（自定义源必填）"></textarea>
            <input class="input" type="number" v-model.number="form.priority" placeholder="优先级" />
            <div class="flex" style="gap:8px;">
              <button class="btn btn-primary" :disabled="busy === 'source'" @click="saveSource">保存</button>
              <button class="btn" @click="resetSource">取消</button>
            </div>
          </div>
        </div>
      </div>
      <div v-for="s in sources" :key="s.id" class="ext-card">
        <div class="ext-main">
          <div class="ext-title">
            {{ s.name }}
            <span class="badge" :class="s.trust === 'official' ? 'ok' : 'muted'">{{ s.trust }}</span>
            <span class="badge" :class="s.status === 'ok' ? 'ok' : 'warn'">{{ s.status || 'unknown' }}</span>
          </div>
          <div class="ext-desc mono">{{ (s.urls || []).join('  ') }}</div>
          <div class="ext-meta">
            <span>优先级 {{ s.priority }}</span>
            <span v-if="s.last_error">{{ s.last_error }}</span>
          </div>
        </div>
        <div class="ext-actions">
          <button class="btn btn-sm" :disabled="!!busy" @click="testSource(s)">测试</button>
          <button class="btn btn-sm" :disabled="!!busy" @click="refreshSource(s)">刷新</button>
          <button class="btn btn-sm" @click="editSource(s)">编辑</button>
          <button v-if="s.id !== 'official'" class="btn btn-sm btn-danger" :disabled="!!busy" @click="deleteSource(s)">删除</button>
        </div>
      </div>
    </div>
    <div v-if="catalogOpen" class="ext-modal" @click.self="catalogOpen = false">
      <div class="ext-modal-box">
        <div class="ext-title">
          响应码目录
          <span class="badge muted">{{ catalog.catalog_version }}</span>
          <span style="margin-left:auto"><button class="btn btn-sm" @click="catalogOpen = false">关闭</button></span>
        </div>
        <div class="ext-catalog">
          <div v-for="c in catalog.codes" :key="c.code" class="ext-code-row">
            <code>{{ c.code }}</code>
            <span>{{ c.message || c.message_key }}</span>
            <span class="badge muted">HTTP {{ c.http }}</span>
          </div>
        </div>
      </div>
    </div>
    <div v-if="dialog.open" class="ext-modal" @click.self="closeDialog(false)">
      <div class="ext-modal-box ext-dialog-box">
        <div class="ext-title">
          {{ dialog.title }}
          <span style="margin-left:auto"><button class="btn btn-sm" @click="closeDialog(false)">取消</button></span>
        </div>
        <p v-if="dialog.message" class="ext-dialog-msg">{{ dialog.message }}</p>
        <div v-if="dialog.details.length" class="ext-dialog-details">
          <div v-for="(line, i) in dialog.details" :key="i">{{ line }}</div>
        </div>
        <div v-if="dialog.input" class="ext-dialog-input">
          <label>{{ dialog.inputLabel }}</label>
          <input
            v-model="dialog.inputValue"
            class="input"
            autofocus
            @keyup.enter="confirmDialog"
          />
          <div v-if="dialog.inputError" class="error">{{ dialog.inputError }}</div>
        </div>
        <div class="flex" style="justify-content:flex-end;gap:8px;margin-top:14px;">
          <button class="btn btn-sm" @click="closeDialog(false)">取消</button>
          <button class="btn btn-sm" :class="dialog.danger ? 'btn-danger' : 'btn-primary'" @click="confirmDialog">
            {{ dialog.confirmLabel }}
          </button>
        </div>
      </div>
    </div>
    <div v-if="configOpen" class="ext-modal" @click.self="configOpen = false">
      <div class="ext-modal-box">
        <div class="ext-title">
          扩展配置 · {{ configId }}
          <span style="margin-left:auto"><button class="btn btn-sm" @click="configOpen = false">取消</button></span>
        </div>
        <textarea v-model="configText" class="input" rows="18" style="width:100%;margin-top:10px;font-family:var(--mono,monospace);font-size:12px;"></textarea>
        <div class="flex" style="justify-content:flex-end;margin-top:8px;">
          <button class="btn btn-primary" @click="saveConfig">保存配置</button>
        </div>
      </div>
    </div>
    <div v-if="settingsOpen" class="ext-modal" @click.self="settingsOpen = false">      <div class="ext-modal-box">
        <div class="ext-title">
          {{ settingsPage.title || '扩展设置' }}
          <span style="margin-left:auto"><button class="btn btn-sm" @click="settingsOpen = false">关闭</button></span>
        </div>
        <p v-if="settingsPage.description" class="ext-desc">{{ settingsPage.description }}</p>
        <div class="ext-catalog">
          <div v-for="(s, i) in settingsPage.sections || []" :key="i" class="ext-code-row">
            <strong>{{ s.title }}</strong>
            <span>{{ s.value }}</span>
            <span />
          </div>
        </div>
      </div>
    </div>
    <div v-if="uiOpen" class="ext-modal" @click.self="uiOpen = false">
      <div class="ext-ui-box">
        <div class="ext-title">
          扩展页面
          <span style="margin-left:auto"><button class="btn btn-sm" @click="uiOpen = false">关闭</button></span>
        </div>
        <iframe :src="uiUrl" class="ext-ui-frame" sandbox="allow-scripts allow-forms"></iframe>
      </div>
    </div>
  </div>
</template>

<style scoped>
.ext-page { padding: 18px 22px 28px; }
.ext-head { display: flex; justify-content: space-between; gap: 12px; align-items: flex-start; }
.ext-head h1 { margin: 0; font-size: 22px; }
.ext-head .sub { margin: 4px 0 0; color: var(--text-muted); font-size: 12px; }
.ext-tabs { display: flex; gap: 6px; margin: 14px 0 12px; }
.ext-tabs button { border: 1px solid var(--border); background: var(--bg-card); color: var(--text-muted); border-radius: 8px; padding: 6px 12px; font-size: 12px; cursor: pointer; }
.ext-tabs button.on { color: var(--text); border-color: var(--accent); background: var(--bg-soft, var(--bg-card)); }
.ext-tabs b { font-weight: 600; margin-left: 4px; }
.ext-card { display: flex; gap: 12px; justify-content: space-between; align-items: flex-start; border: 1px solid var(--border); border-radius: 10px; background: var(--bg-card); padding: 12px 14px; margin-bottom: 8px; }
.ext-main { min-width: 0; flex: 1; }
.ext-title { display: flex; gap: 8px; align-items: center; font-size: 14px; font-weight: 600; }
.ext-desc { color: var(--text-muted); font-size: 12px; margin-top: 4px; overflow-wrap: anywhere; }
.ext-meta { display: flex; gap: 12px; flex-wrap: wrap; color: var(--text-muted); font-size: 11px; margin-top: 5px; }
.ext-actions { display: flex; gap: 5px; flex-wrap: wrap; justify-content: flex-end; }
.ext-form { display: grid; gap: 7px; margin-top: 8px; max-width: 720px; }
.ext-form textarea { resize: vertical; }
.badge { font-size: 10px; font-weight: 500; border-radius: 5px; padding: 2px 6px; border: 1px solid var(--border); color: var(--text-muted); }
.badge.ok { color: #2f9e44; border-color: rgba(47,158,68,.4); }
.badge.warn { color: #d97706; border-color: rgba(217,119,6,.4); }
.badge.muted { opacity: .65; }
.ok-msg { color: #2f9e44; font-size: 12px; margin: 8px 0; }
.warn-msg { color: #d97706; font-size: 12px; margin: 8px 0; }
.empty { color: var(--text-muted); font-size: 12px; padding: 18px 0; }
.flex { display: flex; align-items: center; }
.mono { font-family: var(--mono, monospace); }
.ext-modal { position: fixed; inset: 0; z-index: 50; background: rgba(0,0,0,.45); display: flex; align-items: center; justify-content: center; padding: 20px; }
.ext-modal-box { width: min(760px, 100%); max-height: 80vh; overflow: auto; border: 1px solid var(--border); border-radius: 12px; background: #fff; color: var(--text); padding: 14px; }
:global(:root[data-theme="dark"] .ext-modal-box) { background: #050505; color: #f5f5f5; }
:global(:root[data-theme="yuluo"] .ext-modal-box) { background: transparent; color: #fff; backdrop-filter: blur(22px); -webkit-backdrop-filter: blur(22px); }
.ext-dialog-box { width: min(520px, 100%); }
.ext-dialog-msg { margin: 12px 0 0; font-size: 13px; line-height: 1.6; overflow-wrap: anywhere; }
.ext-dialog-details { margin-top: 10px; border: 1px solid var(--border); border-radius: 8px; padding: 9px 11px; color: var(--text-muted); font-size: 12px; line-height: 1.8; }
.ext-dialog-input { margin-top: 12px; }
.ext-dialog-input label { display: block; color: var(--text-muted); font-size: 12px; margin-bottom: 6px; }
.ext-dialog-input input { width: 100%; }
.ext-catalog { margin-top: 10px; }
.ext-code-row { display: grid; grid-template-columns: 170px 1fr 80px; gap: 10px; align-items: center; padding: 5px 0; border-bottom: 1px solid var(--border); font-size: 12px; }
.ext-code-row code { color: var(--accent); }
.ext-ui-box { width: min(1100px, 100%); height: 80vh; border: 1px solid var(--border); border-radius: 12px; background: #fff; color: var(--text); padding: 10px; display: flex; flex-direction: column; }
:global(:root[data-theme="dark"] .ext-ui-box) { background: #050505; color: #f5f5f5; }
:global(:root[data-theme="yuluo"] .ext-ui-box) { background: transparent; color: #fff; backdrop-filter: blur(22px); -webkit-backdrop-filter: blur(22px); }
.ext-ui-frame { width: 100%; flex: 1; border: 0; background: #111; margin-top: 8px; border-radius: 8px; }
</style>
