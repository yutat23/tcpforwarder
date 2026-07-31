import './style.css';
import './app.css';

import {
  DeleteRule,
  ExportConfig,
  GetAutoLaunchState,
  GetState,
  GetVersion,
  ImportConfig,
  RevealConfig,
  SaveRule,
  SetAutoLaunchEnabled,
  SetRuleEnabled,
} from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime';

const emptyRule = () => ({
  id: '',
  name: '',
  group: 'Default',
  listenHost: '127.0.0.1',
  listenPort: 8080,
  targetHost: 'localhost',
  targetPort: 80,
  enabled: true,
  notes: '',
});

let state = { rules: [], logs: [] };
let selectedId = '';
let query = '';
let form = emptyRule();
let message = '';
let autoLaunchState = { enabled: false, available: false, message: 'Checking launch at login...' };
const scaleOptions = [70, 80, 90, 100, 110];
let uiScale = loadUiScale();
document.documentElement.style.zoom = `${uiScale}%`;

document.querySelector('#app').innerHTML = `
  <main class="shell">
    <header class="topbar">
      <div>
        <p class="eyebrow">macOS TCP port forwarding</p>
        <div class="app-title">
          <h1>tcpforwarder</h1>
          <span class="version" id="appVersion" aria-label="Application version">v...</span>
        </div>
      </div>
      <div class="top-actions">
        <label class="scale-control" title="Display scale (⌘/Ctrl +, -, 0)">
          <span>Zoom</span>
          <select id="uiScale" aria-label="Display scale">
            ${scaleOptions.map((scale) => `<option value="${scale}">${scale}%</option>`).join('')}
          </select>
        </label>
        <label class="auto-launch" id="autoLaunchLabel">
          <input id="autoLaunch" type="checkbox" />
          <span>Launch at login</span>
        </label>
        <button class="secondary" id="importBtn" title="Import rules">Import</button>
        <button class="secondary" id="exportBtn" title="Export rules">Export</button>
        <button class="icon-button" id="configBtn" title="Open config folder">...</button>
      </div>
    </header>

    <section class="status-strip" id="summary"></section>

    <section class="workspace">
      <aside class="rules-pane">
        <div class="pane-head">
          <h2>Rules</h2>
          <button class="primary" id="newBtn">New Rule</button>
        </div>
        <input class="search" id="search" placeholder="Search name, group, host, port" />
        <div class="rule-list" id="ruleList"></div>
      </aside>

      <section class="editor-pane">
        <div class="editor-head">
          <div>
            <p class="eyebrow">Forwarding rule</p>
            <h2 id="editorTitle">New Rule</h2>
          </div>
          <div class="editor-actions">
            <label class="switch">
              <input id="enabled" type="checkbox" />
              <span></span>
            </label>
            <button class="danger" id="deleteBtn">Delete</button>
          </div>
        </div>

        <form id="ruleForm" class="form-grid">
          <label>
            <span>Name</span>
            <input id="name" autocomplete="off" placeholder="Local web app" />
          </label>
          <label>
            <span>Group</span>
            <input id="group" autocomplete="off" placeholder="Default" />
          </label>
          <label>
            <span>Listen host</span>
            <input id="listenHost" autocomplete="off" placeholder="127.0.0.1" />
          </label>
          <label>
            <span>Listen port</span>
            <input id="listenPort" type="number" min="1" max="65535" />
          </label>
          <label>
            <span>Target host</span>
            <input id="targetHost" autocomplete="off" placeholder="localhost" />
          </label>
          <label>
            <span>Target port</span>
            <input id="targetPort" type="number" min="1" max="65535" />
          </label>
          <label class="wide">
            <span>Notes</span>
            <textarea id="notes" rows="2" placeholder="Optional context for this route"></textarea>
          </label>
          <div class="wide form-actions">
            <p id="message" class="message"></p>
            <button class="primary" type="submit">Save Rule</button>
          </div>
        </form>

        <section class="logs">
          <div class="pane-head">
            <h2>Activity</h2>
            <span class="muted">Latest 200 events</span>
          </div>
          <div id="logs" class="log-list"></div>
        </section>
      </section>
    </section>
  </main>
`;

