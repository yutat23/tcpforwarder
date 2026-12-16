import './style.css';
import './app.css';

import {
  Confirm,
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
  SetRulesEnabled,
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

let state = { rules: [], logs: [], connections: {} };
let selectedId = '';
let query = '';
let logLevel = 'all';
let logScope = 'all';
let form = emptyRule();
let message = '';
let messageIsError = false;
let autoLaunchState = { enabled: false, available: false, message: 'Checking launch at login...' };
let saving = false;
// On macOS, Ctrl+N and Ctrl+F move the text cursor, so only Command is used.
const isMac = navigator.platform.startsWith('Mac');
const shortcutLabel = (key) => (isMac ? `⌘${key}` : `Ctrl+${key}`);
const scaleOptions = [70, 80, 90, 100, 110];
let uiScale = loadUiScale();
setPageZoom(uiScale);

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
        <button class="icon-button" id="configBtn" title="Open config folder" aria-label="Open config folder">...</button>
      </div>
    </header>

    <section class="status-strip" id="summary"></section>

    <section class="workspace">
      <aside class="rules-pane">
        <div class="pane-head">
          <h2>Rules</h2>
          <button class="primary" id="newBtn" title="New rule (${shortcutLabel('N')})">New Rule</button>
        </div>
        <input class="search" id="search" aria-label="Search rules" title="Search (${shortcutLabel('F')})" placeholder="Search name, group, host, port" />
        <div class="rule-list" id="ruleList"></div>
      </aside>

      <section class="editor-pane">
        <div class="editor-head">
          <div>
            <p class="eyebrow">Forwarding rule</p>
            <h2 id="editorTitle">New Rule</h2>
          </div>
          <div class="editor-actions">
            <label class="switch" title="Enable this rule">
              <input id="enabled" type="checkbox" aria-label="Enable this rule" />
              <span></span>
            </label>
            <button class="secondary" id="duplicateBtn" title="Create a new rule from this one">Duplicate</button>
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
            <input id="listenHost" autocomplete="off" placeholder="127.0.0.1" aria-describedby="exposureWarning" />
          </label>
          <label>
            <span>Listen port</span>
            <input id="listenPort" type="number" min="1" max="65535" />
          </label>
          <p class="wide warning" id="exposureWarning" role="status"></p>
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
            <p id="message" class="message" role="status"></p>
            <button class="primary" type="submit" title="Save rule (${shortcutLabel('S')})">Save Rule</button>
          </div>
        </form>

        <section class="logs">
          <div class="pane-head">
            <h2>Activity</h2>
            <div class="log-filters">
              <select id="logScope" aria-label="Filter activity by rule">
                <option value="all">All rules</option>
                <option value="selected">Selected rule</option>
              </select>
              <select id="logLevel" aria-label="Filter activity by level">
                <option value="all">All events</option>
                <option value="error">Errors only</option>
              </select>
            </div>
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
  duplicateBtn: document.querySelector('#duplicateBtn'),
  ruleForm: document.querySelector('#ruleForm'),
  exposureWarning: document.querySelector('#exposureWarning'),
  message: document.querySelector('#message'),
  logs: document.querySelector('#logs'),
  logScope: document.querySelector('#logScope'),
  logLevel: document.querySelector('#logLevel'),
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
    if (id === 'listenHost') renderExposureWarning();
  });
});

function setMessage(text, isError = false) {
  message = text;
  messageIsError = isError;
}

function showError(error) {
  setMessage(String(error), true);
}

// Replacing unchanged markup would drop keyboard focus and any click that is
// in progress, and state updates arrive for every forwarded connection.
const renderedMarkup = new WeakMap();

function setMarkup(element, markup) {
  if (renderedMarkup.get(element) === markup) return;
  renderedMarkup.set(element, markup);
  element.innerHTML = markup;
}

function hasUnsavedChanges() {
  const saved = form.id ? state.rules.find((rule) => rule.id === form.id) : emptyRule();
  if (!saved) return false;
  return Object.keys(fields).some((id) => String(form[id] ?? '') !== String(saved[id] ?? ''));
}