const els = {
  summary: document.querySelector('#summary'),
  ruleList: document.querySelector('#ruleList'),
  search: document.querySelector('#search'),
  editorTitle: document.querySelector('#editorTitle'),
  enabled: document.querySelector('#enabled'),
  deleteBtn: document.querySelector('#deleteBtn'),
  ruleForm: document.querySelector('#ruleForm'),
  message: document.querySelector('#message'),
  logs: document.querySelector('#logs'),
  importBtn: document.querySelector('#importBtn'),
  exportBtn: document.querySelector('#exportBtn'),
  configBtn: document.querySelector('#configBtn'),
  newBtn: document.querySelector('#newBtn'),
  autoLaunch: document.querySelector('#autoLaunch'),
  autoLaunchLabel: document.querySelector('#autoLaunchLabel'),
  uiScale: document.querySelector('#uiScale'),
  appVersion: document.querySelector('#appVersion'),
};

els.uiScale.value = String(uiScale);

const fields = ['name', 'group', 'listenHost', 'listenPort', 'targetHost', 'targetPort', 'notes']
  .reduce((acc, id) => ({ ...acc, [id]: document.querySelector(`#${id}`) }), {});

Object.entries(fields).forEach(([id, input]) => {
  input.addEventListener('input', () => {
    form[id] = input.type === 'number' ? Number(input.value) : input.value;
  });
});

function applyState(next) {
  state = {
    rules: next?.rules || [],
    logs: next?.logs || [],
  };
  if (selectedId && !state.rules.some((rule) => rule.id === selectedId)) {
    selectNew();
  } else if (selectedId) {
    const fresh = state.rules.find((rule) => rule.id === selectedId);
    form = {
      ...form,
      enabled: fresh.enabled,
      status: fresh.status,
      error: fresh.error,
      createdAt: fresh.createdAt,
      updatedAt: fresh.updatedAt,
    };
  }
  render();
}

function render() {
  renderAutoLaunch();
  renderSummary();
  renderRuleList();
  renderForm();
  renderLogs();
}

function renderAutoLaunch() {
  els.autoLaunch.checked = Boolean(autoLaunchState.enabled);
  els.autoLaunch.disabled = !autoLaunchState.available && !autoLaunchState.enabled;
  els.autoLaunchLabel.title = autoLaunchState.message || '';
}

function renderSummary() {
  const running = state.rules.filter((rule) => rule.status === 'running').length;
  const stopped = state.rules.filter((rule) => rule.status === 'stopped').length;
  const errors = state.rules.filter((rule) => rule.status === 'error').length;
  els.summary.innerHTML = `
    <div><strong>${state.rules.length}</strong><span>Total rules</span></div>
    <div><strong>${running}</strong><span>Running</span></div>
    <div><strong>${stopped}</strong><span>Stopped</span></div>
    <div><strong>${errors}</strong><span>Needs attention</span></div>
  `;
}

function renderRuleList() {
  const needle = query.trim().toLowerCase();
  const rules = state.rules.filter((rule) => {
    const haystack = `${rule.name} ${rule.group} ${rule.listenHost} ${rule.listenPort} ${rule.targetHost} ${rule.targetPort}`.toLowerCase();
    return haystack.includes(needle);
  });

  els.ruleList.innerHTML = rules.length ? rules.map((rule) => {
    const active = rule.id === selectedId ? 'active' : '';
    const status = rule.status || 'stopped';
    return `
      <button class="rule-row ${active}" data-id="${escapeAttr(rule.id)}">
        <span class="status-dot ${status}"></span>
        <span class="rule-main">
          <strong>${escapeHtml(rule.name)}</strong>
          <small>${escapeHtml(rule.group || 'Default')}</small>
        </span>
        <span class="route">${escapeHtml(rule.listenHost)}:${rule.listenPort}<br>${escapeHtml(rule.targetHost)}:${rule.targetPort}</span>
      </button>
    `;
  }).join('') : '<div class="empty">No matching rules</div>';

  els.ruleList.querySelectorAll('.rule-row').forEach((row) => {
    row.addEventListener('click', () => {
      const rule = state.rules.find((item) => item.id === row.dataset.id);
      if (rule) {
        selectedId = rule.id;
        form = { ...rule };
        message = '';
        render();
      }
    });
  });
}