async function confirmDiscard() {
  if (!hasUnsavedChanges()) return true;
  return Confirm('Discard unsaved changes?', `Your edits to "${form.name || 'New Rule'}" have not been saved.`, 'Discard');
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

const groupOf = (rule) => rule.group || 'Default';

function compareRules(left, right) {
  return collator.compare(groupOf(left), groupOf(right))
    // Keep groups that differ only in case apart.
    || (groupOf(left) < groupOf(right) ? -1 : Number(groupOf(left) > groupOf(right)))
    || collator.compare(left.name, right.name)
    || (left.id < right.id ? -1 : 1);
}

function applyState(next) {
  state = {
    rules: [...(next?.rules || [])].sort(compareRules),
    logs: next?.logs || [],
    connections: next?.connections || {},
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
  const connections = Object.values(state.connections).reduce((total, count) => total + count, 0);
  setMarkup(els.summary, `
    <div><strong>${state.rules.length}</strong><span>Total rules</span></div>
    <div><strong>${running}</strong><span>Running</span></div>
    <div><strong>${connections}</strong><span>Connections</span></div>
    <div><strong>${stopped}</strong><span>Stopped</span></div>
    <div><strong>${errors}</strong><span>Needs attention</span></div>
  `);
}

function visibleRules() {
  const needle = query.trim().toLowerCase();
  return state.rules.filter((rule) => {
    const haystack = `${rule.name} ${groupOf(rule)} ${rule.listenHost} ${rule.listenPort} ${rule.targetHost} ${rule.targetPort}`.toLowerCase();
    return haystack.includes(needle);
  });
}

function rulesByGroup(rules) {
  const groups = new Map();
  rules.forEach((rule) => {
    const group = groupOf(rule);
    if (!groups.has(group)) groups.set(group, []);
    groups.get(group).push(rule);
  });
  return groups;
}

function renderRuleList() {
  const groups = rulesByGroup(visibleRules());

  // Only what identifies a rule goes into the markup. Everything that changes
  // while rules run is applied by syncRuleList() without rebuilding the rows.
  setMarkup(els.ruleList, groups.size ? [...groups].map(([group, rules]) => `
    <section class="rule-group" data-group="${escapeAttr(group)}" aria-label="${escapeAttr(group)}">
      <div class="group-head">
        <h3 title="${escapeAttr(group)}">${escapeHtml(group)}</h3>
        <span class="group-count"></span>
        <button data-group-action="start" aria-label="Start rules in ${escapeAttr(group)}">Start</button>
        <button data-group-action="stop" aria-label="Stop rules in ${escapeAttr(group)}">Stop</button>
      </div>
      ${rules.map((rule) => {
    const route = `${rule.listenHost}:${rule.listenPort} → ${rule.targetHost}:${rule.targetPort}`;
    return `
      <div class="rule-row" data-id="${escapeAttr(rule.id)}">
        <button class="rule-select">
          <span class="status-dot" role="img"></span>
          <span class="rule-main">
            <span class="rule-title"><strong>${escapeHtml(rule.name)}</strong><span class="rule-state"></span></span>
            <small title="${escapeAttr(route)}">${escapeHtml(route)}</small>
          </span>
        </button>
        <label class="switch small">
          <input type="checkbox" aria-label="Enable ${escapeAttr(rule.name)}" />
          <span></span>
        </label>
      </div>`;
  }).join('')}
    </section>
  `).join('') : `<div class="empty">${state.rules.length ? 'No matching rules' : 'No rules yet'}</div>`);

  syncRuleList(groups);
}

function setText(element, text) {
  if (element.textContent !== text) element.textContent = text;
}

function syncRuleList(groups) {
  els.ruleList.querySelectorAll('.rule-group').forEach((section) => {
    const rules = groups.get(section.dataset.group);
    const running = rules.filter((rule) => rule.status === 'running').length;
    setText(section.querySelector('.group-count'), `${running}/${rules.length} running`);
    section.querySelector('[data-group-action="start"]').disabled = running === rules.length;
    section.querySelector('[data-group-action="stop"]').disabled = !rules.some((rule) => rule.enabled);
  });

  els.ruleList.querySelectorAll('.rule-row').forEach((row) => {
    const rule = state.rules.find((item) => item.id === row.dataset.id);
    const status = rule.status || 'stopped';
    const connections = state.connections[rule.id] || 0;
    const active = rule.id === selectedId;
    row.classList.toggle('active', active);
    row.querySelector('.rule-select').setAttribute('aria-current', String(active));

    const dot = row.querySelector('.status-dot');
    dot.className = `status-dot ${status}`;
    dot.title = rule.error || status;
    dot.setAttribute('aria-label', status);

    const label = row.querySelector('.rule-state');
    label.classList.toggle('error', status === 'error');
    setText(label, status === 'error' ? 'Retrying' : connections ? `${connections} connected` : '');

    const toggle = row.querySelector('.switch input');
    toggle.checked = Boolean(rule.enabled);
    row.querySelector('.switch').title = rule.enabled ? 'Turn off' : 'Turn on';
  });
}

// An empty host is saved as 127.0.0.1.
function isLoopback(host) {
  const value = host.trim().toLowerCase();
  return value === '' || value === 'localhost' || value === '::1' || value.startsWith('127.');
}

function renderExposureWarning() {
  setText(els.exposureWarning, isLoopback(form.listenHost || '')
    ? ''
    : 'Other devices on your network may be able to connect. Use 127.0.0.1 to allow only this Mac.');
}

function renderForm() {
  renderExposureWarning();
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
  els.duplicateBtn.disabled = !form.id;
  // A rule that is failing matters more than an earlier "Saved".
  const showRuleError = Boolean(form.error) && !messageIsError;
  els.message.textContent = showRuleError
    ? `${message ? `${message}. ` : ''}Not running: ${form.error}. Retrying automatically.`
    : message;
  els.message.className = `message ${showRuleError || messageIsError ? 'error' : ''}`;
}

function renderLogs() {
  const logs = state.logs.filter((log) => (logLevel === 'all' || log.level === logLevel)
    && (logScope === 'all' || log.ruleId === selectedId)).reverse();
  setMarkup(els.logs, logs.length ? logs.map((log) => {
    const rule = state.rules.find((item) => item.id === log.ruleId);
    return `
      <div class="log-line ${escapeAttr(log.level)}">
        <time title="${escapeAttr(log.time)}">${escapeHtml(formatLogTime(log.time))}</time>
        <span>${escapeHtml(log.level)}</span>
        <p>${escapeHtml(rule?.name || 'system')}: ${escapeHtml(log.message)}</p>
      </div>
    `;
  }).join('') : `<div class="empty">${state.logs.length ? 'No matching activity' : 'No activity yet'}</div>`);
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
  setMessage('');
}

function revealSelectedRule() {
  els.ruleList.querySelector('.rule-row.active')?.scrollIntoView({ block: 'nearest' });
}

async function startNewRule() {
  try {
    if (!await confirmDiscard()) return;
    selectNew();
    render();
    fields.name.focus();
  } catch (error) {
    showError(error);
    renderForm();
  }
}

function nextFreePort(port) {
  const used = new Set(state.rules.map((rule) => rule.listenPort));
  let candidate = port;
  while (used.has(candidate) && candidate < 65535) candidate += 1;
  return candidate;
}

els.newBtn.addEventListener('click', startNewRule);

els.duplicateBtn.addEventListener('click', async () => {
  const { id } = form;
  try {
    if (!await confirmDiscard()) return;
    const source = state.rules.find((rule) => rule.id === id);
    if (!source) return;
    selectNew();
    form = {
      ...form,
      name: `${source.name} copy`,
      group: source.group,
      listenHost: source.listenHost,
      listenPort: nextFreePort(source.listenPort),
      targetHost: source.targetHost,
      targetPort: source.targetPort,
      enabled: source.enabled,
      notes: source.notes,
    };
    setMessage('Not saved yet');
    render();
    fields.name.focus();
    fields.name.select();
  } catch (error) {
    showError(error);
    renderForm();
  }
});

els.ruleList.addEventListener('click', async (event) => {
  const action = event.target.closest('[data-group-action]');
  if (action) {
    // With a search active, this affects only the rules that are shown.
    const ids = rulesByGroup(visibleRules()).get(action.closest('.rule-group').dataset.group)?.map((rule) => rule.id);
    if (ids) await runRuleAction(() => SetRulesEnabled(ids, action.dataset.groupAction === 'start'));
    return;
  }

  const id = event.target.closest('.rule-select')?.closest('.rule-row').dataset.id;
  if (!id || id === selectedId) return;
  try {
    if (!await confirmDiscard()) return;
    const rule = state.rules.find((item) => item.id === id);
    if (!rule) return;
    selectedId = rule.id;
    form = { ...rule };
    setMessage('');
    render();
  } catch (error) {
    showError(error);
    renderForm();
  }
});

els.search.addEventListener('input', (event) => {
  query = event.target.value;
  renderRuleList();
});

els.logScope.addEventListener('change', () => {
  logScope = els.logScope.value;
  renderLogs();
});

els.logLevel.addEventListener('change', () => {
  logLevel = els.logLevel.value;
  renderLogs();
});

els.uiScale.addEventListener('change', () => {
  applyUiScale(Number(els.uiScale.value));
});

document.addEventListener('keydown', (event) => {
  if (!(isMac ? event.metaKey && !event.ctrlKey : event.ctrlKey) || event.shiftKey || event.altKey) return;
  const shortcut = {
    n: startNewRule,
    s: () => els.ruleForm.requestSubmit(),
    f: () => els.search.select(),
  }[event.key.toLowerCase()];
  if (!shortcut) return;
  event.preventDefault();
  if (!event.repeat) shortcut();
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
    setMessage(requested ? 'Launch at login enabled' : 'Launch at login disabled');
  } catch (error) {
    showError(error);
    try {
      autoLaunchState = await GetAutoLaunchState();
    } catch {
      autoLaunchState = { enabled: false, available: false, message };
    }
  }
  render();
});

// Start failures are part of the returned state and are shown on the rule.
async function runRuleAction(action) {
  setMessage('');
  try {
    applyState(await action());
  } catch (error) {
    showError(error);
    // The switches already moved, so put them back to the real state.
    applyState(await GetState().catch(() => state));
  }
}

els.ruleList.addEventListener('change', async (event) => {
  const id = event.target.closest('.rule-row')?.dataset.id;
  if (id) await runRuleAction(() => SetRuleEnabled(id, event.target.checked));
});

els.enabled.addEventListener('change', async () => {
  form.enabled = els.enabled.checked;
  if (form.id) await runRuleAction(() => SetRuleEnabled(form.id, form.enabled));
});

els.ruleForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  if (saving) return;
  saving = true;
  try {
    const saved = readForm();
    const knownIds = new Set(state.rules.map((rule) => rule.id));
    const next = await SaveRule(saved);
    applyState(next);
    const match = saved.id
      ? state.rules.find((rule) => rule.id === saved.id)
      : state.rules.find((rule) => !knownIds.has(rule.id));
    if (match) {
      selectedId = match.id;
      form = { ...match };
    }
    // A start failure is shown from the rule itself, so it clears on recovery.
    setMessage('Saved');
    if (match && !saved.id && !visibleRules().includes(match)) {
      query = '';
      els.search.value = '';
    }
    render();
    revealSelectedRule();
  } catch (error) {
    showError(error);
    renderForm();
  } finally {
    saving = false;
  }
});

els.deleteBtn.addEventListener('click', async () => {
  const { id } = form;
  if (!id) return;
  const name = state.rules.find((rule) => rule.id === id)?.name || form.name;
  try {
    if (!await Confirm(`Delete "${name}"?`, 'The rule is removed and its active connections are closed.', 'Delete')) return;
    applyState(await DeleteRule(id));
    selectNew();
    render();
  } catch (error) {
    showError(error);
    renderForm();
  }
});

els.importBtn.addEventListener('click', async () => {
  try {
    if (!await confirmDiscard()) return;
    applyState(await ImportConfig());
    selectNew();
    setMessage('Imported');
    render();
  } catch (error) {
    const errorText = String(error);
    if (errorText.toLowerCase().includes('import cancelled')) return;
    if (errorText) showError(errorText);
    renderForm();
  }
});

els.exportBtn.addEventListener('click', async () => {
  try {
    const path = await ExportConfig();
    if (path) setMessage(`Exported to ${path}`);
    renderForm();
  } catch (error) {
    showError(error);
    renderForm();
  }
});

els.configBtn.addEventListener('click', async () => {
  try {
    await RevealConfig();
  } catch (error) {
    showError(error);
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
  showError(`Failed to load application state: ${String(error)}`);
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

function setPageZoom(scale) {
  document.documentElement.style.zoom = `${scale}%`;
  document.documentElement.style.setProperty('--ui-scale', String(scale / 100));
}

function applyUiScale(scale) {
  if (!scaleOptions.includes(scale)) return;
  uiScale = scale;
  setPageZoom(scale);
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