function renderForm() {
  els.editorTitle.textContent = form.id ? form.name || 'Untitled Rule' : 'New Rule';
  fields.name.value = form.name || '';
  fields.group.value = form.group || '';
  fields.listenHost.value = form.listenHost || '';
  fields.listenPort.value = form.listenPort || '';
  fields.targetHost.value = form.targetHost || '';
  fields.targetPort.value = form.targetPort || '';
  fields.notes.value = form.notes || '';
  els.enabled.checked = Boolean(form.enabled);
  els.deleteBtn.disabled = !form.id;
  els.message.textContent = message || (form.error ? form.error : '');
  els.message.className = `message ${form.error ? 'error' : ''}`;
}

function renderLogs() {
  const logs = [...state.logs].reverse();
  els.logs.innerHTML = logs.length ? logs.map((log) => {
    const rule = state.rules.find((item) => item.id === log.ruleId);
    return `
      <div class="log-line ${escapeAttr(log.level)}">
        <time title="${escapeAttr(log.time)}">${escapeHtml(formatLogTime(log.time))}</time>
        <span>${escapeHtml(log.level)}</span>
        <p>${escapeHtml(rule?.name || 'system')}: ${escapeHtml(log.message)}</p>
      </div>
    `;
  }).join('') : '<div class="empty">No activity yet</div>';
}

function readForm() {
  return {
    ...form,
    name: fields.name.value.trim(),
    group: fields.group.value.trim() || 'Default',
    listenHost: fields.listenHost.value.trim() || '127.0.0.1',
    listenPort: Number(fields.listenPort.value),
    targetHost: fields.targetHost.value.trim(),
    targetPort: Number(fields.targetPort.value),
    enabled: els.enabled.checked,
    notes: fields.notes.value.trim(),
  };
}

function selectNew() {
  selectedId = '';
  form = emptyRule();
  message = '';
}

els.newBtn.addEventListener('click', () => {
  selectNew();
  render();
  fields.name.focus();
});

els.search.addEventListener('input', (event) => {
  query = event.target.value;
  renderRuleList();
});

els.uiScale.addEventListener('change', () => {
  applyUiScale(Number(els.uiScale.value));
});

document.addEventListener('keydown', (event) => {
  if (!event.metaKey && !event.ctrlKey) return;
  if (!['+', '=', '-', '0'].includes(event.key)) return;
  event.preventDefault();
  if (event.key === '0') {
    applyUiScale(100);
    return;
  }
  const currentIndex = scaleOptions.indexOf(uiScale);
  const direction = event.key === '-' ? -1 : 1;
  const nextIndex = Math.min(scaleOptions.length - 1, Math.max(0, currentIndex + direction));
  applyUiScale(scaleOptions[nextIndex]);
});

els.autoLaunch.addEventListener('change', async () => {
  const requested = els.autoLaunch.checked;
  els.autoLaunch.disabled = true;
  try {
    autoLaunchState = await SetAutoLaunchEnabled(requested);
    message = requested ? 'Launch at login enabled' : 'Launch at login disabled';
  } catch (error) {
    message = String(error);
    try {
      autoLaunchState = await GetAutoLaunchState();
    } catch {
      autoLaunchState = { enabled: false, available: false, message };
    }
  }
  render();
});

els.enabled.addEventListener('change', async () => {
  form.enabled = els.enabled.checked;
  if (!form.id) {
    renderForm();
    return;
  }
  try {
    applyState(await SetRuleEnabled(form.id, form.enabled));
    const fresh = state.rules.find((rule) => rule.id === form.id);
    if (fresh) {
      form = {
        ...form,
        enabled: fresh.enabled,
        status: fresh.status,
        error: fresh.error,
        updatedAt: fresh.updatedAt,
      };
      render();
    }
  } catch (error) {
    message = String(error);
    render();
  }
});

els.ruleForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  try {
    const saved = readForm();
    const next = await SaveRule(saved);
    applyState(next);
    const match = state.rules.find((rule) => rule.id === saved.id)
      || state.rules.find((rule) => rule.name === saved.name && rule.listenPort === saved.listenPort);
    if (match) {
      selectedId = match.id;
      form = { ...match };
    }
    message = next.operationError
      ? `Saved, but failed to start: ${next.operationError}`
      : 'Saved';
    render();
  } catch (error) {
    message = String(error);
    renderForm();
  }
});

els.deleteBtn.addEventListener('click', async () => {
  if (!form.id || !confirm(`Delete "${form.name}"?`)) return;
  try {
    applyState(await DeleteRule(form.id));
    selectNew();
    render();
  } catch (error) {
    message = String(error);
    renderForm();
  }
});

els.importBtn.addEventListener('click', async () => {
  try {
    applyState(await ImportConfig());
    selectNew();
    message = 'Imported';
    render();
  } catch (error) {
    const errorText = String(error);
    if (errorText.toLowerCase().includes('import cancelled')) return;
    if (errorText) message = errorText;
    renderForm();
  }
});

els.exportBtn.addEventListener('click', async () => {
  try {
    const path = await ExportConfig();
    if (path) message = `Exported to ${path}`;
    renderForm();
  } catch (error) {
    message = String(error);
    renderForm();
  }
});

els.configBtn.addEventListener('click', async () => {
  try {
    await RevealConfig();
  } catch (error) {
    message = String(error);
    renderForm();
  }
});

EventsOn('state:update', applyState);

GetAutoLaunchState().then((next) => {
  autoLaunchState = next;
  renderAutoLaunch();
}).catch((error) => {
  autoLaunchState = { enabled: false, available: false, message: String(error) };
  renderAutoLaunch();
});

GetVersion().then((version) => {
  els.appVersion.textContent = `v${version}`;
  els.appVersion.title = `tcpforwarder ${version}`;
}).catch(() => {
  els.appVersion.textContent = '';
});

GetState().then((next) => {
  applyState(next);
  if (state.rules[0]) {
    selectedId = state.rules[0].id;
    form = { ...state.rules[0] };
    render();
  }
}).catch((error) => {
  message = `Failed to load application state: ${String(error)}`;
  render();
});

function escapeHtml(value) {
  return String(value ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#039;');
}

function formatLogTime(value) {
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return String(value ?? '');
  const year = parsed.getFullYear();
  const month = String(parsed.getMonth() + 1).padStart(2, '0');
  const day = String(parsed.getDate()).padStart(2, '0');
  const hours = String(parsed.getHours()).padStart(2, '0');
  const minutes = String(parsed.getMinutes()).padStart(2, '0');
  const seconds = String(parsed.getSeconds()).padStart(2, '0');
  return `${year}-${month}-${day} ${hours}:${minutes}:${seconds}`;
}

function loadUiScale() {
  try {
    const saved = Number(localStorage.getItem('tcpforwarder.uiScale'));
    if (scaleOptions.includes(saved)) return saved;
  } catch {
    // Use the compact default when storage is unavailable.
  }
  return 90;
}

function applyUiScale(scale) {
  if (!scaleOptions.includes(scale)) return;
  uiScale = scale;
  document.documentElement.style.zoom = `${scale}%`;
  if (els?.uiScale) els.uiScale.value = String(scale);
  try {
    localStorage.setItem('tcpforwarder.uiScale', String(scale));
  } catch {
    // The scale still applies for the current session.
  }
}

function escapeAttr(value) {
  return escapeHtml(value).replaceAll('`', '&#096;');
}
