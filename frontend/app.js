const views = {
  overview: ['Overview', 'Overview', 'Global gateway routing health, live traffic, and active providers.', 'Sync'],
  labs: ['Model Labs', 'Model Labs', 'Stream live responses and benchmark models through your gateway.', 'Open Model Labs'],
  providers: ['Routing / Providers', 'Providers', 'Manage upstream connections, OAuth accounts, and quotas.', ''],
  orchestrator: ['Routing / Combos', 'Combos', 'Compose fallback, round-robin, sticky, and fusion strategies.', 'Create combo'],
  keys: ['Access / API Keys', 'API Keys', 'Control gateway access with public aliases and tier permissions.', 'Create API key'],
  'account-types': ['Access / Account Types', 'Account Types', 'Manage access tiers, model permissions per tier, and verified users.', 'Create account type'],
  bansos: ['Access / Bansos', 'Bansos', 'Share a public link with one budgeted API key for everyone.', 'Create bansos'],
  topology: ['Topology', 'Topology', 'Inspect global routes on the 3D globe, live routing flows, and individual request hops.', 'Sync'],
  usage: ['Telemetry / Usage Ledger', 'Usage Ledger', 'Inspect token volume, latency, and cost from the SQLite rollup.', 'Export ledger'],
  logs: ['Telemetry / Console Stream', 'Console Stream', 'Observe live translator events and request traces as they arrive.', 'Connect stream'],
  authlogs: ['Access / Auth Log', 'Auth Log', 'Review dashboard sign-in attempts and rejected admin access.', 'Sync'],
  pools: ['System / Proxy Pools', 'Proxy Pools', 'Review deployable proxy pools and their health checks.', 'Add pool'],
  aliases: ['Routing / Aliases', 'Model Aliases', 'Map public model names to upstream provider targets.', 'Create alias'],
  settings: ['System / Settings', 'Settings', 'Configure gateway behavior, routing security, and appearance.', 'Save settings']
};

const overview = document.querySelector('#view-overview');
const generic = document.querySelector('#view-generic');
const breadcrumb = document.querySelector('#breadcrumb');
const content = document.querySelector('#generic-content');
const apiBase = window.ZYROUTER_API_BASE || '';
function applyZyrouterVersionLabel(version) {
  const clean = String(version || '').trim().replace(/^v/i, '');
  if (!clean) return;
  document.querySelectorAll('#zyrouter-version-badge, .zyrouter-version-text').forEach((el) => {
    el.textContent = el.id === 'zyrouter-version-badge' ? `v${clean}` : `Zyrouter v${clean}`;
  });
}
fetch(`${apiBase}/api/version`, { credentials: 'same-origin' })
  .then((res) => (res.ok ? res.json() : null))
  .then((data) => {
    if (data && data.currentVersion) applyZyrouterVersionLabel(data.currentVersion);
  })
  .catch(() => {});
function updateHeaderLiveDate() {
  const el = document.querySelector('#header-live-date');
  if (!el) return;
  try {
    const formatted = new Intl.DateTimeFormat('en-US', {
      timeZone: 'Asia/Jakarta',
      weekday: 'short',
      month: 'short',
      day: 'numeric',
    }).format(new Date());
    el.textContent = formatted;
  } catch {
    el.textContent = '';
  }
}
updateHeaderLiveDate();
let dashboardAuthenticated = false;
const providerDetailStates = new Map();
const providerFetchedModelsCache = new Map();
const providerFetchedInventoryMetaCache = new Map();
function hasDashboardAccess() {
  return dashboardAuthenticated || Boolean(getAuthToken());
}
function getAuthToken() {
  return window.localStorage.getItem('zyrouter.sessionToken') || window.localStorage.getItem('zyrouter.apiKey') || '';
}

function setAuthToken(token) {
  if (token) {
    window.localStorage.setItem('zyrouter.sessionToken', token);
    window.localStorage.setItem('zyrouter.apiKey', token);
  } else {
    window.localStorage.removeItem('zyrouter.sessionToken');
    window.localStorage.removeItem('zyrouter.apiKey');
  }
}

const getHeaders = () => {
  const apiKey = getAuthToken();
  return apiKey ? { Authorization: `Bearer ${apiKey}` } : {};
};

async function copyText(value) {
  const text = String(value ?? '');
  if (!text) throw new Error('Nothing to copy');
  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    await navigator.clipboard.writeText(text);
    return;
  }

  // Clipboard API is unavailable on plain HTTP VPS origins. Use the browser
  // compatibility path so model IDs and keys still work without HTTPS.
  const area = document.createElement('textarea');
  area.value = text;
  area.setAttribute('readonly', '');
  area.style.position = 'fixed';
  area.style.opacity = '0';
  document.body.appendChild(area);
  area.select();
  const copied = document.execCommand('copy');
  area.remove();
  if (!copied) throw new Error('Clipboard is unavailable in this browser');
}

// Dynamic headers proxy so raw fetch(..., { headers }) or { ...headers } always
// reflects the current authenticated token instead of freezing pre-login state.
const headers = new Proxy({}, {
  ownKeys: () => Reflect.ownKeys(getHeaders()),
  getOwnPropertyDescriptor: (_, key) => Object.getOwnPropertyDescriptor(getHeaders(), key),
  get: (_, key) => getHeaders()[key],
});

const isHtmlResponse = (response) => (response.headers.get('content-type') || '').includes('text/html');

// A reverse proxy answers 429 with an HTML page before the router sees the
// request, so sending it again is safe for every method.
async function fetchThroughProxy(url, options) {
  for (let attempt = 0; ; attempt += 1) {
    const response = await fetch(url, options);
    if (response.status !== 429 || !isHtmlResponse(response) || attempt >= 3) return response;
    await new Promise((resolve) => setTimeout(resolve, 700 * 2 ** attempt));
  }
}

// Model requests go to the API address like those of every other client, with a
// short-lived token that opens nothing else.
let aiAccess = null;
async function fetchAI(path, options = {}) {
  for (let attempt = 0; ; attempt += 1) {
    if (!aiAccess || Date.parse(aiAccess.expiresAt) - Date.now() < 60000) {
      aiAccess = await request('/api/admin/ai-token', { method: 'POST' });
    }
    const response = await fetchThroughProxy(`${aiAccess.baseUrl || apiBase}${path}`, {
      ...options,
      headers: { ...(options.headers || {}), Authorization: `Bearer ${aiAccess.token}` },
      credentials: 'omit'
    });
    if (response.status !== 401 || attempt) return response;
    aiAccess = null; // the router restarted or the session changed
  }
}

async function fetchAIModels() {
  const response = await fetchAI('/models');
  if (!response.ok) throw new Error(`Could not load the models (HTTP ${response.status})`);
  return response.json();
}

const request = (path, options = {}) => fetchThroughProxy(`${apiBase}${path}`, {
  ...options,
  headers: { ...getHeaders(), ...(options.headers || {}) },
  credentials: 'same-origin'
}).then(async (response) => {
  const text = await response.text();
  let payload = {};
  try {
    payload = text ? JSON.parse(text) : {};
  } catch {
    payload = { data: text, message: text };
  }
  if (!response.ok) {
    let errorMsg = '';
    if (isHtmlResponse(response)) {
      errorMsg = response.status === 429
        ? 'Too many requests at once. Wait a few seconds, then try again.'
        : `The server did not answer correctly (HTTP ${response.status}). Try again.`;
    } else if (typeof payload.error === 'string') {
      errorMsg = payload.error;
    } else if (payload.error && typeof payload.error.message === 'string') {
      errorMsg = payload.error.message;
    } else if (typeof payload.message === 'string') {
      errorMsg = payload.message;
    } else if (payload.error && typeof payload.error === 'object') {
      errorMsg = JSON.stringify(payload.error);
    }
    if (!errorMsg) errorMsg = text || `${response.status} ${response.statusText}`;
    const err = new Error(errorMsg);
    err.status = response.status;
    err.payload = payload;
    throw err;
  }
  if (Array.isArray(payload?.enabledBuiltInProviders)) {
    const enabled = new Set(payload.enabledBuiltInProviders);
    KNOWN_PROVIDER_CATALOG = BUILTIN_PROVIDER_CATALOG.filter((provider) => enabled.has(provider.id));
  }
  return payload;
});
function isItemActive(item) {
  if (!item) return false;
  return item.isActive === 1 || item.isActive === true || item.isActive === '1';
}

function escapeHtml(value) {
  return String(value ?? '').replace(/[&<>'"]/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' })[character]);
}

const DASHBOARD_APPEARANCE_DEFAULTS = Object.freeze({
  brandName: 'Zyrouter',
  brandSubtitle: 'AI Routing Gateway',
  brandIcon: '',
  favicon: ''
});

function isSafeImageDataUrl(value, maxLength = 4 * 1024 * 1024) {
  return typeof value === 'string' && value.length <= maxLength && /^data:image\/(?:png|jpe?g|webp|gif);base64,/i.test(value);
}

let latestDashboardAppearance = null;

function normalizeDashboardAppearance(payload = {}) {
  return {
    brandName: String(payload.brandName || DASHBOARD_APPEARANCE_DEFAULTS.brandName).trim().slice(0, 80) || DASHBOARD_APPEARANCE_DEFAULTS.brandName,
    brandSubtitle: String(payload.brandSubtitle || DASHBOARD_APPEARANCE_DEFAULTS.brandSubtitle).trim().slice(0, 120) || DASHBOARD_APPEARANCE_DEFAULTS.brandSubtitle,
    brandIcon: isSafeImageDataUrl(payload.brandIcon, 2 * 1024 * 1024) ? payload.brandIcon : '',
    favicon: isSafeImageDataUrl(payload.favicon, 2 * 1024 * 1024) ? payload.favicon : ''
  };
}

function applyDashboardCustomization(payload = {}) {
  latestDashboardAppearance = payload;
  const appearance = normalizeDashboardAppearance(payload);

  const brandName = document.querySelector('#brand-title-text');
  const brandSubtitle = document.querySelector('#brand-subtitle');
  if (brandName) brandName.textContent = appearance.brandName;
  if (brandSubtitle) brandSubtitle.textContent = appearance.brandSubtitle;
  document.title = `${appearance.brandName} / Control Center`;

  const logo = document.querySelector('.zy-brand-mark');
  if (logo) {
    logo.replaceChildren();
    if (appearance.brandIcon) {
      const image = document.createElement('img');
      image.src = appearance.brandIcon;
      image.alt = `${appearance.brandName} logo`;
      image.loading = 'eager';
      image.style.cssText = 'width:100%;height:100%;object-fit:cover;border-radius:inherit;';
      logo.appendChild(image);
      logo.classList.add('has-image');
    } else {
      logo.textContent = appearance.brandName.charAt(0).toUpperCase() || 'Z';
      logo.classList.remove('has-image');
    }
  }

  const favicon = document.querySelector('#favicon-link');
  if (favicon) {
    favicon.setAttribute('href', appearance.favicon || favicon.dataset.defaultHref || '');
  }
}

function readBlobAsDataUrl(blob) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(reader.error || new Error('Unable to read image'));
    reader.readAsDataURL(blob);
  });
}

function canvasToBlob(canvas, type, quality) {
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => blob ? resolve(blob) : reject(new Error('Browser image encoder returned no data')), type, quality);
  });
}

async function compressImageFile(file, { maxDimension, maxBytes, outputType = 'image/webp' }) {
  if (!file || !String(file.type || '').startsWith('image/')) {
    throw new Error('Select an image file (PNG, JPG, or WebP).');
  }

  const objectUrl = URL.createObjectURL(file);
  try {
    const image = await new Promise((resolve, reject) => {
      const element = new Image();
      element.onload = () => resolve(element);
      element.onerror = () => reject(new Error('Unable to decode image'));
      element.src = objectUrl;
    });
    let width = image.naturalWidth || image.width;
    let height = image.naturalHeight || image.height;
    const initialScale = Math.min(1, maxDimension / Math.max(width, height));
    width = Math.max(1, Math.round(width * initialScale));
    height = Math.max(1, Math.round(height * initialScale));

    for (let sizeAttempt = 0; sizeAttempt < 4; sizeAttempt += 1) {
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const context = canvas.getContext('2d', { alpha: true });
      if (!context) throw new Error('Canvas image compression is unavailable in this browser');
      context.drawImage(image, 0, 0, width, height);

      for (const quality of [0.86, 0.76, 0.66, 0.56, 0.46]) {
        const blob = await canvasToBlob(canvas, outputType, quality);
        if (blob.size <= maxBytes) return readBlobAsDataUrl(blob);
      }
      width = Math.max(128, Math.round(width * 0.72));
      height = Math.max(128, Math.round(height * 0.72));
    }
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
  throw new Error('Image is still too large after compression. Try a smaller image.');
}

function maskKey(value) {
  const key = String(value || '');
  return key.length > 10 ? `${key.slice(0, 7)}...${key.slice(-4)}` : key || '--';
}

function formatTokenCount(value) {
  const amount = Number(value) || 0;
  const absolute = Math.abs(amount);
  if (absolute >= 1e12) return `${(amount / 1e12).toFixed(absolute >= 1e13 ? 1 : 2)}T`;
  if (absolute >= 1e9) return `${(amount / 1e9).toFixed(absolute >= 1e10 ? 1 : 2)}B`;
  if (absolute >= 1e6) return `${(amount / 1e6).toFixed(absolute >= 1e7 ? 1 : 2)}M`;
  if (absolute >= 1e3) return `${(amount / 1e3).toFixed(absolute >= 1e5 ? 1 : 2)}K`;
  return Math.round(amount).toLocaleString('en-US');
}

function formatWIBParts(value) {
  const date = value ? new Date(value) : new Date();
  if (Number.isNaN(date.getTime())) return null;
  const parts = new Intl.DateTimeFormat('id-ID', {
    timeZone: 'Asia/Jakarta',
    year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'
  }).formatToParts(date).reduce((result, part) => {
    result[part.type] = part.value;
    return result;
  }, {});
  return parts;
}

function formatWIBTimestamp(value) {
  const parts = formatWIBParts(value);
  return parts ? `${parts.year}-${parts.month}-${parts.day} ${parts.hour}:${parts.minute}:${parts.second} WIB` : '--';
}

function formatWIBTime(value) {
  const parts = formatWIBParts(value);
  return parts ? `${parts.hour}:${parts.minute}:${parts.second}` : '--:--:--';
}

function formatWIBDate(value) {
  const parts = formatWIBParts(value);
  return parts ? `${parts.day}/${parts.month}/${parts.year}` : '';
}
function emptySurface(message = 'No data connected') {
  return `<div class="card generic-empty"><span class="empty-symbol large">+</span><h2>${escapeHtml(message)}</h2><p>Data on this surface is read from the Go engine and SQLite database.</p></div>`;
}

function getThemeMode() {
  try {
    const mode = window.localStorage.getItem('zyrouter.themeMode') || 'auto';
    return ['auto', 'dark', 'light'].includes(mode) ? mode : 'auto';
  } catch {
    return 'auto';
  }
}

function resolveThemeMode(mode) {
  if (mode === 'dark' || mode === 'light') return mode;
  const prefersDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
  return prefersDark ? 'dark' : 'light';
}

const DARK_PRESET_META = {
  sapphire: { name: 'Midnight Sapphire', desc: 'Deep navy glass · ice blue', bg: '#050814', accent: '#5ea8ff' },
  nebula: { name: 'Cosmic Nebula', desc: 'Void plum · electric violet', bg: '#070511', accent: '#9b7bff' },
  abyss: { name: 'Abyssal Teal', desc: 'Stealth teal · radar mint', bg: '#040c0e', accent: '#2dd4bf' },
};

function getDarkPreset() {
  try {
    const preset = window.localStorage.getItem('zyrouter.darkPreset') || 'sapphire';
    return DARK_PRESET_META[preset] ? preset : 'sapphire';
  } catch {
    return 'sapphire';
  }
}

function setDarkPreset(preset) {
  const normalized = DARK_PRESET_META[preset] ? preset : 'sapphire';
  try {
    window.localStorage.setItem('zyrouter.darkPreset', normalized);
  } catch {}
  document.documentElement.dataset.darkPreset = normalized;
  syncThemeUi(getThemeMode());
}

function syncThemeUi(mode = getThemeMode()) {
  const resolved = resolveThemeMode(mode);
  const preset = getDarkPreset();
  document.documentElement.dataset.themeMode = mode;
  document.documentElement.dataset.theme = resolved;
  document.documentElement.dataset.darkPreset = preset;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', resolved === 'light' ? '#f1f3f7' : (DARK_PRESET_META[preset]?.bg || '#050814'));
  const iconEl = document.querySelector('#theme-toggle-icon');
  const labelEl = document.querySelector('#theme-toggle-label');
  if (iconEl) {
    iconEl.textContent = mode === 'dark' ? 'dark_mode' : (mode === 'light' ? 'light_mode' : 'contrast');
  }
  if (labelEl) {
    labelEl.textContent = mode === 'dark' ? 'Dark' : (mode === 'light' ? 'Light' : 'Auto');
  }
  if (latestDashboardAppearance) {
    applyDashboardCustomization(latestDashboardAppearance);
  }
}

function setThemeMode(mode) {
  const normalized = ['auto', 'dark', 'light'].includes(mode) ? mode : 'auto';
  try {
    window.localStorage.setItem('zyrouter.themeMode', normalized);
  } catch {}
  syncThemeUi(normalized);
}

function initThemeControls() {
  syncThemeUi();
  const toggleBtn = document.querySelector('#btn-theme-toggle');
  if (toggleBtn && !toggleBtn.dataset.bound) {
    toggleBtn.dataset.bound = '1';
    toggleBtn.addEventListener('click', () => {
      const order = ['auto', 'dark', 'light'];
      const current = getThemeMode();
      const next = order[(order.indexOf(current) + 1) % order.length];
      setThemeMode(next);
      showToast(`Appearance set to ${next.charAt(0).toUpperCase() + next.slice(1)}`, 'info');
    });
  }
  if (window.matchMedia && !window.__zyThemeMediaBound) {
    window.__zyThemeMediaBound = true;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    mq.addEventListener?.('change', () => {
      if (getThemeMode() === 'auto') syncThemeUi('auto');
    });
  }
}

function openCommandPalette() {
  const existing = document.querySelector('#spotlight-overlay');
  if (existing) {
    existing.remove();
    return;
  }

  const actions = [
    ...Object.entries(views).map(([key, meta]) => ({
      id: `view:${key}`,
      title: meta[1],
      hint: key,
      icon: key === 'overview' ? 'space_dashboard'
        : key === 'labs' ? 'science'
        : key === 'providers' ? 'hub'
        : key === 'orchestrator' ? 'alt_route'
        : key === 'keys' ? 'key'
        : key === 'account-types' ? 'badge'
        : key === 'bansos' ? 'redeem'
        : key === 'topology' ? 'public'
        : key === 'usage' ? 'analytics'
        : key === 'logs' ? 'terminal'
        : key === 'authlogs' ? 'security'
        : key === 'pools' ? 'language'
        : key === 'aliases' ? 'label'
        : 'settings',
      run: () => setView(key)
    })),
    {
      id: 'action:theme-cycle',
      title: 'Cycle Appearance (Auto / Dark / Light)',
      hint: `current: ${getThemeMode()}`,
      icon: 'contrast',
      run: () => document.querySelector('#btn-theme-toggle')?.click()
    },
    {
      id: 'action:refresh-overview',
      title: 'Sync Overview Telemetry',
      hint: 'refresh',
      icon: 'refresh',
      run: () => {
        setView('overview');
        loadOverview();
      }
    }
  ];

  const backdrop = document.createElement('div');
  backdrop.id = 'spotlight-overlay';
  backdrop.className = 'spotlight-backdrop';
  backdrop.innerHTML = `
    <div class="spotlight-dialog" role="dialog" aria-modal="true" aria-label="Quick command palette">
      <div class="spotlight-input-row">
        <span class="material-symbols-outlined">search</span>
        <input id="spotlight-search-input" type="text" placeholder="Jump to view or run action..." autocomplete="off" />
        <span class="command-kbd">ESC</span>
      </div>
      <div id="spotlight-results" class="spotlight-list"></div>
    </div>
  `;
  document.body.appendChild(backdrop);

  const input = backdrop.querySelector('#spotlight-search-input');
  const listEl = backdrop.querySelector('#spotlight-results');
  let selectedIdx = 0;
  let filtered = actions;

  const cleanup = () => {
    document.removeEventListener('keydown', onKey);
    backdrop.remove();
  };

  const renderList = () => {
    const q = (input.value || '').trim().toLowerCase();
    filtered = q
      ? actions.filter((a) => a.title.toLowerCase().includes(q) || a.hint.toLowerCase().includes(q))
      : actions;
    if (selectedIdx >= filtered.length) selectedIdx = Math.max(0, filtered.length - 1);
    if (filtered.length === 0) {
      listEl.innerHTML = '<div class="alias-combo-empty">No matching command or view</div>';
      return;
    }
    listEl.innerHTML = filtered.map((item, idx) => `
      <button type="button" class="spotlight-item ${idx === selectedIdx ? 'selected' : ''}" data-spotlight-idx="${idx}">
        <span class="spotlight-item-left">
          <span class="material-symbols-outlined">${escapeHtml(item.icon)}</span>
          <span>${escapeHtml(item.title)}</span>
        </span>
        <span class="spotlight-item-hint">${escapeHtml(item.hint)}</span>
      </button>
    `).join('');
    listEl.querySelectorAll('[data-spotlight-idx]').forEach((btn) => {
      btn.onclick = () => {
        const picked = filtered[Number(btn.dataset.spotlightIdx)];
        cleanup();
        picked?.run();
      };
    });
  };

  const onKey = (e) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      cleanup();
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filtered.length > 0) {
        selectedIdx = (selectedIdx + 1) % filtered.length;
        renderList();
      }
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filtered.length > 0) {
        selectedIdx = (selectedIdx - 1 + filtered.length) % filtered.length;
        renderList();
      }
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const picked = filtered[selectedIdx];
      if (picked) {
        cleanup();
        picked.run();
      }
    }
  };

  document.addEventListener('keydown', onKey);
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop) cleanup();
  });
  input.addEventListener('input', () => {
    selectedIdx = 0;
    renderList();
  });
  renderList();
  input.focus();
}

function initCommandPalette() {
  const trigger = document.querySelector('#btn-command-palette');
  if (trigger && !trigger.dataset.bound) {
    trigger.dataset.bound = '1';
    trigger.addEventListener('click', openCommandPalette);
  }
  if (!window.__zyCommandPaletteBound) {
    window.__zyCommandPaletteBound = true;
    document.addEventListener('keydown', (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        if (!hasDashboardAccess()) return;
        e.preventDefault();
        openCommandPalette();
      }
    });
  }
}

function renderFullLoginGate() {
  const existing = document.querySelector('#full-login-overlay');
  if (existing) return;

  const overlay = document.createElement('div');
  overlay.id = 'full-login-overlay';
  overlay.className = 'login-gate-backdrop';
  overlay.innerHTML = `
    <div class="login-gate-card" role="dialog" aria-modal="true" aria-label="Sign in to Zyrouter">
      <div class="login-gate-icon">
        <span class="material-symbols-outlined">lock</span>
      </div>
      <span class="kicker">Zyrouter Control Plane</span>
      <h2>Sign in to Dashboard</h2>
      <p class="login-gate-sub">
        Enter your master password to access the AI gateway routing fabric, proxy pools, and telemetry ledger.
      </p>
      <form id="global-auth-gate-form" class="login-gate-form">
        <label>
          Dashboard Password
          <input type="password" id="global-auth-gate-password" placeholder="Enter dashboard password" required autocomplete="current-password" autofocus />
        </label>
        <button class="solid-button login-gate-submit" type="submit" id="btn-global-login-submit">
          Unlock Control Center &rarr;
        </button>
        <p id="global-auth-error" class="login-gate-error"></p>
        <p class="login-gate-hint">
          Password is configured via <code>INITIAL_PASSWORD</code> and stored securely in SQLite
        </p>
      </form>
    </div>
  `;

  document.body.appendChild(overlay);
  const form = overlay.querySelector('#global-auth-gate-form');
  const input = overlay.querySelector('#global-auth-gate-password');
  const errEl = overlay.querySelector('#global-auth-error');
  const submitBtn = overlay.querySelector('#btn-global-login-submit');

  input.focus();

  form.onsubmit = async (e) => {
    e.preventDefault();
    const pwd = input.value.trim();
    if (!pwd) return;

    submitBtn.disabled = true;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Authenticating...';
    errEl.textContent = '';

    try {
      const res = await fetch(`${apiBase}/api/auth/login`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ password: pwd })
      });
      const resText = await res.text();
      let data = {};
      try { data = JSON.parse(resText); } catch {}
      if (!res.ok) {
        const error = new Error(data.error?.message || data.error || data.message || resText || 'Authentication failed');
        error.attemptsRemaining = res.headers.get('X-Login-Attempts-Remaining');
        error.retryAfter = res.headers.get('Retry-After');
        error.status = res.status;
        throw error;
      }

      dashboardAuthenticated = true;
      // Session is held by the HttpOnly cookie, not JavaScript storage.
      window.localStorage.removeItem('zyrouter.sessionToken');
      window.localStorage.removeItem('zyrouter.apiKey');
      showToast('Welcome back! Dashboard unlocked.', 'success');
      overlay.remove();
      ensureGlobalStream();

      // Apply persisted appearance after a fresh login as well as on an
      // already-authenticated page load. New browsers do not have the
      // session cookie yet, so bootstrapDashboardAuth cannot load settings
      // until this point.
      const settings = await request('/api/settings').catch(() => null);
      if (settings) applyDashboardCustomization(settings);

      // Reload view with fresh credentials (setView already calls loadOverview when on overview)
      const currentView = window.location.hash.slice(1) || 'overview';
      setView(currentView);
    } catch (err) {
      const attempts = Number(err?.attemptsRemaining);
      const retryAfter = Number(err?.retryAfter);
      if (err?.status === 429 && retryAfter > 0) {
        errEl.textContent = `Terlalu banyak percobaan gagal. Coba lagi dalam ${retryAfter} detik.`;
      } else if (Number.isFinite(attempts) && attempts >= 0) {
        errEl.textContent = `Password salah. Sisa percobaan: ${attempts}.`;
      } else {
        errEl.textContent = err?.message || 'Authentication failed';
      }
      input.value = '';
      input.focus();
    } finally {
      submitBtn.disabled = false;
      submitBtn.innerHTML = 'Unlock Control Center &rarr;';
    }
  };
}

// Matches maxSystemPromptBytes in the model-aliases API.
const MAX_SYSTEM_PROMPT_BYTES = 1024 * 1024;

// Decodes an uploaded system prompt.
function decodePromptFile(name, buffer) {
  if (!/\.(md|markdown|txt)$/i.test(name)) throw new Error('Use a .md or .txt file');
  const bytes = new Uint8Array(buffer);
  // Windows Notepad can save .txt as UTF-16, marked by a byte order mark.
  const encoding = bytes[0] === 0xff && bytes[1] === 0xfe ? 'utf-16le'
    : bytes[0] === 0xfe && bytes[1] === 0xff ? 'utf-16be' : 'utf-8';
  let text;
  try {
    text = new TextDecoder(encoding, { fatal: true }).decode(bytes);
  } catch {
    throw new Error(`${name} is not a readable text file. Save it as UTF-8 and try again`);
  }
  if (text.includes('\0')) throw new Error(`${name} is not a text file`);
  text = text.replace(/\r\n?/g, '\n').trim();
  if (!text) throw new Error(`${name} is empty`);
  if (new TextEncoder().encode(text).length > MAX_SYSTEM_PROMPT_BYTES) throw new Error(`${name} is larger than 1 MB`);
  return text;
}

async function loadPromptFile(field, file) {
  if (!field || !file) return;
  try {
    if (file.size > MAX_SYSTEM_PROMPT_BYTES * 2 + 2) throw new Error(`${file.name} is larger than 1 MB`);
    const text = decodePromptFile(file.name, await file.arrayBuffer());
    if (field.value.trim() && field.value.trim() !== text && !confirm(`Replace the current system prompt with ${file.name}?`)) return;
    field.value = text;
    field.dispatchEvent(new Event('input', { bubbles: true }));
    field.scrollTop = 0;
    showToast(`Loaded ${file.name}: about ${Math.ceil(text.length / 4).toLocaleString()} tokens, sent with every request`, 'success');
  } catch (err) {
    showToast(err.message || `Could not read ${file.name}`, 'error');
  }
}

async function pasteIntoField(field) {
  if (!field || !navigator.clipboard?.readText) {
    showToast('This browser blocks the Paste button. Click the field and press Ctrl+V.', 'error');
    return;
  }
  try {
    const text = await navigator.clipboard.readText();
    if (!text) return;
    const start = field.selectionStart ?? field.value.length;
    const end = field.selectionEnd ?? start;
    field.focus();
    field.setRangeText(text, start, end, 'end');
    field.dispatchEvent(new Event('input', { bubbles: true }));
  } catch {
    showToast('Clipboard permission was denied. Click the field and press Ctrl+V.', 'error');
  }
}

// Adds Paste and Upload buttons plus file drop to a system prompt textarea.
// `host` is an existing toolbar; without it a new row is placed below the field.
function attachPromptTools(field, host = null) {
  if (!field || field.disabled) return;
  const makeButton = (icon, label, onClick) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'mlab-paste-button';
    button.innerHTML = `<span class="material-symbols-outlined" style="font-size:16px;" aria-hidden="true">${icon}</span> ${label}`;
    button.addEventListener('click', onClick);
    return button;
  };
  const picker = document.createElement('input');
  picker.type = 'file';
  picker.accept = '.md,.markdown,.txt,text/markdown,text/plain';
  picker.hidden = true;
  picker.setAttribute('aria-label', 'System prompt file');
  picker.addEventListener('change', async () => {
    await loadPromptFile(field, picker.files[0]);
    picker.value = '';
  });
  const upload = makeButton('upload_file', 'Upload .md / .txt', () => picker.click());
  if (host) {
    host.prepend(upload, picker);
  } else {
    const row = document.createElement('div');
    row.className = 'prompt-tools';
    row.append(makeButton('content_paste', 'Paste', () => pasteIntoField(field)), upload, picker);
    (field.closest('label') || field).after(row);
  }
  const hasFile = (event) => Array.from(event.dataTransfer?.types || []).includes('Files');
  field.addEventListener('dragover', (event) => {
    if (!hasFile(event)) return;
    event.preventDefault();
    field.classList.add('is-dropping');
  });
  field.addEventListener('dragleave', () => field.classList.remove('is-dropping'));
  field.addEventListener('drop', (event) => {
    if (!hasFile(event)) return;
    event.preventDefault();
    field.classList.remove('is-dropping');
    loadPromptFile(field, event.dataTransfer.files[0]);
  });
}

// System prompt fields shared by the alias and combo forms. `record` is the
// stored alias; when an edit form could not load it, pass canEdit = false so
// saving never blanks a prompt nobody saw.
function systemPromptFieldsMarkup(record, { canEdit = true, placeholder = '', note = '' } = {}) {
  const prompt = String(record?.systemPrompt || '');
  const mode = ['prepend', 'override'].includes(record?.systemPromptMode) ? record.systemPromptMode : 'append';
  const option = (value, label) => `<option value="${value}" ${mode === value ? 'selected' : ''}>${label}</option>`;
  return `
    <label class="alias-field">
      <span class="alias-field-label">System prompt (optional)</span>
      <textarea data-system-prompt class="alias-modal-input" rows="4" placeholder="${escapeHtml(placeholder)}" ${canEdit ? '' : 'disabled'}>${escapeHtml(prompt)}</textarea>
    </label>
    <label class="alias-field" data-system-prompt-mode-field ${prompt.trim() ? '' : 'hidden'}>
      <span class="alias-field-label">How it combines with the client's system prompt</span>
      <select data-system-prompt-mode class="alias-modal-select" ${canEdit ? '' : 'disabled'}>
        ${option('append', 'Append: add after it (recommended)')}
        ${option('prepend', 'Prepend: add before it')}
        ${option('override', 'Override: replace it')}
      </select>
    </label>
    <p class="alias-field-note warn" data-system-prompt-override-note ${prompt.trim() && mode === 'override' ? '' : 'hidden'}>Override removes the instructions sent by Claude Code, Cursor, and similar clients, which can break their tool calls.</p>
    ${note ? `<p class="alias-field-note">${escapeHtml(note)}</p>` : ''}
    ${canEdit ? '' : '<p class="alias-field-note warn">The stored system prompt could not be loaded. Saving keeps it unchanged.</p>'}
  `;
}

// Wires the fields above and returns a reader for the request body.
function bindSystemPromptFields(form) {
  const input = form.querySelector('[data-system-prompt]');
  const mode = form.querySelector('[data-system-prompt-mode]');
  const sync = () => {
    const hasPrompt = Boolean(input.value.trim());
    form.querySelector('[data-system-prompt-mode-field]').hidden = !hasPrompt;
    form.querySelector('[data-system-prompt-override-note]').hidden = !hasPrompt || mode.value !== 'override';
  };
  input.addEventListener('input', sync);
  mode.addEventListener('change', sync);
  attachPromptTools(input);
  return () => {
    if (input.disabled) return {};
    const systemPrompt = input.value.trim();
    if (new TextEncoder().encode(systemPrompt).length > MAX_SYSTEM_PROMPT_BYTES) throw new Error('System prompt is larger than 1 MB');
    return { systemPrompt, systemPromptMode: mode.value };
  };
}

// Several aliases can target one combo, because Model Labs can wrap a combo.
// The oldest one is the alias the combo was published with.
function findComboAliasRecord(records, comboName) {
  return (records || [])
    .filter((record) => record?.provider === '__combo__' && record.upstreamModel === comboName)
    .sort((a, b) => String(a.createdAt || '').localeCompare(String(b.createdAt || '')))[0] || null;
}

// ─────────────────────────────────────────────────────────────
// CYBER MODAL & TOAST NOTIFICATION HELPERS
// ─────────────────────────────────────────────────────────────
function showToast(message, type = 'info') {
  let container = document.querySelector('#toast-container');
  if (!container) {
    container = document.createElement('div');
    container.id = 'toast-container';
    document.body.appendChild(container);
  }

  const icons = {
    success: '✓',
    error: '✕',
    info: 'ℹ'
  };

  const toast = document.createElement('div');
  toast.className = `cyber-toast ${type}`;
  toast.innerHTML = `
    <span class="toast-icon">${icons[type] || 'ℹ'}</span>
    <span class="toast-msg">${escapeHtml(message)}</span>
  `;

  container.appendChild(toast);

  setTimeout(() => {
    toast.style.opacity = '0';
    toast.style.transform = 'translateX(20px)';
    setTimeout(() => toast.remove(), 200);
  }, 3200);
}

function showOneTimeKeyModal(key) {
  return new Promise((resolve) => {
    const backdrop = document.createElement('div');
    backdrop.className = 'modal-backdrop';
    backdrop.innerHTML = `
      <div class="cyber-modal-card" role="dialog" aria-modal="true" aria-label="One-time API key">
        <div class="cyber-modal-head">
          <div>
            <span class="kicker">One-Time Secret</span>
            <h3>API key created</h3>
          </div>
          <button type="button" class="alias-modal-close" id="btn-secret-close" aria-label="Close">&times;</button>
        </div>
        <div class="cyber-modal-body">
          <p>Copy this key now. The full secret is not stored and cannot be revealed later.</p>
          <input id="one-time-api-key" value="${escapeHtml(key)}" readonly autocomplete="off" />
        </div>
        <div class="cyber-modal-actions">
          <button type="button" class="secondary-button" id="btn-secret-copy">Copy key</button>
          <button type="button" class="solid-button" id="btn-secret-done">Done</button>
        </div>
      </div>
    `;
    document.body.appendChild(backdrop);
    const input = backdrop.querySelector('#one-time-api-key');
    input.focus();
    input.select();
    backdrop.querySelector('#btn-secret-copy').onclick = async () => {
      try {
        await copyText(key);
        showToast('API key copied. It will not be available again.', 'success');
      } catch {
        showToast('Copy failed; select the key manually.', 'error');
      }
    };
    const onEsc = (e) => {
      if (e.key === 'Escape') cleanup();
    };
    const cleanup = () => {
      document.removeEventListener('keydown', onEsc);
      backdrop.remove();
      resolve();
    };
    document.addEventListener('keydown', onEsc);
    backdrop.querySelector('#btn-secret-close').onclick = cleanup;
    backdrop.querySelector('#btn-secret-done').onclick = cleanup;
    backdrop.onclick = (event) => { if (event.target === backdrop) cleanup(); };
  });
}

function showRevealKeyModal(item, secret) {
  document.querySelector('#reveal-key-modal-overlay')?.remove();
  const backdrop = document.createElement('div');
  backdrop.id = 'reveal-key-modal-overlay';
  backdrop.className = 'modal-backdrop';
  backdrop.innerHTML = `
    <div class="cyber-modal-card" style="max-width:520px;" role="dialog" aria-modal="true" aria-label="Reveal API Key">
      <div class="cyber-modal-head">
        <div>
          <span class="kicker">Authenticated Session Only</span>
          <h3>${escapeHtml(item?.name || 'API Key Secret')}</h3>
        </div>
        <button type="button" class="alias-modal-close" id="btn-reveal-close" aria-label="Close">&times;</button>
      </div>
      <div class="cyber-modal-body">
        <p>Keep this secret private. Window auto-closes in <strong id="reveal-countdown" class="ui-text-accent">30s</strong>.</p>
        <div class="ui-row">
          <input id="revealed-api-key-input" type="password" value="${escapeHtml(secret)}" readonly autocomplete="off" spellcheck="false" style="flex:1;" />
          <button type="button" class="secondary-button" id="btn-toggle-reveal-mask">Show</button>
        </div>
      </div>
      <div class="cyber-modal-actions">
        <button type="button" class="solid-button" id="btn-reveal-copy">Copy Key</button>
        <button type="button" class="cancel-button" id="btn-reveal-done">Close</button>
      </div>
    </div>
  `;
  document.body.appendChild(backdrop);

  const input = backdrop.querySelector('#revealed-api-key-input');
  const toggleBtn = backdrop.querySelector('#btn-toggle-reveal-mask');
  const copyBtn = backdrop.querySelector('#btn-reveal-copy');
  const countdownEl = backdrop.querySelector('#reveal-countdown');

  let remaining = 30;
  const timer = setInterval(() => {
    remaining -= 1;
    if (countdownEl) countdownEl.textContent = `${Math.max(0, remaining)}s`;
    if (remaining <= 0) cleanup();
  }, 1000);

  const onEsc = (e) => {
    if (e.key === 'Escape') cleanup();
  };
  const cleanup = () => {
    clearInterval(timer);
    document.removeEventListener('keydown', onEsc);
    if (input) input.value = '';
    backdrop.remove();
  };
  document.addEventListener('keydown', onEsc);

  toggleBtn.onclick = () => {
    const masked = input.type === 'password';
    input.type = masked ? 'text' : 'password';
    toggleBtn.textContent = masked ? 'Hide' : 'Show';
    if (masked) input.select();
  };
  copyBtn.onclick = async () => {
    try {
      await copyText(secret);
      showToast('API key copied to clipboard.', 'success');
    } catch {
      showToast('Copy failed; toggle Show and copy manually.', 'error');
    }
  };
  backdrop.querySelector('#btn-reveal-close').onclick = cleanup;
  backdrop.querySelector('#btn-reveal-done').onclick = cleanup;
  backdrop.onclick = (event) => { if (event.target === backdrop) cleanup(); };
}

function showConfirmModal({ title = 'Confirm Action', kicker = 'Confirmation', message = 'Are you sure you want to proceed?', confirmText = 'Confirm', danger = false } = {}) {
  return new Promise((resolve) => {
    const backdrop = document.createElement('div');
    backdrop.className = 'modal-backdrop';
    backdrop.innerHTML = `
      <div class="cyber-modal-card" role="dialog" aria-modal="true" aria-label="${escapeHtml(title)}">
        <div class="cyber-modal-head">
          <div>
            <span class="kicker ${danger ? 'ui-text-danger' : ''}">${escapeHtml(kicker)}</span>
            <h3>${escapeHtml(title)}</h3>
          </div>
          <button type="button" class="alias-modal-close" id="btn-confirm-close" aria-label="Close">&times;</button>
        </div>
        <div class="cyber-modal-body">
          <p>${escapeHtml(message)}</p>
        </div>
        <div class="cyber-modal-actions">
          <button type="button" class="cancel-button" id="btn-confirm-cancel">Cancel</button>
          <button type="button" class="${danger ? 'danger-button' : 'solid-button'}" id="btn-confirm-ok">${escapeHtml(confirmText)}</button>
        </div>
      </div>
    `;

    document.body.appendChild(backdrop);

    const onEsc = (e) => {
      if (e.key === 'Escape') cleanup(false);
    };
    const cleanup = (confirmed) => {
      document.removeEventListener('keydown', onEsc);
      backdrop.remove();
      resolve(confirmed);
    };
    document.addEventListener('keydown', onEsc);

    backdrop.querySelector('#btn-confirm-close').onclick = () => cleanup(false);
    backdrop.querySelector('#btn-confirm-cancel').onclick = () => cleanup(false);
    backdrop.querySelector('#btn-confirm-ok').onclick = () => cleanup(true);
    backdrop.onclick = (e) => { if (e.target === backdrop) cleanup(false); };
  });
}
// ─────────────────────────────────────────────────────────────
// COMPREHENSIVE 9ROUTER PROVIDER CATALOG DEFINITIONS
// ─────────────────────────────────────────────────────────────
const BUILTIN_PROVIDER_CATALOG = [
  {
    "id": "custom-openai-compatible",
    "name": "OpenAI Compatible",
    "desc": "Any OpenAI-compatible gateway / vLLM / SGLang",
    "icon": "🔌",
    "category": "custom",
    "authType": "custom-openai",
    "defaultModels": [
      "custom-model-1"
    ],
    "alias": "custom-openai-compatible"
  },
  {
    "id": "custom-anthropic-compatible",
    "name": "Anthropic Compatible",
    "desc": "Any Anthropic Messages API proxy endpoint",
    "icon": "🔌",
    "category": "custom",
    "authType": "custom-anthropic",
    "defaultModels": [
      "claude-custom-1"
    ],
    "alias": "custom-anthropic-compatible"
  },
  {
    "id": "custom-embedding",
    "name": "Custom Embedding API",
    "desc": "Self-hosted or cloud embedding proxy endpoint",
    "icon": "📐",
    "category": "custom",
    "authType": "custom-openai",
    "defaultModels": [
      "text-embedding-3-small"
    ],
    "alias": "custom-embedding"
  },
  {
    "id": "antigravity",
    "name": "Google Cloud / Antigravity",
    "desc": "Google Cloud OAuth Device Flow & IDE Code Assist tokens",
    "icon": "🛡️",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "claude-opus-5-5-high",
      "claude-opus-5-5-medium",
      "claude-opus-5-5-low",
      "claude-sonnet-5-5-high",
      "claude-sonnet-5-5-medium",
      "claude-sonnet-5-5-low",
      "gemini-2.5-flash",
      "gemini-2.5-flash-lite",
      "gemini-2.5-flash-thinking",
      "gemini-2.5-pro",
      "gemini-3-flash",
      "gemini-3.1-flash-image",
      "gemini-3.1-flash-lite",
      "gemini-3.5-flash-lite",
      "gemini-3.8-flash-high",
      "gemini-3.8-flash-medium",
      "gemini-3.8-flash-low",
      "gemini-3.8-flash-tiered",
      "gemini-4-argon-high",
      "gemini-4-argon-medium",
      "gemini-4-argon-low",
      "gemini-4-carbon-high",
      "gemini-4-carbon-medium",
      "gemini-4-carbon-low",
      "gemini-4-hydrogen-high",
      "gemini-4-hydrogen-medium",
      "gemini-4-hydrogen-low",
      "gemini-4-hydrogen-xhigh",
      "gemini-4-hydrogen-tiered-high",
      "gemini-4-hydrogen-tiered-xhigh",
      "gemini-4-hydrogen-sonar",
      "gemini-4-neon-high",
      "gemini-4-neon-medium",
      "gemini-4-neon-low",
      "gemini-4-neon-xhigh",
      "gpt-oss-120b-medium"
    ],
    "alias": "ag"
  },
  {
    "id": "codex",
    "name": "OpenAI Codex",
    "desc": "OpenAI Codex CLI & ChatGPT Plus OAuth session tokens",
    "icon": "⚡",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "gpt-5.6-sol",
      "gpt-5.6-sol-review",
      "gpt-5.6-terra",
      "gpt-5.6-terra-review",
      "gpt-5.6-luna",
      "gpt-5.6-luna-review",
      "gpt-5.5",
      "gpt-5.5-review",
      "gpt-5.4",
      "gpt-5.4-review",
      "gpt-5.4-mini",
      "gpt-5.4-mini-review",
      "gpt-5.3-codex-spark",
      "gpt-5.3-codex-spark-review",
      "gpt-5.5-image"
    ],
    "alias": "cx"
  },
  {
    "id": "grok-cli",
    "name": "Grok CLI (Grok Build)",
    "desc": "xAI Grok Build subscription via OAuth device login",
    "icon": "✖️",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "grok-4.5",
      "grok-4.5-high",
      "grok-4.5-medium",
      "grok-4.5-low"
    ],
    "alias": "gcli"
  },
  {
    "id": "github",
    "name": "GitHub Copilot",
    "desc": "GitHub Copilot Device Flow authorization & token",
    "icon": "🐙",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "gpt-5.2",
      "gpt-5.2-codex",
      "gpt-5.3-codex",
      "gpt-5.4",
      "gpt-5.4-mini",
      "claude-haiku-4.5",
      "claude-opus-4.5",
      "claude-sonnet-4.5",
      "claude-sonnet-4.6",
      "claude-opus-4.6",
      "claude-opus-4.7",
      "gemini-2.5-pro",
      "gemini-3-flash-preview",
      "gemini-3.1-pro-preview",
      "grok-code-fast-1",
      "oswe-vscode-prime",
      "goldeneye-free-auto",
      "text-embedding-3-small",
      "text-embedding-3-large"
    ],
    "alias": "gh"
  },
  {
    "id": "claude",
    "name": "Claude Code (OAuth)",
    "desc": "Anthropic Console OAuth authorization code flow",
    "icon": "📜",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "claude-opus-5",
      "claude-fable-5",
      "claude-sonnet-5",
      "claude-haiku-4-5-20251001"
    ],
    "alias": "cc"
  },
  {
    "id": "kiro",
    "name": "Kiro IDE",
    "desc": "Kiro developer social/device authentication & AWS Cognito",
    "icon": "🔮",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "claude-opus-5",
      "claude-opus-5-thinking",
      "claude-opus-5-agentic",
      "claude-opus-5-thinking-agentic",
      "claude-opus-4.8",
      "claude-opus-4.8-thinking",
      "claude-opus-4.8-agentic",
      "claude-opus-4.8-thinking-agentic",
      "claude-opus-4.7",
      "claude-opus-4.7-thinking",
      "claude-opus-4.7-agentic",
      "claude-opus-4.7-thinking-agentic",
      "claude-opus-4.5",
      "claude-opus-4.5-thinking",
      "claude-opus-4.5-agentic",
      "claude-opus-4.5-thinking-agentic",
      "claude-sonnet-5",
      "claude-sonnet-4.5",
      "claude-haiku-4.5",
      "deepseek-3.2"
    ],
    "alias": "kr"
  },
  {
    "id": "qoder",
    "name": "Qoder IDE",
    "desc": "Qoder Developer Cloud auth token & device code",
    "icon": "⚡",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "ultimate",
      "auto",
      "performance",
      "efficient",
      "qmodel_preview",
      "qmodel_latest",
      "qmodel",
      "kmodel_latest",
      "kmodel",
      "gm51model",
      "dmodel",
      "dfmodel",
      "mmodel"
    ],
    "alias": "qd"
  },
  {
    "id": "zcode",
    "name": "ZCode (Z.ai)",
    "desc": "Z.ai Start Plan / Weekend Build via OAuth device flow",
    "icon": "⚡",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "glm-5.3",
      "glm-5.3-flash"
    ],
    "alias": "zc"
  },
  {
    "id": "zcode-pass",
    "name": "ZCode Pass",
    "desc": "Z.ai GLM Coding Plan via API key",
    "icon": "⚡",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "GLM Coding Plan API key",
    "defaultModels": [
      "glm-5.4",
      "glm-5.3",
      "glm-5.3-flash"
    ],
    "alias": "zcode-pass"
  },
  {
    "id": "deepseek-web",
    "name": "DeepSeek Web",
    "desc": "DeepSeek-V4 Pro, DeepSeek-V4 Flash, DeepSeek-R1 & DeepSeek-V3.2",
    "icon": "🐳",
    "category": "oauth",
    "authType": "deepseek-web",
    "defaultModels": [
      "deepseek-v4-pro",
      "deepseek-v4-pro-think",
      "deepseek-v4-pro-search",
      "deepseek-v4-flash",
      "deepseek-v4-flash-think",
      "deepseek-v4-flash-search",
      "deepseek-chat",
      "deepseek-reasoner",
      "DeepSeek-R1",
      "DeepSeek-V3.2"
    ],
    "alias": "ds-web"
  },
  {
    "id": "cursor",
    "name": "Cursor IDE",
    "desc": "Cursor Workos token & local state.vscdb session import",
    "icon": "🖱️",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "default",
      "auto",
      "claude-4.7-opus-high",
      "claude-4.6-opus-max",
      "claude-4.6-sonnet-medium-thinking",
      "claude-4.5-opus-high-thinking",
      "claude-4.5-sonnet-thinking",
      "claude-4.5-haiku",
      "gpt-5.5",
      "gpt-5.4",
      "gpt-5.3-codex",
      "gpt-5.2-codex",
      "gemini-3.1-pro-preview",
      "gemini-3-flash-preview",
      "kimi-k2.5"
    ],
    "alias": "cu"
  },
  {
    "id": "windsurf",
    "name": "Windsurf IDE",
    "desc": "Codeium Windsurf auth token & session key",
    "icon": "🏄",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "swe-1.6-fast",
      "swe-1.6",
      "swe-1.5-fast",
      "swe-1.5",
      "claude-opus-4.7-max",
      "claude-opus-4.7-xhigh",
      "claude-opus-4.7-high",
      "claude-opus-4.7-medium",
      "claude-opus-4.7-low",
      "claude-opus-4.7-review",
      "claude-sonnet-4.6-thinking-1m",
      "claude-sonnet-4.6-1m",
      "claude-sonnet-4.6-thinking",
      "claude-sonnet-4.6",
      "claude-opus-4.6-thinking",
      "claude-opus-4.6",
      "claude-opus-4.5-thinking",
      "claude-opus-4.5",
      "claude-sonnet-4.5-thinking",
      "claude-sonnet-4.5",
      "claude-haiku-4.5",
      "gpt-5.5-xhigh-fast",
      "gpt-5.5-xhigh",
      "gpt-5.5-high-fast",
      "gpt-5.5-high",
      "gpt-5.5-medium-fast",
      "gpt-5.5-medium",
      "gpt-5.5-low-fast",
      "gpt-5.5-low",
      "gpt-5.5-none-fast",
      "gpt-5.5-none",
      "gpt-5.4-xhigh-fast",
      "gpt-5.4-xhigh",
      "gpt-5.4-high-fast",
      "gpt-5.4-high",
      "gpt-5.4-medium-fast",
      "gpt-5.4-medium",
      "gpt-5.4-low-fast",
      "gpt-5.4-low",
      "gpt-5.4-none-fast",
      "gpt-5.4-none",
      "gpt-5.4-mini-xhigh",
      "gpt-5.4-mini-high",
      "gpt-5.4-mini-medium",
      "gpt-5.4-mini-low",
      "gpt-5.3-codex-xhigh-fast",
      "gpt-5.3-codex-xhigh",
      "gpt-5.3-codex-high-fast",
      "gpt-5.3-codex-high",
      "gpt-5.3-codex-medium-fast",
      "gpt-5.3-codex-medium",
      "gpt-5.3-codex-low-fast",
      "gpt-5.3-codex-low",
      "gpt-5.2-xhigh",
      "gpt-5.2-high",
      "gpt-5.2-medium",
      "gpt-5.2-low",
      "gpt-5.2-none",
      "gpt-5",
      "gpt-4.1",
      "gpt-4.1-mini",
      "gpt-4.1-nano",
      "gpt-4o",
      "gpt-4o-mini",
      "gemini-3.1-pro-high",
      "gemini-3.1-pro-low",
      "gemini-3.0-flash-high",
      "gemini-3.0-flash-medium",
      "gemini-3.0-flash-low",
      "gemini-3.0-flash-minimal",
      "gemini-2.5-pro",
      "deepseek-v4",
      "kimi-k2.6",
      "kimi-k2.5",
      "glm-5.1"
    ],
    "alias": "ws"
  },
  {
    "id": "trae",
    "name": "Trae IDE",
    "desc": "ByteDance Trae Cloud-IDE-JWT authorization token",
    "icon": "🎯",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "auto",
      "work",
      "gemini-3.1-pro",
      "gemini-3-flash-solo",
      "minimax-m3",
      "minimax-m2.7",
      "kimi-k2.5",
      "gpt-5.4",
      "gpt-5.2"
    ],
    "alias": "tr"
  },
  {
    "id": "cline",
    "name": "Cline",
    "desc": "Cline VS Code extension OAuth session",
    "icon": "🤖",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "anthropic/claude-opus-4.7",
      "anthropic/claude-sonnet-4.6",
      "anthropic/claude-opus-4.6",
      "openai/gpt-5.3-codex",
      "openai/gpt-5.4",
      "google/gemini-3.1-pro-preview",
      "google/gemini-3.1-flash-lite-preview",
      "kwaipilot/kat-coder-pro"
    ],
    "alias": "cl"
  },
  {
    "id": "clinepass",
    "name": "ClinePass",
    "desc": "ClinePass subscription gateway integration",
    "icon": "🎟️",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "cline-pass/glm-5.2",
      "cline-pass/kimi-k2.7-code",
      "cline-pass/kimi-k2.6",
      "cline-pass/deepseek-v4-pro",
      "cline-pass/deepseek-v4-flash",
      "cline-pass/mimo-v2.5",
      "cline-pass/mimo-v2.5-pro",
      "cline-pass/minimax-m3",
      "cline-pass/qwen3.7-max",
      "cline-pass/qwen3.7-plus"
    ],
    "alias": "cp"
  },
  {
    "id": "codebuddy-cn",
    "name": "CodeBuddy (CN)",
    "desc": "Tencent CodeBuddy Chinese regional authentication",
    "icon": "🐧",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "glm-5.2",
      "glm-5.1",
      "glm-5.0",
      "glm-5.0-turbo",
      "glm-5v-turbo",
      "glm-4.7",
      "minimax-m3",
      "minimax-m2.7",
      "kimi-k2.7",
      "kimi-k2.6",
      "kimi-k2.5",
      "hy3-preview",
      "deepseek-v4-pro",
      "deepseek-v4-flash",
      "deepseek-v3-2-volc"
    ],
    "alias": "cd"
  },
  {
    "id": "codebuddy-intl",
    "name": "CodeBuddy (Intl)",
    "desc": "Tencent CodeBuddy International cloud token",
    "icon": "🌐",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "glm-5.2",
      "glm-5.1",
      "glm-5.0",
      "glm-5.0-turbo",
      "glm-5v-turbo",
      "glm-4.7",
      "minimax-m3",
      "minimax-m2.7",
      "kimi-k2.7",
      "kimi-k2.6",
      "kimi-k2.5",
      "hy3-preview",
      "deepseek-v4-pro",
      "deepseek-v4-flash",
      "deepseek-v3-2-volc"
    ],
    "alias": "cbai"
  },
  {
    "id": "devin-cli",
    "name": "Devin CLI",
    "desc": "Cognition Devin CLI session token import",
    "icon": "🧑‍💻",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "swe-1.6-fast",
      "swe-1.6",
      "swe-1.5-fast",
      "swe-1.5",
      "claude-opus-4.7-max",
      "claude-opus-4.7-high",
      "claude-opus-4.7-medium",
      "claude-opus-4.7-low",
      "claude-sonnet-4.6-thinking-1m",
      "claude-sonnet-4.6-thinking",
      "claude-sonnet-4.6",
      "claude-opus-4.6-thinking",
      "claude-opus-4.6",
      "claude-sonnet-4.5",
      "claude-haiku-4.5",
      "gpt-5.5-xhigh",
      "gpt-5.5-high",
      "gpt-5.5-medium",
      "gpt-5.5-low",
      "gpt-5.4-high",
      "gpt-5.4-medium",
      "gpt-5.4-low",
      "gpt-5.3-codex-high",
      "gpt-5.3-codex-medium",
      "gpt-5.3-codex-low",
      "gpt-5.2-high",
      "gpt-5.2-medium",
      "gpt-5.2-low",
      "gemini-3.1-pro-high",
      "gemini-3.1-pro-low",
      "gemini-3.0-flash-high",
      "gemini-2.5-pro",
      "deepseek-v4",
      "kimi-k2.6",
      "glm-5.1"
    ],
    "alias": "dv"
  },
  {
    "id": "kimi",
    "name": "Kimi Coding (OAuth)",
    "desc": "Moonshot Kimi developer OAuth authentication",
    "icon": "🌙",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [
      "kimi-k3",
      "k3",
      "kimi-for-coding",
      "kimi-for-coding-highspeed",
      "kimi-k2.7-code",
      "kimi-k2.7-code-highspeed",
      "kimi-k2.6",
      "kimi-k2.5",
      "kimi-k2.5-thinking",
      "kimi-latest"
    ],
    "alias": "km"
  },
  {
    "id": "zed",
    "name": "Zed Editor",
    "desc": "Zed assistant OAuth token & session key",
    "icon": "⚡",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [],
    "alias": "zd"
  },
  {
    "id": "gitlab",
    "name": "GitLab Duo",
    "desc": "GitLab Duo code suggestions personal token",
    "icon": "🦊",
    "category": "oauth",
    "authType": "oauth",
    "defaultModels": [],
    "alias": "gl"
  },
  {
    "id": "ollama",
    "name": "Ollama (Local)",
    "desc": "Local open-source models via HTTP (No key required)",
    "icon": "🦙",
    "category": "free",
    "authType": "noauth",
    "defaultUrl": "http://localhost:11434",
    "defaultModels": [
      "gpt-oss:120b",
      "kimi-k2.5",
      "glm-5",
      "minimax-m2.5",
      "glm-4.7-flash",
      "qwen3.5",
      "minimax-m3"
    ],
    "alias": "ollama"
  },
  {
    "id": "lmstudio",
    "name": "LM Studio",
    "desc": "Local LLM runner with OpenAI API endpoint",
    "icon": "💻",
    "category": "free",
    "authType": "noauth",
    "defaultUrl": "http://localhost:1234/v1",
    "defaultModels": [
      "local-model"
    ],
    "alias": "lmstudio"
  },
  {
    "id": "vllm",
    "name": "vLLM / SGLang",
    "desc": "High-throughput local LLM server",
    "icon": "⚡",
    "category": "free",
    "authType": "noauth",
    "defaultUrl": "http://localhost:8000/v1",
    "defaultModels": [
      "vllm-default"
    ],
    "alias": "vllm"
  },
  {
    "id": "opencode",
    "name": "OpenCode Zen (Free)",
    "desc": "Free public community AI endpoint (1-click activate)",
    "icon": "🎁",
    "category": "free",
    "authType": "free",
    "defaultUrl": "https://opencode.ai/zen/v1/chat/completions",
    "defaultModels": [
      "big-pickle",
      "mimo-v2.6-flash-free",
      "mimo-v2.5-free",
      "muse-spark-1.3-contributor-free",
      "muse-spark-1.2-contributor-free",
      "ling-3.0-flash-fin-free",
      "nemotron-3-ultra-free",
      "nemotron-3.5-lightning-free",
      "laguna-s-2.1-free",
      "deepseek-v4-flash-free",
      "union-alpha",
      "union-alpha-free"
    ],
    "alias": "oc"
  },
  {
    "id": "opencode-go",
    "name": "OpenCode Go",
    "desc": "OpenCode Go fast paid inference",
    "icon": "🎁",
    "category": "apikey",
    "authType": "apikey",
    "defaultModels": [
      "glm-5.2",
      "glm-5.1",
      "kimi-k2.7-code",
      "kimi-k2.6",
      "deepseek-v4-pro",
      "deepseek-v4-flash",
      "mimo-v2.5",
      "mimo-v2.5-pro",
      "minimax-m3",
      "minimax-m2.7",
      "minimax-m2.5",
      "qwen3.7-max",
      "qwen3.7-plus",
      "qwen3.6-plus"
    ],
    "alias": "ocg"
  },
  {
    "id": "ddg",
    "name": "DuckDuckGo AI (Free)",
    "desc": "Free privacy-focused AI chat proxy",
    "icon": "🦆",
    "category": "free",
    "authType": "free",
    "defaultModels": [
      "gpt-4o-mini",
      "claude-3-haiku",
      "llama-3.1-70b",
      "mixtral-8x7b"
    ],
    "alias": "ddg"
  },
  {
    "id": "kilo-gateway",
    "name": "Kilo Gateway (Free)",
    "desc": "Kilo free tier public inference relay",
    "icon": "📦",
    "category": "free",
    "authType": "free",
    "defaultModels": [
      "kilo-auto/free",
      "nvidia/nemotron-3-super-120b-a12b:free",
      "nvidia/nemotron-3-ultra-550b-a55b:free",
      "kwaipilot/kat-coder-pro-v2.5:free",
      "kilo-auto/frontier",
      "kilo-auto/balanced"
    ],
    "alias": "kgw"
  },
  {
    "id": "mimo-free",
    "name": "Xiaomi MiMo (Free)",
    "desc": "Xiaomi MiMo developer free tier endpoints",
    "icon": "📱",
    "category": "free",
    "authType": "free",
    "defaultModels": [
      "mimo-auto"
    ],
    "alias": "mmf"
  },
  {
    "id": "bazaarlink",
    "name": "BazaarLink (Free)",
    "desc": "Decentralized AI gateway free nodes",
    "icon": "🏬",
    "category": "free",
    "authType": "free",
    "defaultModels": [
      "auto:free",
      "claude-opus-4.7",
      "claude-sonnet-4.6",
      "claude-haiku-4.5",
      "gpt-5.5",
      "gpt-5.4",
      "gpt-5.4-mini",
      "gpt-5.4-nano",
      "grok-4.3",
      "grok-4.20",
      "gemini-3.1-pro-preview",
      "gemini-3-flash-preview",
      "gemini-3.1-flash-lite-preview",
      "kimi-k2.6",
      "kimi-k2.5",
      "glm-5.1",
      "glm-5",
      "mimo-v2.5-pro",
      "mimo-v2.5",
      "minimax-m3",
      "minimax-m2.7",
      "minimax-m2.5",
      "qwen3.6-plus",
      "nemotron-3-super-120b-a12b"
    ],
    "alias": "bzl"
  },
  {
    "id": "edge-tts",
    "name": "Edge TTS (Free Voice)",
    "desc": "Microsoft Edge neural voice synthesis without credentials",
    "icon": "🗣️",
    "category": "free",
    "authType": "free",
    "defaultModels": [],
    "alias": "edge-tts"
  },
  {
    "id": "openai",
    "name": "OpenAI",
    "desc": "GPT-5.5, GPT-5.4, o4-mini, o3 & embeddings",
    "icon": "⚡",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-proj-...",
    "defaultModels": [
      "gpt-5.6-sol",
      "gpt-5.5",
      "gpt-5.4",
      "gpt-5.4-mini",
      "gpt-5.4-nano",
      "gpt-5.3-codex",
      "gpt-5.2",
      "gpt-5.1",
      "gpt-5",
      "gpt-5-mini",
      "o4-mini",
      "o3-pro",
      "o3",
      "o3-mini",
      "gpt-4.1",
      "gpt-4.1-mini",
      "gpt-4o",
      "gpt-4o-mini",
      "text-embedding-3-large",
      "text-embedding-3-small",
      "gpt-image-1",
      "gpt-4o-mini-tts",
      "whisper-1"
    ],
    "alias": "oa"
  },
  {
    "id": "anthropic",
    "name": "Anthropic",
    "desc": "Claude 5, Claude Opus 4.8, Sonnet 4.6 & Haiku 4.5",
    "icon": "🧠",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-ant-api03-...",
    "defaultModels": [
      "claude-opus-5",
      "claude-sonnet-5",
      "claude-fable-5",
      "claude-opus-4-8",
      "claude-opus-4-7",
      "claude-sonnet-4-6",
      "claude-opus-4-6",
      "claude-opus-4-5",
      "claude-sonnet-4-5",
      "claude-haiku-4-5-20251001",
      "claude-sonnet-4-20250514",
      "claude-opus-4-20250514"
    ],
    "alias": "ant"
  },
  {
    "id": "gemini",
    "name": "Google Gemini",
    "desc": "Gemini 3.1 Pro, 3 Flash, 2.5 Pro & Gemma 4",
    "icon": "✨",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "AIzaSy...",
    "defaultModels": [
      "gemini-3.1-pro-preview",
      "gemini-3-flash-preview",
      "gemini-3.1-flash-lite-preview",
      "gemini-3-pro-preview",
      "gemini-2.5-pro",
      "gemini-2.5-flash",
      "gemini-2.5-flash-lite",
      "gemma-4-31b-it",
      "gemini-embedding-001"
    ],
    "alias": "gemini"
  },
  {
    "id": "deepseek",
    "name": "DeepSeek",
    "desc": "DeepSeek-V4 Pro, DeepSeek-V3, Reasoner",
    "icon": "🐋",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-...",
    "defaultModels": [
      "deepseek-v4-pro",
      "deepseek-v4-pro-max",
      "deepseek-v4-pro-none",
      "deepseek-v4-flash",
      "deepseek-chat",
      "deepseek-reasoner"
    ],
    "alias": "ds"
  },
  {
    "id": "groq",
    "name": "Groq",
    "desc": "Ultra-fast Llama 4, Qwen 3, GPT-OSS & Whisper",
    "icon": "🚀",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "gsk_...",
    "defaultModels": [
      "meta-llama/llama-4-maverick-17b-128e-instruct",
      "meta-llama/llama-4-scout-17b-16e-instruct",
      "openai/gpt-oss-120b",
      "qwen/qwen3-32b",
      "llama-3.3-70b-versatile",
      "whisper-large-v3-turbo",
      "whisper-large-v3"
    ],
    "alias": "gq"
  },
  {
    "id": "openrouter",
    "name": "OpenRouter",
    "desc": "Unified multi-provider gateway (Claude, GPT-5, Gemini, DeepSeek)",
    "icon": "🌐",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-or-v1-...",
    "defaultModels": [
      "openrouter/auto",
      "anthropic/claude-opus-4.7",
      "anthropic/claude-sonnet-4.6",
      "openai/gpt-5.5",
      "openai/gpt-5.4",
      "openai/gpt-5.4-mini",
      "google/gemini-3.1-pro-preview",
      "google/gemini-3-flash-preview",
      "deepseek/deepseek-v4-pro",
      "deepseek/deepseek-v4-flash",
      "deepseek/deepseek-r1",
      "x-ai/grok-4.20",
      "qwen/qwen3.6-plus",
      "moonshotai/kimi-k2.6",
      "z-ai/glm-5.2",
      "minimax/minimax-m3",
      "openai/text-embedding-3-large",
      "openai/text-embedding-3-small"
    ],
    "alias": "or"
  },
  {
    "id": "mistral",
    "name": "Mistral AI",
    "desc": "Mistral Large 3, Devstral, Codestral, DeepSeek V4.1 & GLM 5.3",
    "icon": "🌪️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "mistral-large-latest",
      "mistral-medium-latest",
      "mistral-small-latest",
      "devstral-latest",
      "codestral-latest",
      "magistral-medium-latest",
      "magistral-small-latest",
      "pixtral-large-latest",
      "mistral-embed",
      "deepseek-v4-1-flash",
      "zai-glm-5-3-flash"
    ],
    "alias": "mistral"
  },
  {
    "id": "freepi",
    "name": "FreePi",
    "desc": "FreePi CLI JWT gateway (DeepSeek V4, GLM-5.3, Qwen3.7, Ling, Solar, HY4)",
    "icon": "🥧",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "eyJ... (JWT from free-pi-cli)",
    "defaultModels": [
      "deepseek-v4-flash",
      "deepseek-v4.1-flash",
      "glm-5.3-flash",
      "qwen3.7-flash",
      "gpt-oss-20b",
      "ling-3.1-flash",
      "ling-3.0-flash",
      "ling-3.0-tiny",
      "solar-mini-4",
      "hy4-flash"
    ],
    "alias": "fp"
  },
  {
    "id": "together",
    "name": "Together AI",
    "desc": "Open source LLMs and fine-tunes",
    "icon": "🤝",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "meta-llama/Llama-3.3-70B-Instruct-Turbo",
      "deepseek-ai/DeepSeek-R1",
      "Qwen/Qwen3-235B-A22B",
      "meta-llama/Llama-4-Maverick-17B-128E-Instruct-FP8",
      "BAAI/bge-large-en-v1.5",
      "togethercomputer/m2-bert-80M-8k-retrieval"
    ],
    "alias": "tg"
  },
  {
    "id": "cerebras",
    "name": "Cerebras",
    "desc": "Wafer-scale LLaMA inference",
    "icon": "⚡",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "csk-...",
    "defaultModels": [
      "gpt-oss-120b",
      "zai-glm-4.7",
      "llama-3.3-70b",
      "llama-4-scout-17b-16e-instruct",
      "qwen-3-235b-a22b-instruct-2507",
      "qwen-3-32b"
    ],
    "alias": "cb"
  },
  {
    "id": "fireworks",
    "name": "Fireworks AI",
    "desc": "Fast serverless model endpoints",
    "icon": "🎆",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "fw_...",
    "defaultModels": [
      "accounts/fireworks/models/deepseek-v3p1",
      "accounts/fireworks/models/llama-v3p3-70b-instruct",
      "accounts/fireworks/models/qwen3-235b-a22b",
      "nomic-ai/nomic-embed-text-v1.5"
    ],
    "alias": "fw"
  },
  {
    "id": "xai",
    "name": "xAI (Grok)",
    "desc": "Grok 4.5, Grok 4.20, Grok 4 & Grok Code Fast",
    "icon": "✖️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "xai-...",
    "defaultModels": [
      "grok-4.5",
      "grok-4.3",
      "grok-4.20-reasoning",
      "grok-4.20",
      "grok-4.1-fast-reasoning",
      "grok-4",
      "grok-4-fast-reasoning",
      "grok-code-fast-1",
      "grok-3"
    ],
    "alias": "xai"
  },
  {
    "id": "azure",
    "name": "Azure OpenAI",
    "desc": "Microsoft Azure OpenAI Service Endpoint",
    "icon": "☁️",
    "category": "apikey",
    "authType": "azure",
    "defaultModels": [],
    "alias": "az"
  },
  {
    "id": "cloudflare-ai",
    "name": "Cloudflare Workers AI",
    "desc": "Serverless GPU inference at the edge",
    "icon": "🔶",
    "category": "apikey",
    "authType": "cloudflare",
    "defaultModels": [
      "@cf/meta/llama-3.2-1b-instruct",
      "@cf/meta/llama-3.2-3b-instruct",
      "@cf/meta/llama-3.1-8b-instruct-fp8-fast",
      "@cf/meta/llama-3.1-8b-instruct-awq",
      "@cf/mistralai/mistral-small-3.1-24b-instruct",
      "@cf/meta/llama-3.1-70b-instruct-fp8-fast",
      "@cf/meta/llama-3.3-70b-instruct-fp8-fast",
      "@cf/deepseek-ai/deepseek-r1-distill-qwen-32b",
      "@cf/moonshotai/kimi-k2.5",
      "@cf/moonshotai/kimi-k2.6",
      "@cf/zai-org/glm-4.7-flash",
      "@cf/qwen/qwq-32b",
      "@cf/qwen/qwen2.5-coder-32b-instruct",
      "@cf/black-forest-labs/flux-2-klein-9b"
    ],
    "alias": "cf"
  },
  {
    "id": "perplexity",
    "name": "Perplexity AI",
    "desc": "Online search-augmented sonar models",
    "icon": "🔍",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "pplx-...",
    "defaultModels": [
      "sonar-pro",
      "sonar"
    ],
    "alias": "pplx"
  },
  {
    "id": "cohere",
    "name": "Cohere",
    "desc": "Command R+, Command R, & Cohere Embed",
    "icon": "🔮",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "command-r-plus-08-2024",
      "command-r-08-2024",
      "command-a-03-2025"
    ],
    "alias": "cohere"
  },
  {
    "id": "minimax",
    "name": "MiniMax",
    "desc": "MiniMax text-01, abab6.5, & voice synthesis",
    "icon": "⚡",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "MiniMax-M3",
      "MiniMax-M2.7",
      "MiniMax-M2.5",
      "MiniMax-M2.1",
      "minimax-image-01"
    ],
    "alias": "mm"
  },
  {
    "id": "qwen",
    "name": "Qwen (DashScope)",
    "desc": "Alibaba Cloud Qwen-Max, Qwen-Plus, Qwen-Coder",
    "icon": "☁️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-...",
    "defaultModels": [
      "qwen3-coder-plus",
      "qwen3-coder-flash",
      "vision-model",
      "coder-model"
    ],
    "alias": "qwen"
  },
  {
    "id": "baidu",
    "name": "Baidu Qianfan",
    "desc": "ERNIE-4.0 & Qianfan enterprise LLM models",
    "icon": "🇨🇳",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "deepseek-v4-pro",
      "deepseek-v4-flash",
      "glm-5.2",
      "glm-5.1",
      "kimi-k2.6",
      "qwen3.5-397b-a17b",
      "qwen3.5-27b"
    ],
    "alias": "qianfan"
  },
  {
    "id": "volcengine-ark",
    "name": "Volcengine Ark (Doubao)",
    "desc": "ByteDance Doubao enterprise model deployments",
    "icon": "🌋",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "Doubao-Seed-2.0-Code",
      "Doubao-Seed-2.0-pro",
      "Doubao-Seed-2.0-lite",
      "Doubao-Seed-Code",
      "DeepSeek-V4-Flash",
      "DeepSeek-V4-Pro",
      "GLM-5.1",
      "MiniMax-M2.7",
      "Kimi-K2.6"
    ],
    "alias": "ark"
  },
  {
    "id": "siliconflow",
    "name": "SiliconFlow",
    "desc": "High-speed cloud serverless inference endpoints",
    "icon": "🌊",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-...",
    "defaultModels": [
      "deepseek-ai/DeepSeek-V4-Pro",
      "deepseek-ai/DeepSeek-V4-Flash",
      "deepseek-ai/DeepSeek-V3.2",
      "deepseek-ai/DeepSeek-V3.2-Exp",
      "deepseek-ai/DeepSeek-V3.1",
      "deepseek-ai/DeepSeek-V3.1-Terminus",
      "deepseek-ai/DeepSeek-R1",
      "Qwen/Qwen3.5-397B-A17B",
      "Qwen/Qwen3.5-122B-A10B",
      "zai-org/GLM-5.1",
      "zai-org/GLM-5",
      "moonshotai/Kimi-K2.6",
      "moonshotai/Kimi-K2.5",
      "openai/gpt-oss-120b",
      "MiniMaxAI/MiniMax-M2.5",
      "inclusionAI/Ling-flash-2.0"
    ],
    "alias": "siliconflow"
  },
  {
    "id": "sambanova",
    "name": "SambaNova",
    "desc": "DataScale ultra-low latency inference engine",
    "icon": "⚡",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "MiniMax-M2.7"
    ],
    "alias": "samba"
  },
  {
    "id": "hyperbolic",
    "name": "Hyperbolic",
    "desc": "Decentralized GPU compute inference cloud",
    "icon": "📐",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "Qwen/QwQ-32B",
      "deepseek-ai/DeepSeek-R1",
      "deepseek-ai/DeepSeek-V3",
      "meta-llama/Llama-3.3-70B-Instruct",
      "meta-llama/Llama-3.2-3B-Instruct",
      "Qwen/Qwen2.5-72B-Instruct",
      "Qwen/Qwen2.5-Coder-32B-Instruct",
      "NousResearch/Hermes-3-Llama-3.1-70B"
    ],
    "alias": "hyp"
  },
  {
    "id": "voyage-ai",
    "name": "Voyage AI",
    "desc": "State-of-the-art embedding and reranker models",
    "icon": "🧭",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "pa-...",
    "defaultModels": [
      "voyage-3-large",
      "voyage-3.5",
      "voyage-3.5-lite",
      "voyage-code-3",
      "voyage-finance-2",
      "voyage-law-2",
      "voyage-multilingual-2"
    ],
    "alias": "voyage-ai"
  },
  {
    "id": "exa",
    "name": "Exa AI Search",
    "desc": "Neural web search and content retrieval API",
    "icon": "🔎",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [],
    "alias": "exa"
  },
  {
    "id": "tavily",
    "name": "Tavily Search",
    "desc": "Search engine optimized for LLM agents & RAG",
    "icon": "🌐",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "tvly-...",
    "defaultModels": [],
    "alias": "tavily"
  },
  {
    "id": "jina-ai",
    "name": "Jina AI",
    "desc": "Jina Reader, embeddings, and web scraping API",
    "icon": "🦊",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "jina_...",
    "defaultModels": [
      "jina-embeddings-v3",
      "jina-embeddings-v2-base-en",
      "jina-embeddings-v2-base-code"
    ],
    "alias": "jina"
  },
  {
    "id": "elevenlabs",
    "name": "ElevenLabs",
    "desc": "Realistic AI voice cloning and speech synthesis",
    "icon": "🎙️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk_...",
    "defaultModels": [
      "eleven_multilingual_v2",
      "eleven_turbo_v2_5"
    ],
    "alias": "el"
  },
  {
    "id": "deepgram",
    "name": "DeepGram STT",
    "desc": "Real-time speech-to-text audio transcription",
    "icon": "🎙️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "nova-3"
    ],
    "alias": "dg"
  },
  {
    "id": "cartesia",
    "name": "Cartesia TTS",
    "desc": "Sonic ultra-low-latency real-time voice API",
    "icon": "🔊",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "sonic-2",
      "sonic-3"
    ],
    "alias": "cartesia"
  },
  {
    "id": "fal-ai",
    "name": "Fal AI Media",
    "desc": "Flux, SDXL, Fast Lightning generation endpoints",
    "icon": "🎨",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "...",
    "defaultModels": [
      "fal-ai/flux/schnell"
    ],
    "alias": "fal"
  },
  {
    "id": "stability-ai",
    "name": "Stability AI",
    "desc": "Stable Diffusion 3.5, Ultra, and Image API",
    "icon": "🖼️",
    "category": "apikey",
    "authType": "apikey",
    "keyPlaceholder": "sk-...",
    "defaultModels": [
      "stable-image-ultra"
    ],
    "alias": "stability"
  },
  {
    "id": "iflow",
    "name": "iFlow (Web Session)",
    "desc": "Browser session cookie authentication",
    "icon": "🍪",
    "category": "apikey",
    "authType": "cookie",
    "defaultModels": [
      "qwen3-coder-plus",
      "qwen3-max",
      "qwen3-vl-plus",
      "qwen3-max-preview",
      "qwen3-235b",
      "qwen3-235b-a22b-instruct",
      "qwen3-235b-a22b-thinking-2507",
      "qwen3-32b",
      "kimi-k2",
      "deepseek-v3.2",
      "deepseek-v3.1",
      "deepseek-v3",
      "deepseek-r1",
      "glm-4.7",
      "iflow-rome-30ba3b"
    ],
    "alias": "if"
  },
  {
    "id": "grok-web",
    "name": "Grok Web (Cookie)",
    "desc": "Grok browser SSO cookie authentication",
    "icon": "🍪",
    "category": "apikey",
    "authType": "cookie",
    "defaultModels": [
      "grok-3",
      "grok-3-mini",
      "grok-3-thinking",
      "grok-4",
      "grok-4-mini",
      "grok-4-thinking",
      "grok-4-heavy",
      "grok-4.1-mini",
      "grok-4.1-fast",
      "grok-4.1-expert",
      "grok-4.1-thinking",
      "grok-4.2"
    ],
    "alias": "gw"
  }
];

const DEFAULT_PROVIDER_IDS = new Set(['antigravity', 'mistral', 'zcode', 'zcode-pass']);
let KNOWN_PROVIDER_CATALOG = BUILTIN_PROVIDER_CATALOG.filter((provider) => DEFAULT_PROVIDER_IDS.has(provider.id));

function renderProviderIcon(providerId) {
  let iconName = (providerId || '').toLowerCase();
  const aliasMap = {
    'custom-openai-compatible': 'openai',
    'custom-anthropic-compatible': 'anthropic',
    'custom-embedding': 'openai',
    'ollama-local': 'ollama',
    'lmstudio': 'local-device',
    'vllm': 'local-device',
    'opencode': 'opencode',
    'duckduckgo-ai': 'brave-search',
    'xiaomi-mimo': 'xiaomi-mimo',
    'zcode-pass': 'glm',
    'baidu-qianfan': 'baidu',
    'cloudflare': 'cloudflare-ai',
    'jina': 'jina-ai',
    'codebuddy': 'codebuddy-cn',
    'devin': 'devin-cli'
  };
  if (aliasMap[iconName]) {
    iconName = aliasMap[iconName];
  }
  if (iconName.startsWith('openai-compatible')) iconName = 'openai';
  if (iconName.startsWith('anthropic-compatible')) iconName = 'anthropic';

  const iconSrc = `/providers/${encodeURIComponent(iconName)}.png?v=2.9.29`;
  return `
    <div class="provider-brand-icon-wrapper">
      <img src="${iconSrc}" class="provider-brand-icon" alt="${escapeHtml(providerId)}" onerror="this.onerror=null; this.style.display='none'; this.nextElementSibling.style.display='inline-flex';" />
      <span class="material-symbols-outlined fallback-icon" style="display:none; font-size: 16px;" aria-hidden="true">hub</span>
    </div>
  `;
}

function getProviderStats(providerId, connections = []) {
  const items = connections.filter((c) => (c.provider || '').toLowerCase() === providerId.toLowerCase());
  const active = items.filter(isItemActive);
  return { total: items.length, active: active.length, items };
}

let providerCurrentPage = 1;
const providerPageSize = 25;

// ─────────────────────────────────────────────────────────────
// 1. MAIN PROVIDERS CATALOG VIEW (#providers)
// ─────────────────────────────────────────────────────────────
function renderProviders(payload) {
  const conns = payload.connections || [];
  const nodes = payload.nodes || [];
  const providerStats = payload.providerStats || {};
  
  const openaiNodes = nodes.filter((n) => n.type === 'openai-compatible');
  const anthropicNodes = nodes.filter((n) => n.type === 'anthropic-compatible');

  const oauthItems = KNOWN_PROVIDER_CATALOG.filter((p) => p.category === 'oauth');
  const freeItems = KNOWN_PROVIDER_CATALOG.filter((p) => p.category === 'free');
  const apiKeyItems = KNOWN_PROVIDER_CATALOG.filter((p) => p.category === 'apikey');

  function renderCategoryGrid(items, categoryTitle, extraActionHtml = '') {
    if (items.length === 0) return '';
    return `
      <section class="provider-category-section">
        <div class="provider-category-head">
          <h3>${escapeHtml(categoryTitle)}</h3>
          ${extraActionHtml}
        </div>
        <div class="category-card-grid">
          ${items.map((cat, idx) => {
            const stats = providerStats[cat.id] || getProviderStats(cat.id, conns);
            const hasConns = stats.total > 0;
            return `
              <div class="provider-cat-card usage-row-enter" style="--row-i:${Math.min(idx, 24)}" data-open-provider="${escapeHtml(cat.id)}">
                <div class="provider-cat-main">
                  ${renderProviderIcon(cat.id, cat.icon)}
                  <div class="provider-cat-info">
                    <strong>${escapeHtml(cat.name)}</strong>
                    <p>${escapeHtml(cat.desc)}</p>
                  </div>
                </div>
                <div class="provider-cat-meta">
                  <span class="provider-cat-badge ${hasConns ? 'has-conns' : 'no-conns'}">
                    ${hasConns ? `${stats.active}/${stats.total} Connected` : 'Not Configured'}
                  </span>
                  <span class="table-badge active">
                    Public: alias-only
                  </span>
                </div>
              </div>
            `;
          }).join('')}
        </div>
      </section>
    `;
  }

  function renderCustomNodesSection() {
    const allCustomNodes = [...openaiNodes, ...anthropicNodes];
    return `
      <section class="provider-category-section">
        <div class="provider-category-head">
          <div>
            <h3>Custom Providers (OpenAI &amp; Anthropic Compatible)</h3>
            <p class="card-subtitle">Create custom AI endpoints, local model servers, or vLLM clusters. Publish client access through Model Aliases.</p>
          </div>
          <div class="ui-row">
            <button class="solid-button" id="btn-add-openai-node" type="button">+ Add OpenAI Compatible</button>
            <button class="secondary-button" id="btn-add-anthropic-node" type="button">+ Add Anthropic Compatible</button>
          </div>
        </div>

        ${allCustomNodes.length === 0 ? `
          <div class="card generic-empty">
            <span class="material-symbols-outlined empty-symbol large">extension</span>
            <p>No custom compatible nodes created yet.</p>
            <p class="ui-mono-muted">Add an OpenAI or Anthropic compatible endpoint above, then publish client access through a Model Alias.</p>
          </div>
        ` : `
          <div class="category-card-grid">
            ${allCustomNodes.map((node, idx) => {
              const isAnthropic = node.type === 'anthropic-compatible';
              const prefix = node.prefix || node.name || 'custom';
              const stats = providerStats[node.id] || getProviderStats(node.id, conns);
              const hasConns = stats.total > 0;
              return `
                <div class="provider-cat-card usage-row-enter" style="--row-i:${Math.min(idx, 24)}" data-open-provider="${escapeHtml(node.id)}">
                  <div class="provider-cat-main">
                    <div class="provider-brand-icon-wrapper" style="background:${isAnthropic ? 'var(--amber-dim)' : 'var(--emerald-dim)'}; border-color:${isAnthropic ? 'var(--amber)' : 'var(--emerald)'};">
                      <span style="font-size:12px; font-weight:700; font-family:var(--mono); color:${isAnthropic ? 'var(--amber-text)' : 'var(--emerald)'};">${isAnthropic ? 'AC' : 'OC'}</span>
                    </div>
                    <div class="provider-cat-info">
                      <strong>${escapeHtml(node.name || (isAnthropic ? 'Anthropic Compatible' : 'OpenAI Compatible'))}</strong>
                      <p class="ui-mono-muted">${escapeHtml(node.baseUrl || '')}</p>
                    </div>
                  </div>
                  <div class="provider-cat-meta">
                    <span class="provider-cat-badge ${hasConns ? 'has-conns' : 'no-conns'}">
                      ${hasConns ? `${stats.active}/${stats.total} Keys` : 'No API Key Added'}
                    </span>
                    <span class="table-badge active">
                      ${escapeHtml(prefix)}/
                    </span>
                  </div>
                </div>
              `;
            }).join('')}
          </div>
        `}
      </section>
    `;
  }

  return `
    <div class="providers-view-container paginated-surface">
      <!-- 1. Custom Compatible Endpoints (Node Types) -->
      ${renderCustomNodesSection()}

      <!-- 2. OAuth & Device Flow Providers -->
      ${renderCategoryGrid(oauthItems, 'OAuth & Device Flow Providers')}

      <!-- 3. Free & Local Providers -->
      ${renderCategoryGrid(freeItems, 'Free & Local Providers')}
      <!-- 4. Standard API Key Providers -->
      ${renderCategoryGrid(apiKeyItems, 'API Key Providers')}
      <div class="aliases-pagination-bar">
        <span>Provider connections page <strong>${Number(payload.page || providerCurrentPage)}</strong> / <strong>${Math.max(1, Number(payload.totalPages || 1))}</strong> · ${Number(payload.total || 0)} total</span>
        <div class="aliases-pagination-controls">
          <button type="button" class="alias-page-btn" data-provider-page="${Math.max(1, Number(payload.page || providerCurrentPage) - 1)}" ${Number(payload.page || providerCurrentPage) <= 1 ? 'disabled' : ''}>&larr; Prev</button>
          <button type="button" class="alias-page-btn" data-provider-page="${Number(payload.page || providerCurrentPage) + 1}" ${Number(payload.page || providerCurrentPage) >= Number(payload.totalPages || 1) ? 'disabled' : ''}>Next &rarr;</button>
        </div>
      </div>
    </div>
  `;
}

// ─────────────────────────────────────────────────────────────
// 2. PROVIDER DETAIL VIEW (#provider/<id>)
// ─────────────────────────────────────────────────────────────
// Filters, selection, and test results survive the re-render that follows every mutation.
function getProviderDetailState(provId) {
  if (!providerDetailStates.has(provId)) {
    providerDetailStates.set(provId, {
      connQuery: '', connStatus: 'all', connSelected: noAccounts(), health: new Map(),
      modelQuery: '', modelFilter: 'all', modelSelected: new Set(), tests: new Map(),
      addModelOpen: false
    });
  }
  return providerDetailStates.get(provId);
}

const ACCOUNT_PAGE_SIZE = 100;

// One page of accounts, already filtered and in routing order. The server sends
// only what a row shows, so providers with 100,000 accounts open as fast as small ones.
function fetchAccountPage(provId, state, offset = 0, extra = {}) {
  const query = new URLSearchParams({ limit: ACCOUNT_PAGE_SIZE, offset, ...extra });
  if (state.connQuery.trim()) query.set('q', state.connQuery.trim());
  if (state.connStatus !== 'all') query.set('status', state.connStatus);
  return request(`/api/providers/${encodeURIComponent(provId)}/connections?${query}`);
}

// Accounts are picked one by one, or as "all that match the search" minus a few.
// The second form never needs the full list of IDs in the browser.
const noAccounts = () => ({ all: false, ids: new Set() });
const accountSelected = (selection, id) => selection.all !== selection.ids.has(id);
const selectionCount = (selection, matched) => (selection.all ? Math.max(0, matched - selection.ids.size) : selection.ids.size);
function selectionBody(selection, state) {
  if (selection.everything) return { all: true };
  return selection.all
    ? { all: true, q: state.connQuery.trim(), status: state.connStatus === 'all' ? '' : state.connStatus, exclude: [...selection.ids] }
    : { ids: [...selection.ids] };
}

// Shows a list of any length but keeps only the visible rows in the page. Pages
// are requested when they scroll into view. Every row must be --row-h high.
function createPagedList({ el, renderRow, fetchPage, onPage }) {
  const overscan = 8;
  const maxPages = 30;
  let pages = new Map();
  let pending = new Set();
  let total = 0;
  let version = 0;
  let timer = 0;
  let frame = 0;
  el.innerHTML = '<div class="paged-list-size"><div class="paged-list-rows" role="list"></div></div>';
  const size = el.firstElementChild;
  const rows = size.firstElementChild;
  const rowHeight = () => parseFloat(getComputedStyle(el).getPropertyValue('--row-h')) || 38;
  const range = () => {
    const h = rowHeight();
    const first = Math.max(0, Math.floor(el.scrollTop / h) - overscan);
    return { h, first, last: Math.min(total, Math.ceil((el.scrollTop + el.clientHeight) / h) + overscan) };
  };
  const itemAt = (index) => pages.get(Math.floor(index / ACCOUNT_PAGE_SIZE))?.[index % ACCOUNT_PAGE_SIZE];

  const render = () => {
    // The height comes first: the list grows with it, and range() measures the list.
    size.style.height = total ? `${total * rowHeight()}px` : '';
    const { h, first, last } = range();
    if (!total) {
      rows.style.transform = '';
      rows.innerHTML = '<p class="dense-empty">No accounts match this filter.</p>';
      return;
    }
    const focusedId = rows.contains(document.activeElement) ? document.activeElement.id : '';
    let html = '';
    for (let i = first; i < last; i += 1) {
      const item = itemAt(i);
      html += item ? renderRow(item, i, total) : '<div class="dense-row is-loading" role="listitem" aria-label="Loading"><span></span></div>';
    }
    rows.style.transform = `translateY(${first * h}px)`;
    rows.innerHTML = html;
    if (focusedId) document.getElementById(focusedId)?.focus({ preventScroll: true });
  };

  const load = async (index) => {
    if (pages.has(index) || pending.has(index)) return;
    const startedAt = version;
    pending.add(index);
    try {
      const payload = await fetchPage(index * ACCOUNT_PAGE_SIZE);
      if (startedAt !== version || !el.isConnected) return;
      store(index, payload);
      render();
    } catch (err) {
      if (startedAt === version) showToast(`Could not load accounts: ${err.message}`, 'error');
    } finally {
      if (startedAt === version) pending.delete(index);
    }
  };
  const store = (index, payload) => {
    pages.delete(index);
    pages.set(index, payload.items || []);
    // Oldest pages go first, so a long scroll does not grow memory without limit.
    while (pages.size > maxPages) pages.delete(pages.keys().next().value);
    total = payload.matched || 0;
    onPage(payload);
  };
  const loadVisible = () => {
    const { first, last } = range();
    if (last <= first) return;
    for (let page = Math.floor(first / ACCOUNT_PAGE_SIZE); page <= Math.floor((last - 1) / ACCOUNT_PAGE_SIZE); page += 1) load(page);
  };
  el.onscroll = () => {
    if (!frame) frame = requestAnimationFrame(() => { frame = 0; render(); });
    // Pages that only fly past while the scrollbar is dragged are not requested.
    clearTimeout(timer);
    timer = setTimeout(loadVisible, 90);
  };
  new ResizeObserver(() => { if (pages.size) { render(); loadVisible(); } }).observe(el);
  return {
    render,
    items: () => [...pages.values()].flat(),
    show(payload) { store(0, payload); render(); loadVisible(); },
    // Reads the visible part again. Rows stay on screen until the new ones arrive.
    async reload({ toTop = false } = {}) {
      version += 1;
      const startedAt = version;
      pending = new Set();
      if (toTop) el.scrollTop = 0;
      const page = Math.floor(range().first / ACCOUNT_PAGE_SIZE);
      let payload = await fetchPage(page * ACCOUNT_PAGE_SIZE);
      if (startedAt !== version || !el.isConnected) return;
      pages = new Map();
      store(page, payload);
      if (page && !payload.items?.length && total) {
        payload = await fetchPage(0);
        if (startedAt !== version || !el.isConnected) return;
        store(0, payload);
      }
      render();
      loadVisible();
    }
  };
}

const postJSON = (path, body) => request(path, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body)
});

// Sends a list to a bulk endpoint, split only where the endpoint has a limit.
async function postInChunks(items, path, toBody, size = 1000) {
  const responses = [];
  for (let i = 0; i < items.length; i += size) {
    responses.push(await postJSON(path, toBody(items.slice(i, i + size))));
  }
  return responses;
}

// Keeps the end of long IDs visible, since that is usually the part that differs.
function middleTruncate(text, tailLength = 10) {
  const value = String(text ?? '');
  const splitAt = value.length > tailLength * 2 ? value.length - tailLength : value.length;
  return `<span class="mid-trunc" title="${escapeHtml(value)}"><span>${escapeHtml(value.slice(0, splitAt))}</span><span>${escapeHtml(value.slice(splitAt))}</span></span>`;
}

function proxyPoolLabel(pool) {
  return `${pool.name || pool.proxyUrl || pool.id} (${(pool.type || 'http').toUpperCase()})`;
}

// 1048576 and 1000000 both read as 1M, 131072 as 131K.
function formatContextSize(tokens) {
  const n = Number(tokens) || 0;
  if (n >= 1e6) return `${Math.floor(n / 1e5) / 10}M`;
  if (n >= 1e3) return `${Math.floor(n / 1e3)}K`;
  return n ? String(n) : '';
}

// Accepts "128000", "128K", and "1M".
function parseContextSize(text) {
  const match = /^([\d.,]+)\s*([km]?)$/i.exec(String(text).trim());
  if (!match) return NaN;
  const unit = match[2].toLowerCase();
  const number = Number(unit ? match[1].replace(',', '.') : match[1].replace(/[.,]/g, ''));
  return Math.round(number * (unit === 'm' ? 1e6 : unit === 'k' ? 1e3 : 1));
}

function contextSizeMarkup(limit, unit = ' ctx') {
  if (!limit?.context) return `<small class="ctx-size is-unknown" title="Context size unknown. Clients use their own default.">${unit ? 'ctx ?' : 'Unknown'}</small>`;
  const source = {
    manual: 'set by you',
    provider: 'reported by the provider',
    catalog: `found in the public model catalog as ${limit.match}`,
    combo: `smallest model in this combo: ${limit.match}`
  }[limit.source] || 'built-in value';
  return `<small class="ctx-size" title="${escapeHtml(`Context: ${limit.context.toLocaleString('en-US')} tokens, ${source}`)}">${formatContextSize(limit.context)}${unit}</small>`;
}

function openContextSizeModal(provId, model, limit, onSaved) {
  const backdrop = document.createElement('div');
  backdrop.className = 'modal-backdrop';
  backdrop.innerHTML = `
    <form class="cyber-modal-card" role="dialog" aria-modal="true" aria-label="Context size">
      <div class="cyber-modal-head">
        <div><span class="kicker">${escapeHtml(model)}</span><h3>Context size</h3></div>
        <button type="button" class="alias-modal-close" data-close aria-label="Close">&times;</button>
      </div>
      <div class="cyber-modal-body">
        <label class="ctx-size-field">
          <span>Tokens</span>
          <input type="text" id="ctx-size-input" autocomplete="off" placeholder="128K or 1M" value="${limit?.context || ''}" />
        </label>
        <p>Clients read this from the model list. Leave it empty to detect it automatically.</p>
        <p class="ui-text-danger" id="ctx-size-error" role="alert" hidden></p>
      </div>
      <div class="cyber-modal-actions">
        <button type="button" class="cancel-button" data-close>Cancel</button>
        <button type="submit" class="solid-button">Save</button>
      </div>
    </form>`;
  document.body.appendChild(backdrop);
  const onEsc = (event) => { if (event.key === 'Escape') close(); };
  const close = () => { document.removeEventListener('keydown', onEsc); backdrop.remove(); };
  document.addEventListener('keydown', onEsc);
  backdrop.onclick = (event) => { if (event.target === backdrop || event.target.closest('[data-close]')) close(); };
  const input = backdrop.querySelector('#ctx-size-input');
  const error = backdrop.querySelector('#ctx-size-error');
  input.select();
  backdrop.querySelector('form').onsubmit = async (event) => {
    event.preventDefault();
    const context = input.value.trim() ? parseContextSize(input.value) : 0;
    error.hidden = true;
    if (!Number.isInteger(context) || context < 0 || context > 1e8 || (input.value.trim() && !context)) {
      error.textContent = 'Enter a number of tokens, such as 128000, 128K, or 1M.';
      error.hidden = false;
      return;
    }
    const button = backdrop.querySelector('[type="submit"]');
    button.disabled = true;
    try {
      const result = await postJSON(`/api/providers/${encodeURIComponent(provId)}/models/context`, { model, context });
      close();
      onSaved(result.limit);
      showToast(context ? `Context size saved: ${formatContextSize(context)}` : 'Context size is detected automatically', 'success');
    } catch (err) {
      error.textContent = `Could not save: ${err.message}`;
      error.hidden = false;
      button.disabled = false;
    }
  };
}

function filterProviderModels(rows, state) {
  const query = state.modelQuery.trim().toLowerCase();
  return rows.filter((row) => {
    if (state.modelFilter === 'published' && !row.published) return false;
    if (state.modelFilter === 'unpublished' && row.published) return false;
    return !query || [row.model, ...row.aliases.map((a) => a.alias), row.limit?.context ? `${formatContextSize(row.limit.context)} ctx` : ''].some((v) => v.toLowerCase().includes(query));
  });
}

function shortDuration(ms) {
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ${Math.floor(seconds % 3600 / 60)}m`;
  return `${Math.floor(seconds / 86400)}d`;
}

// What the router learned from real requests, unlike a health check run by hand.
function accountStatus(conn, now = Date.now()) {
  const models = conn.restModels || [];
  if (conn.status === 'resting' && Date.parse(conn.restUntil) > now) {
    return { tone: 'warn', label: `Resting ${shortDuration(Date.parse(conn.restUntil) - now)}`, title: `Gets no requests for ${models.join(', ')} until the cooldown ends` };
  }
  if (conn.status === 'trial' || conn.status === 'resting') {
    return { tone: '', label: 'On trial', title: 'Takes one request at a time until one succeeds' };
  }
  if (conn.status === 'healthy') {
    return { tone: '', label: `Worked ${shortDuration(now - Date.parse(conn.lastSuccess))} ago`, title: `Last success: ${new Date(conn.lastSuccess).toLocaleString()}` };
  }
  return { tone: '', label: 'New', title: 'No request yet since the router started' };
}

function routePausesMarkup(pauses, now = Date.now()) {
  return pauses.map((pause) => {
    const left = Date.parse(pause.until) - now;
    const reason = pause.cause === 'limit' ? 'Every account is at its limit.' : 'The provider is not responding.';
    const next = left > 0 ? `Next try in ${shortDuration(left)}.` : 'The next request checks it.';
    return `
      <div class="route-pause">
        <div><strong>${escapeHtml(pause.model)} is paused</strong><p>${reason} ${next}</p></div>
        <button type="button" class="secondary-button" data-retry-pause="${escapeHtml(pause.model)}">Try now</button>
      </div>`;
  }).join('');
}

function connectionRowMarkup(conn, index, total, state, proxyPools) {
  const active = conn.isActive;
  const pool = conn.proxyPoolId ? (proxyPools.find((p) => p.id === conn.proxyPoolId) || { id: conn.proxyPoolId }) : null;
  const health = state.health.get(conn.id);
  const healthText = health ? `${health.label}${health.message ? `: ${health.message}` : ''}` : '';
  const status = active ? accountStatus(conn) : null;
  const filtered = state.connQuery.trim() || state.connStatus !== 'all';
  const position = filtered ? (conn.priority ?? '-') : index + 1;
  return `
    <div class="dense-row detail-conn-row ${active ? '' : 'is-off'}" role="listitem" aria-posinset="${index + 1}" aria-setsize="${total}">
      <input type="checkbox" class="zy-check" id="conn-check-${escapeHtml(conn.id)}" data-select-conn="${escapeHtml(conn.id)}" aria-label="Select ${escapeHtml(conn.name)}" ${accountSelected(state.connSelected, conn.id) ? 'checked' : ''} />
      <span class="dense-index" title="Priority order">${position}</span>
      <div class="dense-main">
        <strong>${middleTruncate(conn.name, 12)}</strong>
        ${health ? `<small class="conn-health ${health.tone}" title="${escapeHtml(healthText)}">${escapeHtml(healthText)}</small>` : `<small>${escapeHtml(conn.hint)}</small>`}
        ${status ? `<small class="conn-status ${status.tone}" title="${escapeHtml(status.title)}">${escapeHtml(status.label)}</small>` : ''}
        ${pool ? `<small class="dense-proxy" title="Account proxy: ${escapeHtml(proxyPoolLabel(pool))}">via ${escapeHtml(pool.name || pool.id)}</small>` : ''}
      </div>
      <button type="button" class="dense-switch" role="switch" id="conn-toggle-${escapeHtml(conn.id)}" aria-checked="${active}" data-toggle-conn="${escapeHtml(conn.id)}" aria-label="${escapeHtml(conn.name)} enabled" title="${active ? 'Enabled. Click to disable.' : 'Disabled. Click to enable.'}"></button>
      <button type="button" class="dense-menu-btn" id="conn-menu-${escapeHtml(conn.id)}" data-conn-menu="${escapeHtml(conn.id)}" aria-haspopup="menu" aria-label="Actions for ${escapeHtml(conn.name)}">⋯</button>
    </div>`;
}

function modelRowMarkup(row, state) {
  const [first, ...others] = row.aliases;
  const testKey = first?.active ? `alias:${first.alias}` : `model:${row.model}`;
  const test = state.tests.get(testKey);
  const testAttr = first?.active
    ? `data-test-alias="${escapeHtml(first.alias)}"`
    : `data-test-model="${escapeHtml(row.model)}"`;
  return `
    <div class="dense-row" role="listitem">
      <input type="checkbox" class="zy-check" data-select-model="${escapeHtml(row.model)}" aria-label="Select ${escapeHtml(row.model)}" ${state.modelSelected.has(row.model) ? 'checked' : ''} />
      <div class="dense-main">
        <code>${middleTruncate(row.model, 14)}</code>
        ${row.source !== 'upstream' ? `<small>${row.source === 'custom' ? 'added manually' : escapeHtml(row.source)}</small>` : ''}
        ${first ? `<span class="dense-alias ${first.active ? '' : 'is-off'}" title="Public alias${row.aliases.length > 1 ? 'es' : ''}: ${escapeHtml(row.aliases.map((a) => a.alias).join(', '))}"><span aria-hidden="true">→</span> ${middleTruncate(first.alias, 12)}${others.length ? ` +${others.length}` : ''}${first.active ? '' : ' (off)'}</span>` : ''}
      </div>
      ${contextSizeMarkup(row.limit)}
      <div class="dense-actions">
        <button type="button" class="dense-btn ${test?.tone || ''}" ${testAttr} data-test-key="${escapeHtml(testKey)}" title="${escapeHtml(test?.title || (first?.active ? `Send a live request through ${first.alias}` : 'Send a live request to this upstream model'))}">${escapeHtml(test?.label || 'Test')}</button>
        ${row.aliases.length === 0 ? `<button type="button" class="dense-btn" data-quick-alias="${escapeHtml(row.model)}" title="Publish as a public model alias">Publish</button>` : ''}
        <button type="button" class="dense-menu-btn" data-model-menu="${escapeHtml(row.model)}" aria-haspopup="menu" aria-label="Actions for ${escapeHtml(row.model)}">⋯</button>
      </div>
    </div>`;
}

function openRowMenu(trigger, items) {
  const wasOpen = trigger.getAttribute('aria-expanded') === 'true';
  document.querySelector('.row-menu')?.dispatchEvent(new Event('row-menu-close'));
  if (wasOpen) return;

  const anchor = trigger.getBoundingClientRect();
  const menu = document.createElement('div');
  menu.className = 'row-menu';
  menu.setAttribute('role', 'menu');
  const close = (restoreFocus = false) => {
    menu.remove();
    trigger.setAttribute('aria-expanded', 'false');
    document.removeEventListener('pointerdown', onOutside, true);
    window.removeEventListener('scroll', onViewportChange, true);
    window.removeEventListener('resize', onViewportChange);
    window.removeEventListener('hashchange', onViewportChange);
    if (restoreFocus) trigger.focus({ preventScroll: true });
  };
  const onOutside = (event) => {
    if (!menu.contains(event.target) && !trigger.contains(event.target)) close();
  };
  const onViewportChange = (event) => {
    // Late scroll events can arrive right after opening; only close once the trigger has moved.
    const moved = !trigger.isConnected || Math.abs(trigger.getBoundingClientRect().top - anchor.top) > 1;
    if (event.type !== 'scroll' || moved) close();
  };
  items.filter(Boolean).forEach((item) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.setAttribute('role', 'menuitem');
    button.textContent = item.label;
    button.disabled = Boolean(item.disabled);
    if (item.danger) button.className = 'danger';
    button.onclick = () => { close(true); item.run(); };
    menu.appendChild(button);
  });
  menu.addEventListener('row-menu-close', () => close());
  menu.addEventListener('keydown', (event) => {
    const options = Array.from(menu.querySelectorAll('button:not(:disabled)'));
    const current = options.indexOf(document.activeElement);
    if (event.key === 'Escape' || event.key === 'Tab') {
      event.preventDefault();
      event.stopPropagation();
      close(true);
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      options[(current + (event.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length]?.focus();
    }
  });
  document.body.appendChild(menu);
  const top = anchor.bottom + 4 + menu.offsetHeight > window.innerHeight - 8 ? anchor.top - 4 - menu.offsetHeight : anchor.bottom + 4;
  menu.style.top = `${Math.max(8, top)}px`;
  menu.style.left = `${Math.max(8, anchor.right - menu.offsetWidth)}px`;
  trigger.setAttribute('aria-expanded', 'true');
  menu.querySelector('button:not(:disabled)')?.focus({ preventScroll: true });
  document.addEventListener('pointerdown', onOutside, true);
  window.addEventListener('scroll', onViewportChange, true);
  window.addEventListener('resize', onViewportChange);
  window.addEventListener('hashchange', onViewportChange);
}

const accountCountText = ({ active, total }) => `${active.toLocaleString('en-US')} of ${total.toLocaleString('en-US')} enabled`;

// Real errors from this provider, so a rule can be made from the exact text.
function recentErrorsMarkup(errors) {
  const actions = { none: 'Diteruskan ke client', cooldown: 'Cooldown', backoff: 'Exp Backoff', disable: 'Disable Key', delete: 'Auto-Delete Key', ignore: 'Ignore & Skip' };
  return `
    <section class="recent-errors" aria-label="Error 7 hari terakhir">
      <strong>Error 7 hari terakhir</strong>
      ${errors.length === 0 ? '<small>Belum ada error yang tercatat.</small>' : errors.map((e, idx) => `
        <div class="recent-error">
          <code>${Number(e.status)}</code>
          <div>
            <span>${escapeHtml(e.text || '(tanpa pesan)')}</span>
            <small>${Number(e.count)}x di ${Number(e.accounts)} akun &middot; Sekarang: ${escapeHtml(actions[e.action] || e.action)}</small>
            ${e.recovered ? `<small class="${e.action === 'delete' ? 'ui-text-danger' : ''}">${Number(e.recovered)} dari ${Number(e.accounts)} akun berhasil lagi setelah error ini, jadi key-nya belum mati.</small>` : ''}
          </div>
          <button type="button" class="secondary-button" data-rule-from-error="${idx}">Buat rule</button>
        </div>`).join('')}
    </section>`;
}

async function renderProviderDetail(provId, options = {}) {
  let restoreScroll = null;
  if (options.keepContent) {
    restoreScroll = captureScrollAnchor(options.anchorEl || (options.anchorSelector ? document.querySelector(options.anchorSelector) : null));
    content.querySelector('.paginated-surface')?.classList.add('is-loading');
  } else {
    content.innerHTML = '<div class="card generic-empty"><span class="loading-line"></span><p>Loading provider node details...</p></div>';
  }
  
  try {
    const [accounts, poolPayload, settingsPayload, customPayload, prefixPayload, nodesPayload, aliasPayload, cachedInvPayload] = await Promise.all([
      fetchAccountPage(provId, getProviderDetailState(provId), 0, { models: 1 }),
      // Fail visibly: defaults here would look like lost routing and proxy settings.
      request('/api/proxy-pools'),
      request('/api/settings'),
      request('/api/custom-models').catch(() => ({ customModels: [] })),
      request('/api/provider-prefixes').catch(() => ({ prefixes: {} })),
      fetchProviderNodes().catch(() => ({ nodes: [] })),
      request('/api/model-aliases').catch(() => ({ aliases: {}, records: [] })),
      request(`/api/providers/${encodeURIComponent(provId)}/models?cached=1`).catch(() => ({ models: [], inventory: {} }))
    ]);

    const proxyPools = poolPayload.proxyPools || [];
    const customNodes = nodesPayload.nodes || [];
    const matchedNode = customNodes.find((n) => n.id === provId);

    let meta = KNOWN_PROVIDER_CATALOG.find((p) => p.id === provId);
    if (!meta && matchedNode) {
      const isAnthropic = matchedNode.type === 'anthropic-compatible';
      meta = {
        id: matchedNode.id,
        name: matchedNode.name || (isAnthropic ? 'Anthropic Compatible' : 'OpenAI Compatible'),
        desc: matchedNode.baseUrl || 'Custom Runtime Endpoint',
        icon: isAnthropic ? '🎭' : '🔌',
        category: 'custom',
        authType: 'apikey',
        alias: matchedNode.prefix || 'custom',
        defaultModels: []
      };
    }
    if (!meta) {
      if (BUILTIN_PROVIDER_CATALOG.some((provider) => provider.id === provId)) {
        content.innerHTML = '<div class="card generic-empty"><p>This built-in provider is disabled.</p><a href="#providers">Back to providers</a></div>';
        return;
      }
      meta = { id: provId, name: provId.toUpperCase(), desc: 'Custom Provider', icon: '🔌', defaultModels: [] };
    }

    breadcrumb.textContent = `Providers / ${providerName(provId)}`;
    const isFreeProvider = meta.category === 'free' || meta.authType === 'free' || meta.authType === 'noauth';
    const activePrefix = (prefixPayload.prefixes || {})[provId] || matchedNode?.prefix || meta.alias || provId;
    const providerStrategy = (settingsPayload.providerStrategies || {})[provId] || {};
    let freeBoundPoolId = providerStrategy.proxyPoolId || '__none__';
    if (freeBoundPoolId === '__none__' && accounts.items[0]?.proxyPoolId) freeBoundPoolId = accounts.items[0].proxyPoolId;

    // Extract unique clean models for this provider (preserve internal slashes for sub-path models like f/mimo-v2.5-free)
    const modelSet = new Set();
    const customModelIdsSet = new Set();
    const modelSourceMap = new Map();

    const persistedModels = Array.isArray(cachedInvPayload?.models) ? cachedInvPayload.models : [];
    if (persistedModels.length > 0 || cachedInvPayload?.inventory?.liveFetchSucceeded) {
      const cleanPersisted = persistedModels
        .filter((m) => typeof m !== 'object' || m.source === 'upstream')
        .map((m) => (typeof m === 'string' ? m : (m.id || m.name || '')))
        .filter(Boolean);
      providerFetchedModelsCache.set(provId.toLowerCase(), cleanPersisted);
      providerFetchedInventoryMetaCache.set(provId.toLowerCase(), cachedInvPayload.inventory || {});
    }

    // Live or persisted upstream models
    const cachedLiveModels = providerFetchedModelsCache.get(provId.toLowerCase()) || [];
    const inventoryMeta = providerFetchedInventoryMetaCache.get(provId.toLowerCase()) || {};
    const useLiveInventoryOnly = Boolean(inventoryMeta.liveFetchSucceeded);

    if (!useLiveInventoryOnly) {
      (meta.defaultModels || []).forEach((m) => {
        let rawId = String(m).trim();
        if (rawId.startsWith(`${activePrefix}/`)) rawId = rawId.slice(activePrefix.length + 1);
        if (rawId) {
          modelSet.add(rawId);
          if (!modelSourceMap.has(rawId)) modelSourceMap.set(rawId, 'catalog');
        }
      });
    }

    const withoutPrefix = (id) => {
      const rawId = String(id).trim();
      return rawId.startsWith(`${activePrefix}/`) ? rawId.slice(activePrefix.length + 1) : rawId;
    };
    accounts.defaultModels.map(withoutPrefix).filter(Boolean).forEach((rawId) => {
      modelSet.add(rawId);
      if (!modelSourceMap.has(rawId)) modelSourceMap.set(rawId, 'custom');
    });
    accounts.customModels.map(withoutPrefix).filter(Boolean).forEach((rawId) => {
      modelSet.add(rawId);
      customModelIdsSet.add(rawId);
      modelSourceMap.set(rawId, 'custom');
    });

    const modelLimitMap = new Map((cachedInvPayload?.models || []).filter((m) => m?.limit).map((m) => [m.id, m.limit]));
    cachedLiveModels.forEach((m) => {
      let rawId = String(m).trim();
      if (rawId.startsWith(`${activePrefix}/`)) rawId = rawId.slice(activePrefix.length + 1);
      if (rawId) {
        modelSet.add(rawId);
        modelSourceMap.set(rawId, 'upstream');
      }
    });

    const provAliases = new Set([
      provId.toLowerCase(),
      (meta.alias || '').toLowerCase(),
      (activePrefix || '').toLowerCase(),
      (meta.id || '').toLowerCase()
    ]);
    if (matchedNode?.prefix) provAliases.add(matchedNode.prefix.toLowerCase());
    if (provId.toLowerCase() === 'antigravity') provAliases.add('ag');
    if (provId.toLowerCase() === 'codex') provAliases.add('cx');
    if (provId.toLowerCase() === 'github' || provId.toLowerCase() === 'copilot') {
      provAliases.add('github');
      provAliases.add('copilot');
      provAliases.add('gh');
    }
    if (provId.toLowerCase() === 'qoder') provAliases.add('qd');
    if (provId.toLowerCase() === 'grok-cli') provAliases.add('gcli');
    if (provId.toLowerCase() === 'opencode') { provAliases.add('opencode-go'); }

    // Custom models registered in DB
    (customPayload.customModels || []).forEach((cm) => {
      const p = (cm.providerAlias || cm.provider || '').toLowerCase();
      if (provAliases.has(p)) {
        let rawId = String(cm.id).trim();
        if (rawId.startsWith(`${activePrefix}/`)) rawId = rawId.slice(activePrefix.length + 1);
        if (rawId) {
          modelSet.add(rawId);
          customModelIdsSet.add(rawId);
        }
      }
    });

    const aliasesByModel = new Map();
    (Array.isArray(aliasPayload.records) ? aliasPayload.records : []).forEach((record) => {
      if (!record?.alias || !record.upstreamModel || !provAliases.has(String(record.provider || '').toLowerCase())) return;
      const list = aliasesByModel.get(record.upstreamModel) || [];
      list.push({ alias: record.alias, active: record.isActive !== 0 });
      aliasesByModel.set(record.upstreamModel, list);
    });
    // Aliases can point at models the last fetch no longer returned; those rows must stay visible.
    const modelRows = Array.from(new Set([...modelSet, ...aliasesByModel.keys()])).sort().map((model) => {
      const aliases = (aliasesByModel.get(model) || []).sort((a, b) => Number(b.active) - Number(a.active));
      return {
        model,
        aliases,
        published: aliases.some((a) => a.active),
        limit: modelLimitMap.get(model) || aliasPayload.limits?.[aliases.find((a) => a.active)?.alias] || null,
        inInventory: modelSet.has(model),
        source: !modelSet.has(model) ? 'not in inventory' : (customModelIdsSet.has(model) ? 'custom' : (modelSourceMap.get(model) || 'catalog'))
      };
    });
    const publishedCount = modelRows.filter((row) => row.published).length;
    const state = getProviderDetailState(provId);
    const modelIds = new Set(modelRows.map((row) => row.model));
    state.modelSelected.forEach((id) => { if (!modelIds.has(id)) state.modelSelected.delete(id); });
    const activePools = proxyPools.filter(isItemActive);
    const providerProxyMode = providerStrategy.rotateStrategy && providerStrategy.rotateStrategy !== 'none'
      ? providerStrategy.rotateStrategy
      : (providerStrategy.proxyPoolId ? 'fixed' : 'direct');
    const listScroll = options.keepContent
      ? ['#prov-conn-list', '#prov-model-list'].map((selector) => [selector, content.querySelector(selector)?.scrollTop || 0])
      : [];
    content.innerHTML = `
      <div class="provider-detail-container">
        <div class="provider-detail-header card">
          <div class="detail-head-left">
            ${renderProviderIcon(meta.id, meta.icon)}
            <div>
              <span class="kicker">${escapeHtml(sentenceCase(meta.category || 'node'))} provider</span>
              <h2>${escapeHtml(meta.name)}</h2>
              <p class="card-subtitle">${escapeHtml(meta.desc)}</p>
              <div class="ui-row" style="margin-top:6px;">
                <span class="kicker">Public Model Access:</span>
                <span class="table-badge active">Aliases only</span>
                <span class="ui-mono-muted">Provider prefixes are never client-callable.</span>
              </div>
            </div>
          </div>
          <div class="top-actions ui-row">
            ${matchedNode ? `
              <button class="danger-button" id="btn-delete-provider-node" type="button" title="Delete this custom provider node and all its accounts">
                Delete Node
              </button>
            ` : ''}
            <button class="secondary-button" id="btn-provider-error-rules" type="button">Error Rules</button>
            ${!isFreeProvider && accounts.total > 0 ? `<button class="secondary-button" id="btn-batch-health-check" type="button">Batch Health Check</button>` : ''}
            <button class="secondary-button" data-reset-health="${escapeHtml(provId)}">Reset Health</button>
            ${!isFreeProvider ? `<button class="solid-button" data-add-account="${escapeHtml(provId)}"><span>+</span> Add Account</button>` : ''}
          </div>
        </div>

        <div id="route-pauses" aria-live="polite">${routePausesMarkup(accounts.pauses || [])}</div>

        <div class="detail-grid-layout">
          <!-- 1. Connections / Free Proxy Router Card -->
          ${isFreeProvider ? `
            <div class="detail-panel card paginated-surface">
              <div class="detail-panel-head">
                <div>
                  <h3>Outbound Proxy &amp; Relay Routing</h3>
                  <span class="table-badge active">Free &bull; no API key required</span>
                </div>
              </div>

              <div class="ui-stack">
                <p class="card-subtitle">
                  <strong>${escapeHtml(meta.name)}</strong> operates without personal API keys. Route requests through a proxy pool or enable smart rotation to avoid IP rate limits.
                </p>

                <div class="builder-section">
                  <label class="setting-field">
                    Proxy Pool Selection (Single / Fixed)
                    <select id="free-node-proxy-select" ${(providerStrategy.rotateStrategy || 'none') !== 'none' ? 'disabled' : ''}>
                      <option value="__none__" ${freeBoundPoolId === '__none__' ? 'selected' : ''}>Direct (No Proxy)</option>
                      ${proxyPools.map((p) => {
                        const displayName = p.name || p.proxyUrl || p.id;
                        const pType = (p.type || 'http').toUpperCase();
                        return `<option value="${escapeHtml(p.id)}" ${p.id === freeBoundPoolId ? 'selected' : ''}>${escapeHtml(displayName)} (${pType})</option>`;
                      }).join('')}
                    </select>
                  </label>

                  <label class="setting-field">
                    Rotation Strategy (Anti-Rate Limit)
                    <select id="free-node-rotate-select">
                      <option value="none" ${(providerStrategy.rotateStrategy || 'none') === 'none' ? 'selected' : ''}>None (Use single proxy pool selected above)</option>
                      <option value="round-robin" ${providerStrategy.rotateStrategy === 'round-robin' ? 'selected' : ''} ${proxyPools.filter(isItemActive).length < 2 ? 'disabled' : ''}>Round-Robin (Rotate across all active pools)${proxyPools.filter(isItemActive).length < 2 ? ' (Need 2+ active pools)' : ''}</option>
                      <option value="random" ${providerStrategy.rotateStrategy === 'random' ? 'selected' : ''} ${proxyPools.filter(isItemActive).length < 2 ? 'disabled' : ''}>Random (Pick random pool per request)${proxyPools.filter(isItemActive).length < 2 ? ' (Need 2+ active pools)' : ''}</option>
                    </select>
                  </label>

                  <div id="free-proxy-explanation-note" class="prov-steps-guide">
                    ${(providerStrategy.rotateStrategy || 'none') === 'none' 
                      ? (freeBoundPoolId === '__none__' 
                          ? 'Requests connect directly from your machine IP.' 
                          : 'Requests route through the single fixed proxy pool selected above.')
                      : `Dynamic rotation is ACTIVE: Requests cycle across all active proxy pools. The single pool selector above is bypassed.`}
                  </div>

                  <div class="ui-row-between">
                    <button class="solid-button" id="btn-save-free-proxy" type="button">
                      Save Proxy Settings
                    </button>
                    <span id="free-proxy-save-status" class="ui-mono-muted ui-text-success"></span>
                  </div>
                </div>
              </div>
            </div>
          ` : `
            <div class="detail-panel card paginated-surface" id="prov-accounts-panel">
              <div class="detail-panel-head">
                <div>
                  <h3>Connected accounts</h3>
                  <span class="kicker" id="conn-count">${accountCountText(accounts)}</span>
                </div>
              </div>

              <section class="routing-settings" id="prov-routing-settings" aria-label="Routing and proxy">
                <div class="routing-settings-body">
                  <div class="routing-field">
                    <span>Provider proxy</span>
                    <div class="ui-row">
                      <select id="provider-proxy-mode" class="console-prov-select">
                        <option value="direct" ${providerProxyMode === 'direct' ? 'selected' : ''}>Use each account's proxy</option>
                        <option value="fixed" ${providerProxyMode === 'fixed' ? 'selected' : ''}>One proxy for all accounts</option>
                        <option value="round-robin" ${providerProxyMode === 'round-robin' ? 'selected' : ''}>Rotate through active proxies</option>
                        <option value="random" ${providerProxyMode === 'random' ? 'selected' : ''}>Random active proxy</option>
                      </select>
                      <select id="provider-proxy-pool" class="console-prov-select" style="${providerProxyMode === 'fixed' ? '' : 'display:none;'}" title="Proxy used by every account">
                        <option value="__none__">Select a proxy</option>
                        ${activePools.map((p) => `<option value="${escapeHtml(p.id)}" ${p.id === providerStrategy.proxyPoolId ? 'selected' : ''}>${escapeHtml(proxyPoolLabel(p))}</option>`).join('')}
                      </select>
                      <button type="button" class="secondary-button" id="btn-save-provider-proxy">Save</button>
                      ${activePools.length >= 2 && accounts.total > 0 ? `<button type="button" class="secondary-button" id="btn-distribute-proxies" title="Assign the active proxies to all accounts in turn">Distribute 1:1</button>` : ''}
                    </div>
                    <small>Any choice other than "Use each account's proxy" overrides the proxy set on individual accounts.</small>
                  </div>
                  <div class="routing-field">
                    <span>Account order</span>
                    <div class="ui-row">
                      <select id="prov-routing-strategy-select" class="console-prov-select">
                        <option value="fallback" ${(!providerStrategy.fallbackStrategy || providerStrategy.fallbackStrategy === 'fallback') ? 'selected' : ''}>Fallback (priority order)</option>
                        <option value="round-robin" ${providerStrategy.fallbackStrategy === 'round-robin' ? 'selected' : ''}>Round-robin (balance accounts)</option>
                      </select>
                      <label id="prov-sticky-wrapper" style="display:${providerStrategy.fallbackStrategy === 'round-robin' ? 'inline-flex' : 'none'}; align-items:center; gap:6px;">
                        <span>Requests per account</span>
                        <input type="number" id="prov-sticky-input" min="1" max="100" value="${providerStrategy.stickyRoundRobinLimit || 1}" title="Consecutive requests before moving to the next account" />
                      </label>
                    </div>
                  </div>
                  <div class="routing-field">
                    <span>Requests at once per account</span>
                    <div class="ui-row">
                      <input type="number" id="prov-concurrency-input" min="0" max="1000" value="${providerStrategy.maxConcurrentPerAccount || 0}" aria-label="Requests at once per account" />
                      <small>0 means unlimited. When every account is full, requests wait up to 10 seconds.</small>
                    </div>
                  </div>
                  ${matchedNode ? `
                  <div class="routing-field">
                    <span>Compress requests (gzip)</span>
                    <div class="ui-row">
                      <button type="button" class="dense-switch" role="switch" id="prov-gzip-switch" aria-checked="${providerStrategy.gzipRequests === true}" aria-label="Compress requests with gzip"></button>
                      <button type="button" class="secondary-button" id="btn-test-gzip">Test</button>
                      <small id="gzip-test-result" role="status">Applies to requests over 10 KB. The test sends one or two short live requests.</small>
                    </div>
                  </div>` : ''}
                </div>
              </section>

              <div id="provider-health-banner" class="prov-hero-banner" style="display:none; --accent-color:var(--accent);"></div>
              ${accounts.total === 0 ? `
                <div class="generic-empty">
                  <p>No accounts connected yet. Use <strong>Add Account</strong> above to connect one.</p>
                </div>
              ` : `
                <div class="dense-toolbar">
                  <input type="checkbox" class="zy-check" id="conn-select-all" aria-label="Select all matching accounts" title="Select all matching accounts" />
                  <input type="search" id="conn-search" placeholder="Search name or key" aria-label="Search accounts" value="${escapeHtml(state.connQuery)}" />
                  <select id="conn-status-filter" class="console-prov-select" aria-label="Filter accounts by status">
                    <option value="all" ${state.connStatus === 'all' ? 'selected' : ''}>All statuses</option>
                    <option value="active" ${state.connStatus === 'active' ? 'selected' : ''}>Enabled</option>
                    <option value="disabled" ${state.connStatus === 'disabled' ? 'selected' : ''}>Disabled</option>
                  </select>
                </div>
                <div class="dense-list paged-list" id="prov-conn-list" tabindex="0" aria-label="Connected accounts"></div>
                <div class="selection-bar" id="conn-selection-bar" hidden>
                  <strong id="conn-selected-count"></strong>
                  <div class="ui-row">
                    <button type="button" class="secondary-button" data-conn-bulk="check">Check</button>
                    <button type="button" class="secondary-button" data-conn-bulk="enable">Enable</button>
                    <button type="button" class="secondary-button" data-conn-bulk="disable">Disable</button>
                    <button type="button" class="secondary-button" data-conn-bulk="rename" title="Replace the names with numbered ones">Rename</button>
                    <button type="button" class="danger-button" data-conn-bulk="delete">Delete</button>
                    <button type="button" class="text-button" data-conn-bulk="clear">Clear</button>
                  </div>
                  <div class="ui-row">
                    <select id="conn-bulk-proxy" class="console-prov-select" aria-label="Proxy for selected accounts">
                      <option value="__none__">Direct (no proxy)</option>
                      ${proxyPools.map((p) => `<option value="${escapeHtml(p.id)}">${escapeHtml(proxyPoolLabel(p))}</option>`).join('')}
                    </select>
                    <button type="button" class="secondary-button" data-conn-bulk="proxy">Set proxy</button>
                    ${activePools.length >= 2 ? `<button type="button" class="secondary-button" data-conn-bulk="distribute" title="Assign active proxies to the selected accounts in turn">Spread across proxies</button>` : ''}
                  </div>
                </div>
              `}
            </div>
          `}

          <!-- 2. Models: internal upstream inventory plus the aliases published from it -->
          <div class="detail-panel card" id="prov-models-panel">
            <div class="detail-panel-head">
              <div>
                <h3>Models</h3>
                <span class="kicker">Clients can only call published models</span>
              </div>
              <div class="ui-row">
                ${accounts.total > 0 || isFreeProvider ? `<button type="button" class="secondary-button" id="btn-import-models-upstream" title="Fetch the model list from the provider">Fetch models</button>` : ''}
                <button type="button" class="secondary-button" id="btn-toggle-add-model" aria-expanded="${state.addModelOpen}" aria-controls="form-add-provider-model">Add model</button>
                <button type="button" class="secondary-button" id="btn-batch-provider-alias">Batch publish</button>
                <button type="button" class="solid-button" id="btn-add-provider-alias">Publish alias</button>
              </div>
            </div>

            <form id="form-add-provider-model" class="dense-toolbar" ${state.addModelOpen ? '' : 'hidden'}>
              <input type="text" id="input-add-provider-model" placeholder="Upstream model ID, e.g. gemini-2.5-pro" aria-label="Upstream model ID" />
              <button type="submit" class="secondary-button" id="btn-add-provider-model">Add</button>
            </form>

            ${modelRows.length === 0 ? `
              <div class="generic-empty"><p>No models yet. Fetch the list from the provider, or add a model ID yourself.</p></div>
            ` : `
              <div class="dense-toolbar">
                <input type="checkbox" class="zy-check" id="inv-select-all" aria-label="Select all shown models" title="Select all shown models" />
                <input type="search" id="model-search" placeholder="Search models, aliases, or size (1M ctx)" aria-label="Search models" value="${escapeHtml(state.modelQuery)}" />
                <div class="dense-segment" role="group" aria-label="Filter models">
                  ${[['all', 'All', modelRows.length], ['published', 'Published', publishedCount], ['unpublished', 'Unpublished', modelRows.length - publishedCount]].map(([key, label, count]) => `
                    <button type="button" data-model-filter="${key}" aria-pressed="${state.modelFilter === key}">${label} <span>${count}</span></button>
                  `).join('')}
                </div>
              </div>
              <div class="dense-list" id="prov-model-list" role="list" aria-label="Internal upstream inventory"></div>
              <div class="selection-bar" id="model-selection-bar" hidden>
                <strong id="inv-selected-count"></strong>
                <div class="ui-row">
                  <button type="button" class="solid-button" id="btn-add-selected-aliases">Publish selected</button>
                  <button type="button" class="danger-button" id="btn-remove-selected-models">Remove</button>
                  <button type="button" class="text-button" id="btn-clear-selected-models">Clear</button>
                </div>
              </div>
            `}
          </div>
        </div>
      </div>
    `;

    bindProviderDetailActions(provId, accounts, meta, { modelRows, proxyPools, state });
    listScroll.forEach(([selector, top]) => {
      const list = content.querySelector(selector);
      if (list) list.scrollTop = top;
    });
    if (restoreScroll) restoreScroll(options.anchorSelector);
  } catch (err) {
    content.innerHTML = emptySurface(`Error loading provider details: ${escapeHtml(err?.message || 'Unknown error')}`);
  }
}

function openBatchAliasModal(provId, preselectedModels = null) {
  document.querySelector('#batch-alias-modal')?.remove();

  const modal = document.createElement('div');
  modal.className = 'modal-backdrop';
  modal.id = 'batch-alias-modal';

  const init = async () => {
    const headers = getHeaders();
    const [invRes, aliasRes] = await Promise.all([
      fetch(`${apiBase}/api/providers/${encodeURIComponent(provId)}/models`, { headers }),
      fetch(`${apiBase}/api/model-aliases`, { headers })
    ]);
    const invData = await invRes.json().catch(() => ({}));
    const aliasData = await aliasRes.json().catch(() => ({}));

    const existingAliasMap = new Map();
    const existingTargetSet = new Set();
    const rawAliases = aliasData.aliases || [];
    if (Array.isArray(rawAliases)) {
      rawAliases.forEach((a) => {
        const key = String(a.alias || a.id || '').trim();
        if (key) existingAliasMap.set(key.toLowerCase(), a.target || `${a.provider}/${a.upstreamModel}`);
        const tgt = String(a.target || (a.provider && a.upstreamModel ? `${a.provider}/${a.upstreamModel}` : '')).trim();
        if (tgt) existingTargetSet.add(tgt);
      });
    } else if (rawAliases && typeof rawAliases === 'object') {
      Object.entries(rawAliases).forEach(([k, v]) => {
        existingAliasMap.set(k.toLowerCase(), typeof v === 'string' ? v : (v?.target || ''));
        const tgt = typeof v === 'string' ? v : (v?.target || '');
        if (tgt) existingTargetSet.add(tgt);
      });
    }

    const preselectedSet = Array.isArray(preselectedModels) && preselectedModels.length > 0 ? new Set(preselectedModels) : null;
    const inventoryModels = Array.isArray(invData.models) ? invData.models : [];
    // Aliases cannot contain "/", so org/model defaults to its last segment.
    const defaultAlias = (model) => String(model).split('/').pop();
    const rows = inventoryModels.map((m) => ({
      upstream: m,
      alias: defaultAlias(m),
      checked: preselectedSet ? preselectedSet.has(m) : !existingTargetSet.has(`${provId}/${m}`)
    }));

    let prefixVal = '';

    const renderSelectView = () => {
      modal.innerHTML = `
        <div class="prov-modal-card" style="max-width:760px; width:95%;" role="dialog" aria-modal="true">
          <div class="prov-modal-head">
            <div class="prov-modal-identity">
              <div style="min-width:0;">
                <span class="kicker" style="color:var(--lime);">Batch publish alias</span>
                <h3>Batch Add Alias &bull; ${escapeHtml(providerName(provId))}</h3>
              </div>
            </div>
            <button class="alias-modal-close" type="button" id="btn-close-batch-alias">&times;</button>
          </div>
          <div class="prov-modal-body" style="display:grid; gap:12px;">
            <div style="display:flex; gap:8px; align-items:center; flex-wrap:wrap; justify-content:space-between;">
              <div class="ui-row">
                <button type="button" class="secondary-button" id="btn-batch-select-all">Pilih Semua</button>
                <button type="button" class="secondary-button" id="btn-batch-select-none">Kosongkan</button>
              </div>
              <div class="ui-row" style="gap:6px;">
                <input type="text" id="batch-alias-prefix" class="alias-modal-input" value="${escapeHtml(prefixVal)}" placeholder="Prefix opsional (mis. fp-)" style="width:190px;" />
                <button type="button" class="secondary-button" id="btn-apply-batch-prefix">Terapkan Prefix</button>
              </div>
            </div>

            <div id="batch-alias-list" style="display:grid; gap:6px; max-height:320px; overflow-y:auto;">
              ${rows.length === 0 ? `<p class="card-subtitle">Belum ada model di inventory. Gunakan input manual di bawah.</p>` : rows.map((r, idx) => {
                const isConflict = existingAliasMap.has(String(r.alias || '').trim().toLowerCase());
                return `
                  <div class="zy-batch-row" data-batch-idx="${idx}" style="display:grid; grid-template-columns: auto 1fr 1fr auto; gap:10px; align-items:center;">
                    <input type="checkbox" class="zy-check batch-row-check" ${r.checked ? 'checked' : ''} />
                    <code class="model-id-code" title="${escapeHtml(r.upstream)}">${escapeHtml(r.upstream)}</code>
                    <input type="text" class="batch-row-alias" value="${escapeHtml(r.alias)}" placeholder="Nama public alias" />
                    <span class="table-badge ${isConflict ? 'danger' : 'active'}">
                      ${isConflict ? 'Already exists' : 'Ready'}
                    </span>
                  </div>
                `;
              }).join('')}
            </div>

            <label style="display:grid; gap:6px;">
              <span class="ui-mono-muted" style="font-size:12px;">Tambah Manual (opsional, 1 per baris: <code>alias|upstream_model</code> atau <code>model_id</code>)</span>
              <textarea id="batch-manual-lines" class="alias-modal-input" rows="3" placeholder="custom-alias|${escapeHtml(provId === 'freepi' ? 'glm-5.3-flash' : 'model-id')}"></textarea>
            </label>
          </div>
          <div class="zy-modal-footer" style="justify-content:flex-end;">
            <button type="button" class="secondary-button" id="btn-cancel-batch-alias">Batal</button>
            <button type="button" class="solid-button" id="btn-submit-batch-alias">Publish Selected</button>
          </div>
        </div>
      `;

      const syncRows = () => {
        modal.querySelectorAll('[data-batch-idx]').forEach((el) => {
          const idx = Number(el.dataset.batchIdx);
          if (!rows[idx]) return;
          rows[idx].checked = Boolean(el.querySelector('.batch-row-check')?.checked);
          rows[idx].alias = String(el.querySelector('.batch-row-alias')?.value || '').trim();
        });
      };

      modal.querySelector('#btn-close-batch-alias').onclick = () => modal.remove();
      modal.querySelector('#btn-cancel-batch-alias').onclick = () => modal.remove();
      modal.querySelector('#btn-batch-select-all').onclick = () => {
        syncRows();
        rows.forEach((r) => { r.checked = true; });
        renderSelectView();
      };
      modal.querySelector('#btn-batch-select-none').onclick = () => {
        syncRows();
        rows.forEach((r) => { r.checked = false; });
        renderSelectView();
      };
      modal.querySelector('#btn-apply-batch-prefix').onclick = () => {
        syncRows();
        prefixVal = String(modal.querySelector('#batch-alias-prefix')?.value || '').trim();
        rows.forEach((r) => {
          r.alias = `${prefixVal}${defaultAlias(r.upstream)}`;
        });
        renderSelectView();
      };

      modal.querySelector('#btn-submit-batch-alias').onclick = async () => {
        syncRows();
        const items = [];
        rows.forEach((r) => {
          if (r.checked && r.upstream && r.alias) {
            items.push({ alias: r.alias, upstream: r.upstream });
          }
        });
        const manualRaw = String(modal.querySelector('#batch-manual-lines')?.value || '').trim();
        if (manualRaw) {
          manualRaw.split(/\r?\n/).forEach((line) => {
            const t = line.trim();
            if (!t) return;
            if (t.includes('|')) {
              const [a, u] = t.split('|').map((s) => s.trim());
              if (a && u) items.push({ alias: a, upstream: u });
            } else {
              items.push({ alias: t, upstream: t });
            }
          });
        }
        if (items.length === 0) {
          showToast('Pilih minimal 1 model untuk dipublish.', 'error');
          return;
        }
        await publishBatchItems(items, 0);
      };
    };

    const publishBatchItems = async (items, prevPublishedCount) => {
      let publishedCount = prevPublishedCount;
      const conflicts = [];
      const valid = [];
      const seenBatchLower = new Set();

      for (const item of items) {
        const cleanAlias = String(item.alias || '').trim();
        const cleanUpstream = String(item.upstream || '').trim();
        const lower = cleanAlias.toLowerCase();

        if (!cleanAlias || cleanAlias.includes('/') || seenBatchLower.has(lower) || existingAliasMap.has(lower)) {
          conflicts.push({
            alias: cleanAlias,
            upstream: cleanUpstream,
            reason: seenBatchLower.has(lower)
              ? 'Duplikat di dalam batch ini'
              : (cleanAlias.includes('/') ? 'Alias tidak boleh mengandung "/"' : `Sudah ada (target: ${existingAliasMap.get(lower) || 'existing'})`)
          });
          continue;
        }

        seenBatchLower.add(lower);
        valid.push({ alias: cleanAlias, upstream: cleanUpstream });
      }

      if (valid.length > 0) {
        const targetOf = (item) => `${provId}/${item.upstream}`;
        try {
          const responses = await postInChunks(valid, '/api/model-aliases/bulk-create', (part) => ({
            aliases: part.map((item) => ({ alias: item.alias, target: targetOf(item) }))
          }));
          const reasons = new Map(responses.flatMap((res) => res.errors || []).map((err) => [err.id, err.error]));
          valid.forEach((item) => {
            if (reasons.has(item.alias)) {
              conflicts.push({ ...item, reason: reasons.get(item.alias) });
              return;
            }
            publishedCount++;
            getProviderDetailState(provId).modelSelected.delete(item.upstream);
            existingAliasMap.set(item.alias.toLowerCase(), targetOf(item));
          });
        } catch (err) {
          valid.forEach((item) => conflicts.push({ ...item, reason: err.message }));
        }
      }

      if (conflicts.length === 0) {
        modal.remove();
        showToast(`${publishedCount} alias berhasil dipublish!`, 'success');
        await renderProviderDetail(provId, { keepContent: true });
        return;
      }

      renderConflictPopup(conflicts, publishedCount);
    };

    const renderConflictPopup = (conflicts, publishedCount) => {
      modal.innerHTML = `
        <div class="prov-modal-card" style="max-width:680px; width:95%;" role="dialog" aria-modal="true">
          <div class="prov-modal-head">
            <div class="prov-modal-identity">
              <div style="min-width:0;">
                <span class="kicker" style="color:var(--danger-text);">Alias conflict</span>
                <h3>${conflicts.length} Model Sudah Ada di Model Aliases</h3>
              </div>
            </div>
            <button class="alias-modal-close" type="button" id="btn-close-conflict-modal">&times;</button>
          </div>
          <div class="prov-modal-body" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:var(--amber, #f59e0b);">
              <strong>${publishedCount} alias yang tidak bentrok sudah langsung lolos &amp; tersimpan.</strong>
              <p>Ganti nama alias untuk ${conflicts.length} model di bawah ini agar tidak menimpa alias yang sudah ada, atau klik <strong>Lewati</strong>.</p>
            </div>
            <div id="conflict-alias-rows" style="display:grid; gap:8px; max-height:320px; overflow-y:auto;">
              ${conflicts.map((c, idx) => `
                <div class="zy-batch-row" data-conflict-idx="${idx}" style="display:grid; grid-template-columns: 1fr 1fr auto; gap:10px; align-items:center;">
                  <div style="min-width:0;">
                    <code class="model-id-code">${escapeHtml(providerName(provId))}/${escapeHtml(c.upstream)}</code>
                    <div class="ui-mono-muted" style="font-size:12px; color:var(--danger-text);">${escapeHtml(c.reason)}</div>
                  </div>
                  <input type="text" class="conflict-new-alias" value="${escapeHtml(c.alias)}" placeholder="Nama alias baru..." />
                  <button type="button" class="secondary-button conflict-skip-btn" data-skip-conflict="${idx}">Lewati</button>
                </div>
              `).join('')}
            </div>
          </div>
          <div class="zy-modal-footer" style="justify-content:flex-end;">
            <button type="button" class="secondary-button" id="btn-finish-skip-all">Tutup (${publishedCount} tersimpan)</button>
            <button type="button" class="solid-button" id="btn-retry-conflicts">Publish Pengganti</button>
          </div>
        </div>
      `;

      const syncConflicts = () => {
        modal.querySelectorAll('[data-conflict-idx]').forEach((el) => {
          const idx = Number(el.dataset.conflictIdx);
          if (conflicts[idx]) {
            conflicts[idx].alias = String(el.querySelector('.conflict-new-alias')?.value || '').trim();
          }
        });
      };

      const finishAndRefresh = async () => {
        modal.remove();
        if (publishedCount > 0) {
          showToast(`${publishedCount} alias berhasil dipublish.`, 'success');
          await renderProviderDetail(provId, { keepContent: true });
        }
      };

      modal.querySelector('#btn-close-conflict-modal').onclick = finishAndRefresh;
      modal.querySelector('#btn-finish-skip-all').onclick = finishAndRefresh;
      modal.querySelectorAll('[data-skip-conflict]').forEach((btn) => {
        btn.onclick = () => {
          syncConflicts();
          conflicts.splice(Number(btn.dataset.skipConflict), 1);
          if (conflicts.length === 0) {
            finishAndRefresh();
          } else {
            renderConflictPopup(conflicts, publishedCount);
          }
        };
      });
      modal.querySelector('#btn-retry-conflicts').onclick = async () => {
        syncConflicts();
        await publishBatchItems(conflicts, publishedCount);
      };
    };

    document.body.appendChild(modal);
    if (preselectedSet && preselectedModels.length > 0) {
      await publishBatchItems(preselectedModels.map((m) => ({ alias: defaultAlias(m), upstream: m })), 0);
    } else {
      renderSelectView();
    }
  };

  init().catch((err) => showToast(err.message || 'Gagal membuka Batch Alias', 'error'));
}

function bindProviderDetailActions(provId, accounts, meta, { modelRows, proxyPools, state }) {
  const refresh = () => renderProviderDetail(provId, { keepContent: true });
  // Runs one bulk change, reports the result, then reloads.
  const applyChange = async (change, successText) => {
    try {
      await change();
      if (successText) showToast(successText, 'success');
    } catch (err) {
      showToast(err.message, 'error');
    }
    await refresh();
  };
  const plural = (count, noun) => `${count.toLocaleString('en-US')} ${noun}${count === 1 ? '' : 's'}`;
  const syncSelectAll = (box, shownIds, selected) => {
    if (!box) return;
    const count = shownIds.filter((id) => selected.has(id)).length;
    box.checked = count > 0 && count === shownIds.length;
    box.indeterminate = count > 0 && count < shownIds.length;
  };

  const connList = document.querySelector('#prov-conn-list');
  let matched = accounts.matched;
  let accountTotal = accounts.total;
  const syncConnSelection = () => {
    const bar = document.querySelector('#conn-selection-bar');
    if (!bar) return;
    const count = selectionCount(state.connSelected, matched);
    bar.hidden = count === 0;
    document.querySelector('#conn-selected-count').textContent = `${plural(count, 'account')} selected`;
    const box = document.querySelector('#conn-select-all');
    box.checked = count > 0 && count === matched && state.connSelected.all;
    box.indeterminate = count > 0 && !box.checked;
  };
  const accountList = connList && createPagedList({
    el: connList,
    fetchPage: (offset) => fetchAccountPage(provId, state, offset),
    renderRow: (conn, index, total) => connectionRowMarkup(conn, index, total, state, proxyPools),
    onPage: (payload) => {
      ({ matched, total: accountTotal } = payload);
      document.querySelector('#conn-count').textContent = accountCountText(payload);
      syncConnSelection();
    }
  });
  const renderConnRows = () => { accountList?.render(); syncConnSelection(); };
  const reloadAccounts = async (options) => {
    try {
      await accountList.reload(options);
      // The page has no list, filters, or bulk actions once the last account is gone.
      if (accountTotal === 0) await refresh();
    } catch (err) {
      showToast(`Could not load accounts: ${err.message}`, 'error');
    }
  };
  // One request for any number of accounts.
  const accountAction = async (action, body, successText) => {
    try {
      const { updated } = await postJSON(`/api/providers/${encodeURIComponent(provId)}/connections/actions`, { action, ...body });
      if (successText) showToast(successText(plural(updated, 'account')), 'success');
      return true;
    } catch (err) {
      showToast(err.message, 'error');
      return false;
    } finally {
      await reloadAccounts();
    }
  };

  // Add account button
  document.querySelectorAll('[data-add-account]').forEach((btn) => {
    btn.onclick = () => {
      const targetProv = btn.dataset.addAccount || provId;
      openProviderModal(targetProv);
    };
  });

  document.querySelectorAll('[data-retry-pause]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await postJSON(`/api/providers/${encodeURIComponent(provId)}/pauses/retry`, { model: btn.dataset.retryPause });
        showToast(`${btn.dataset.retryPause} takes requests again`, 'success');
        await renderProviderDetail(provId);
      } catch (err) {
        showToast(`Could not resume: ${err.message}`, 'error');
        btn.disabled = false;
      }
    };
  });

  // Reset health button
  document.querySelectorAll('[data-reset-health]').forEach((btn) => {
    btn.onclick = async () => {
      btn.disabled = true;
      try {
        await fetch(`${apiBase}/admin/health/reset?provider=${encodeURIComponent(btn.dataset.resetHealth)}`, { method: 'POST', headers });
        btn.textContent = 'Health Reset!';
        setTimeout(() => { btn.textContent = 'Reset Health'; btn.disabled = false; }, 1500);
      } catch (err) {
        btn.textContent = err.message;
        btn.disabled = false;
      }
    };
  });

  // Safe multi-probe health check (batch & per-account)
  const applyHealthResults = (payload, isBatch) => {
    const results = Array.isArray(payload?.results) ? payload.results : [];
    const unhealthyIds = [];
    results.forEach((res) => {
      const [tone, label] = {
        healthy: ['ok', `Healthy (${res.latencyMs}ms${res.viaProxy ? ', via proxy' : ''})`],
        rate_limited: ['warn', 'Rate limited'],
        unhealthy: ['error', 'Unhealthy, consider deleting']
      }[res.status] || ['', 'Unknown'];
      state.health.set(res.connectionId, { tone, label, message: res.message || '' });
      if (res.recommendDelete) {
        unhealthyIds.push(res.connectionId);
      }
    });
    renderConnRows();

    const banner = document.querySelector('#provider-health-banner');
    if (banner && (isBatch || unhealthyIds.length > 0)) {
      const s = payload?.summary || {};
      banner.style.display = 'flex';
      banner.style.alignItems = 'center';
      banner.style.justifyContent = 'space-between';
      banner.style.gap = '12px';
      banner.innerHTML = `
        <div>
          <strong>Hasil Health Check (${s.total || results.length} akun, ${payload?.probes || 2}x probe konfirmasi)</strong>
          <div class="ui-mono-muted" style="font-size:12px;">
            Healthy: <span style="color:var(--lime);">${s.healthy ?? 0}</span> &bull;
            Rate-Limited: <span style="color:var(--amber, #f59e0b);">${s.rateLimited ?? 0}</span> &bull;
            Bermasalah: <span style="color:var(--danger-text);">${s.unhealthy ?? 0}</span>
          </div>
        </div>
        ${unhealthyIds.length > 0 ? `
          <button type="button" class="danger-button" id="btn-delete-unhealthy-conns">
            Hapus ${unhealthyIds.length} Key Bermasalah
          </button>
        ` : ''}
      `;
      const delBtn = banner.querySelector('#btn-delete-unhealthy-conns');
      if (delBtn) {
        delBtn.onclick = async () => {
          const ok = await showConfirmModal({
            title: 'Hapus Key Bermasalah',
            kicker: 'Provider health',
            message: `Hapus ${unhealthyIds.length} key yang terkonfirmasi bermasalah dari ${meta.name}?`,
            confirmText: 'Hapus Key',
            danger: true
          });
          if (!ok) return;
          delBtn.disabled = true;
          delBtn.textContent = 'Menghapus...';
          try {
            const delRes = await fetch(`${apiBase}/api/providers/${encodeURIComponent(provId)}/connections/bulk-delete`, {
              method: 'POST',
              headers: { ...headers, 'Content-Type': 'application/json' },
              body: JSON.stringify({ connectionIds: unhealthyIds })
            });
            const delData = await delRes.json();
            if (!delRes.ok) throw new Error(delData.error || 'Gagal menghapus key');
            showToast(`${delData.deleted || unhealthyIds.length} key bermasalah dihapus.`, 'success');
            banner.style.display = 'none';
            await reloadAccounts();
          } catch (err) {
            showToast(err.message, 'error');
            delBtn.disabled = false;
            delBtn.textContent = `Hapus ${unhealthyIds.length} Key Bermasalah`;
          }
        };
      }
    }
  };

  // Checks are slow, so they run 20 accounts at a time to stay below proxy
  // timeouts. The button shows the progress and stops the run when clicked again.
  let stopHealthCheck = null;
  const runHealthCheck = async (selection, count, triggerBtn, isBatch) => {
    if (stopHealthCheck) return stopHealthCheck();
    if (count > 100) {
      const confirmed = await showConfirmModal({
        title: `Check ${plural(count, 'account')}`,
        kicker: meta.name,
        message: 'Every account gets at least two small test requests, which can use some quota. You can stop the check at any time.',
        confirmText: 'Start check'
      });
      if (!confirmed) return;
    }
    const idleLabel = triggerBtn?.textContent;
    let stopped = false;
    stopHealthCheck = () => { stopped = true; if (triggerBtn) triggerBtn.textContent = 'Stopping'; };
    const body = selectionBody(selection, state);
    const payload = { results: [], summary: {} };
    try {
      for (let offset = 0; offset < count && !stopped && document.body.contains(connList); offset += 20) {
        if (triggerBtn) triggerBtn.textContent = `Stop (${offset} of ${count})`;
        const target = body.all ? { ...body, limit: 20, offset } : { connectionIds: body.ids.slice(offset, offset + 20) };
        const part = await postJSON(`/api/providers/${encodeURIComponent(provId)}/health-check`, { ...target, probes: 2, delayMs: 700 });
        payload.probes = part.probes;
        payload.results.push(...(part.results || []));
        Object.entries(part.summary || {}).forEach(([name, number]) => {
          payload.summary[name] = (payload.summary[name] || 0) + number;
        });
        applyHealthResults(payload, isBatch);
      }
    } catch (err) {
      showToast(err.message, 'error');
    } finally {
      stopHealthCheck = null;
      if (triggerBtn) triggerBtn.textContent = idleLabel;
    }
  };

  const batchHealthBtn = document.querySelector('#btn-batch-health-check');
  if (batchHealthBtn) {
    batchHealthBtn.onclick = () => {
      if (stopHealthCheck) return stopHealthCheck();
      // All accounts, whatever the search shows.
      return runHealthCheck({ all: true, ids: new Set(), everything: true }, accountTotal, batchHealthBtn, true);
    };
  }

  // Per-Provider Error Rules Modal
  const errorRulesBtn = document.querySelector('#btn-provider-error-rules');
  if (errorRulesBtn) {
    errorRulesBtn.onclick = async () => {
      try {
        const res = await fetch(`${apiBase}/api/providers/${encodeURIComponent(provId)}/error-rules`, { headers });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || 'Gagal memuat error rules');

        let rules = Array.isArray(data.rules) ? data.rules.map((r) => ({ ...r })) : [];
        const recentErrors = Array.isArray(data.recentErrors) ? data.recentErrors : [];
        const modal = document.createElement('div');
        modal.className = 'modal-backdrop';
        modal.id = 'error-rules-modal';

        const renderModalBody = () => {
          modal.innerHTML = `
            <div class="prov-modal-card" style="max-width:780px; width:95%;" role="dialog" aria-modal="true">
              <div class="prov-modal-head">
                <div class="prov-modal-identity">
                  <div style="min-width:0;">
                    <span class="kicker" style="color:var(--lime);">Erroring rules &bull; ${escapeHtml(meta.name)}</span>
                    <h3>Aturan Error Traffic Asli</h3>
                  </div>
                </div>
                <button class="alias-modal-close" type="button" id="btn-close-error-rules">&times;</button>
              </div>
              <div class="prov-modal-body" style="display:grid; gap:12px;">
                <p class="card-subtitle" style="margin:0;">
                  Rule dievaluasi saat <strong>traffic request asli</strong> (prioritas: <em>Text Pattern</em> lalu <em>HTTP Status</em>). Health check tidak mengeksekusi auto-delete.
                </p>
                <div id="error-rules-rows" style="display:grid; gap:8px; max-height:360px; overflow-y:auto;">
                  ${rules.length === 0 ? `<div class="generic-empty"><p>Belum ada rule khusus untuk ${escapeHtml(meta.name)} (memakai aturan global default).</p></div>` : rules.map((r, idx) => `
                    <div class="zy-rule-row" data-rule-idx="${idx}" style="display:grid; grid-template-columns: auto 84px 1fr 168px 88px auto; gap:8px; align-items:center;">
                      <input type="checkbox" class="zy-check rule-enabled" ${r.enabled ? 'checked' : ''} title="Aktifkan rule" />
                      <input type="number" class="rule-status" value="${r.status || ''}" placeholder="Status" min="0" max="599" title="HTTP Status (0/kosong = semua)" />
                      <input type="text" class="rule-text" value="${escapeHtml(r.text || '')}" placeholder="Text pattern (opsional, mis. one request at a time)" />
                      <select class="rule-action">
                        <option value="cooldown" ${r.action === 'cooldown' ? 'selected' : ''}>Cooldown (detik)</option>
                        <option value="backoff" ${r.action === 'backoff' ? 'selected' : ''}>Exp Backoff</option>
                        <option value="disable" ${r.action === 'disable' ? 'selected' : ''}>Disable Key</option>
                        <option value="delete" ${r.action === 'delete' ? 'selected' : ''}>Auto-Delete Key</option>
                        <option value="ignore" ${r.action === 'ignore' ? 'selected' : ''}>Ignore &amp; Skip</option>
                      </select>
                      <input type="number" class="rule-cooldown" value="${r.cooldownSec || 5}" min="1" max="86400" ${r.action !== 'cooldown' ? 'disabled' : ''} title="Durasi cooldown (detik)" />
                      <button type="button" class="danger-button rule-remove" data-remove-rule="${idx}">&times;</button>
                    </div>
                  `).join('')}
                </div>
                ${recentErrorsMarkup(recentErrors)}
              </div>
              <div class="zy-modal-footer">
                <div class="ui-row">
                  <button type="button" class="secondary-button" id="btn-add-error-rule">+ Tambah Rule</button>
                  <button type="button" class="secondary-button" id="btn-reset-error-rules">Reset Default</button>
                </div>
                <div class="ui-row">
                  <button type="button" class="secondary-button" id="btn-cancel-error-rules">Batal</button>
                  <button type="button" class="solid-button" id="btn-save-error-rules">Simpan Rules</button>
                </div>
              </div>
            </div>
          `;

          const syncInputs = () => {
            modal.querySelectorAll('[data-rule-idx]').forEach((row) => {
              const idx = Number(row.dataset.ruleIdx);
              if (!rules[idx]) return;
              rules[idx].enabled = Boolean(row.querySelector('.rule-enabled')?.checked);
              rules[idx].status = Number(row.querySelector('.rule-status')?.value || 0);
              rules[idx].text = String(row.querySelector('.rule-text')?.value || '').trim();
              rules[idx].action = String(row.querySelector('.rule-action')?.value || 'cooldown');
              rules[idx].cooldownSec = Number(row.querySelector('.rule-cooldown')?.value || 5);
            });
          };

          modal.querySelector('#btn-close-error-rules').onclick = () => modal.remove();
          modal.querySelector('#btn-cancel-error-rules').onclick = () => modal.remove();
          modal.querySelectorAll('.rule-action').forEach((sel) => {
            sel.onchange = () => {
              syncInputs();
              renderModalBody();
            };
          });
          modal.querySelectorAll('[data-remove-rule]').forEach((btn) => {
            btn.onclick = () => {
              syncInputs();
              rules.splice(Number(btn.dataset.removeRule), 1);
              renderModalBody();
            };
          });
          modal.querySelector('#btn-add-error-rule').onclick = () => {
            syncInputs();
            rules.push({ status: 429, text: '', action: 'cooldown', cooldownSec: 60, enabled: true });
            renderModalBody();
          };
          modal.querySelectorAll('[data-rule-from-error]').forEach((btn) => {
            btn.onclick = () => {
              syncInputs();
              const found = recentErrors[Number(btn.dataset.ruleFromError)];
              rules.push({ status: found.status, text: found.pattern, action: 'cooldown', cooldownSec: 60, enabled: true });
              renderModalBody();
            };
          });
          modal.querySelector('#btn-reset-error-rules').onclick = async () => {
            const putRes = await fetch(`${apiBase}/api/providers/${encodeURIComponent(provId)}/error-rules`, {
              method: 'PUT',
              headers: { ...headers, 'Content-Type': 'application/json' },
              body: JSON.stringify({ reset: true })
            });
            const putData = await putRes.json();
            if (!putRes.ok) return showToast(putData.error || 'Gagal reset rules', 'error');
            rules = Array.isArray(putData.rules) ? putData.rules : [];
            showToast('Rules dikembalikan ke default.', 'success');
            renderModalBody();
          };
          modal.querySelector('#btn-save-error-rules').onclick = async () => {
            syncInputs();
            const saveBtn = modal.querySelector('#btn-save-error-rules');
            saveBtn.disabled = true;
            saveBtn.textContent = 'Menyimpan...';
            try {
              const putRes = await fetch(`${apiBase}/api/providers/${encodeURIComponent(provId)}/error-rules`, {
                method: 'PUT',
                headers: { ...headers, 'Content-Type': 'application/json' },
                body: JSON.stringify({ rules })
              });
              const putData = await putRes.json();
              if (!putRes.ok) throw new Error(putData.error || 'Gagal menyimpan rules');
              showToast('Error rules tersimpan!', 'success');
              modal.remove();
            } catch (err) {
              showToast(err.message, 'error');
              saveBtn.disabled = false;
              saveBtn.textContent = 'Simpan Rules';
            }
          };
        };

        document.body.appendChild(modal);
        renderModalBody();
      } catch (err) {
        showToast(err.message, 'error');
      }
    };
  }

  // Accounts: rows, filters, and bulk actions
  const deleteAccounts = async (body, count) => {
    const label = count === 1 ? 'Delete account' : `Delete ${plural(count, 'account')}`;
    const confirmed = await showConfirmModal({
      title: label,
      kicker: meta.name,
      message: `This removes ${plural(count, 'account')} and the stored credentials. It cannot be undone.`,
      confirmText: label,
      danger: true
    });
    if (!confirmed) return;
    if (body.all) state.connSelected = noAccounts();
    else body.ids.forEach((id) => state.connSelected.ids.delete(id));
    await accountAction('delete', body, (n) => `Deleted ${n}`);
  };

  if (accountList) {
    connList.onchange = (event) => {
      const id = event.target.dataset.selectConn;
      if (!id) return;
      const { ids, all } = state.connSelected;
      if (event.target.checked !== all) ids.add(id); else ids.delete(id);
      syncConnSelection();
    };
    connList.onclick = async (event) => {
      const toggle = event.target.closest('[data-toggle-conn]');
      if (toggle) {
        // Not disabled while saving: that would drop keyboard focus.
        if (toggle.getAttribute('aria-busy') === 'true') return;
        toggle.setAttribute('aria-busy', 'true');
        await accountAction(toggle.getAttribute('aria-checked') === 'true' ? 'disable' : 'enable', { ids: [toggle.dataset.toggleConn] });
        return;
      }
      const menuBtn = event.target.closest('[data-conn-menu]');
      if (!menuBtn) return;
      const conn = accountList.items().find((c) => c.id === menuBtn.dataset.connMenu);
      if (!conn) return;
      const move = (position) => () => accountAction(position, { ids: [conn.id] });
      openRowMenu(menuBtn, [
        { label: 'Check health', run: () => { showToast(`Checking ${conn.name}...`, 'info'); runHealthCheck({ all: false, ids: new Set([conn.id]) }, 1, null, false); } },
        { label: 'Set proxy', run: () => {
          state.connSelected = { all: false, ids: new Set([conn.id]) };
          renderConnRows();
          const select = document.querySelector('#conn-bulk-proxy');
          select.value = conn.proxyPoolId || '__none__';
          select.dispatchEvent(new Event('change'));
          select.closest('.zy-select-wrap')?.querySelector('.zy-select-trigger')?.focus();
        } },
        { label: 'Move to top', run: move('top') },
        { label: 'Move up', run: move('up') },
        { label: 'Move down', run: move('down') },
        { label: 'Delete account', danger: true, run: () => deleteAccounts({ ids: [conn.id] }, 1) }
      ]);
    };
    // A new search changes what "all matching accounts" means, so that selection ends.
    const applyFilter = () => {
      if (state.connSelected.all) state.connSelected = noAccounts();
      return reloadAccounts({ toTop: true });
    };
    let searchTimer = 0;
    document.querySelector('#conn-search').oninput = (event) => {
      state.connQuery = event.target.value;
      clearTimeout(searchTimer);
      searchTimer = setTimeout(applyFilter, 250);
    };
    document.querySelector('#conn-status-filter').onchange = (event) => { state.connStatus = event.target.value; applyFilter(); };
    document.querySelector('#conn-select-all').onchange = (event) => {
      state.connSelected = { all: event.target.checked, ids: new Set() };
      renderConnRows();
    };
    document.querySelectorAll('[data-conn-bulk]').forEach((btn) => {
      btn.onclick = async () => {
        const action = btn.dataset.connBulk;
        const count = selectionCount(state.connSelected, matched);
        const body = selectionBody(state.connSelected, state);
        if (action === 'clear') {
          state.connSelected = noAccounts();
          renderConnRows();
          return;
        }
        if (action === 'check') return runHealthCheck(state.connSelected, count, btn, true);
        if (action === 'delete') return deleteAccounts(body, count);
        if (action === 'rename') {
          const confirmed = await showConfirmModal({
            title: `Rename ${plural(count, 'account')}`,
            kicker: meta.name,
            message: 'The current names are replaced with the provider name and a number, in the order shown. Accounts with an email keep their name.',
            confirmText: 'Rename'
          });
          if (!confirmed) return;
        }
        btn.disabled = true;
        try {
          if (action === 'proxy') {
            const poolId = document.querySelector('#conn-bulk-proxy').value;
            await accountAction('proxy', { ...body, proxyPoolId: poolId === '__none__' ? '' : poolId }, (n) => `Proxy updated for ${n}`);
          } else {
            const done = { enable: 'Enabled', disable: 'Disabled', rename: 'Renamed' }[action];
            await accountAction(action, body, (n) => (done ? `${done} ${n}` : `Spread ${n} across the active proxies`));
          }
        } finally {
          btn.disabled = false;
        }
      };
    });
    accountList.show(accounts);
  }
  const distributeBtn = document.querySelector('#btn-distribute-proxies');
  if (distributeBtn) {
    distributeBtn.onclick = async () => {
      const mode = document.querySelector('#provider-proxy-mode');
      const overridden = mode && [...mode.options].find((option) => option.defaultSelected)?.value !== 'direct';
      const confirmed = await showConfirmModal({
        title: 'Distribute proxies',
        kicker: meta.name,
        message: `This replaces the proxy of all ${plural(accountTotal, 'account')} with the active proxies in turn.${overridden ? ' It has no effect until Provider proxy is saved as "Use each account\'s proxy".' : ''}`,
        confirmText: 'Distribute'
      });
      if (confirmed) await accountAction('distribute', { all: true }, (n) => `Spread ${n} across the active proxies`);
    };
  }

  // Models: fetch, add, filter, publish, test
  const modelList = document.querySelector('#prov-model-list');
  const syncModelSelection = () => {
    const bar = document.querySelector('#model-selection-bar');
    if (!bar) return;
    bar.hidden = state.modelSelected.size === 0;
    document.querySelector('#inv-selected-count').textContent = `${plural(state.modelSelected.size, 'model')} selected`;
    syncSelectAll(document.querySelector('#inv-select-all'), filterProviderModels(modelRows, state).map((row) => row.model), state.modelSelected);
  };
  const renderModelRows = () => {
    if (!modelList) return;
    modelList.innerHTML = filterProviderModels(modelRows, state).map((row) => modelRowMarkup(row, state)).join('')
      || '<p class="dense-empty">No models match this filter.</p>';
    syncModelSelection();
  };

  const importBtn = document.querySelector('#btn-import-models-upstream');
  if (importBtn) {
    importBtn.onclick = async () => {
      importBtn.disabled = true;
      importBtn.textContent = 'Fetching...';
      try {
        const payload = await request(`/api/providers/${encodeURIComponent(provId)}/models`);
        const rawList = payload.models || payload.data || [];
        const cleanList = rawList.map((m) => typeof m === 'string' ? m : (m.id || m.name || '')).filter(Boolean);
        providerFetchedModelsCache.set(provId.toLowerCase(), cleanList);
        providerFetchedInventoryMetaCache.set(provId.toLowerCase(), payload.inventory || {});
        const counts = payload.inventory?.sourceCounts || {};
        showToast(`Loaded ${plural(cleanList.length, 'model')}: ${counts.upstream || 0} upstream, ${counts.catalog || 0} catalog, ${counts.custom || 0} added manually`, 'success');
        await refresh();
      } catch (err) {
        showToast(`Could not fetch models: ${err.message}`, 'error');
      } finally {
        importBtn.disabled = false;
        importBtn.textContent = 'Fetch models';
      }
    };
  }

  const addModelForm = document.querySelector('#form-add-provider-model');
  const addModelToggle = document.querySelector('#btn-toggle-add-model');
  const addModelInput = document.querySelector('#input-add-provider-model');
  addModelToggle.onclick = () => {
    state.addModelOpen = !state.addModelOpen;
    addModelForm.hidden = !state.addModelOpen;
    addModelToggle.setAttribute('aria-expanded', String(state.addModelOpen));
    if (state.addModelOpen) addModelInput.focus();
  };
  addModelForm.onsubmit = async (event) => {
    event.preventDefault();
    const modelId = addModelInput.value.trim();
    if (!modelId) return;
    const addBtn = document.querySelector('#btn-add-provider-model');
    addBtn.disabled = true;
    try {
      await request('/api/custom-models', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ provider: provId, id: modelId, type: 'llm', name: modelId })
      });
      showToast(`Added ${modelId}. Publish it to let clients use it.`, 'success');
      await refresh();
    } catch (err) {
      showToast(`Could not add model: ${err.message}`, 'error');
      addBtn.disabled = false;
    }
  };

  const removeModels = async (models) => {
    const confirmed = await showConfirmModal({
      title: models.length === 1 ? 'Remove model' : `Remove ${models.length} models`,
      kicker: meta.name,
      message: `This removes ${models.length === 1 ? models[0] : `${models.length} models`} from the inventory. Published aliases are kept, and fetching models can bring upstream models back.`,
      confirmText: 'Remove',
      danger: true
    });
    if (!confirmed) return;
    await applyChange(async () => {
      await postInChunks(models, `/api/providers/${encodeURIComponent(provId)}/models/bulk-delete`, (part) => ({ models: part }));
      const removed = new Set(models);
      models.forEach((model) => state.modelSelected.delete(model));
      const cacheKey = provId.toLowerCase();
      providerFetchedModelsCache.set(cacheKey, (providerFetchedModelsCache.get(cacheKey) || []).filter((m) => !removed.has(m)));
    }, `Removed ${plural(models.length, 'model')}`);
  };

  document.querySelector('#btn-add-provider-alias').onclick = () => openCreateAliasModal('', `${provId}/`, 1);
  document.querySelector('#btn-batch-provider-alias').onclick = () => openBatchAliasModal(provId);

  const runModelTest = async (key) => {
    const isAlias = key.startsWith('alias:');
    const target = key.slice(key.indexOf(':') + 1);
    const show = (tone, label, title = '') => {
      state.tests.set(key, { tone, label, title });
      const btn = document.querySelector(`[data-test-key="${CSS.escape(key)}"]`);
      if (!btn) return;
      btn.className = `dense-btn ${tone}`;
      btn.textContent = label;
      btn.title = title;
    };
    show('testing', 'Testing...');
    const start = Date.now();
    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 30000);
    try {
      const res = await fetch(isAlias
        ? `${apiBase}/api/model-aliases/${encodeURIComponent(target)}/test?live=true`
        : `${apiBase}/api/providers/${encodeURIComponent(provId)}/test-model`, {
        method: 'POST',
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        signal: controller.signal,
        ...(isAlias ? {} : { body: JSON.stringify({ model: target, prompt: 'ping' }) })
      });
      const latency = Date.now() - start;
      const data = await res.json().catch(() => ({}));
      if (res.ok && data.status === 'ok') {
        show('ok', `${data.latencyMs || latency}ms`, data.reply ? `Reply: ${data.reply}` : (data.message || 'Model responded'));
      } else {
        const reason = data.error?.message || data.error || data.message || res.statusText;
        show('error', `Error ${data.statusCode || res.status}`, typeof reason === 'string' ? reason : JSON.stringify(reason));
      }
    } catch (err) {
      const timedOut = err.name === 'AbortError';
      show('error', timedOut ? 'Timed out' : 'No connection', timedOut ? 'No reply after 30 seconds' : err.message);
    } finally {
      clearTimeout(timeoutId);
    }
  };
  const copyValue = async (value) => {
    try {
      await copyText(value);
      showToast(`Copied ${value}`, 'success');
    } catch (err) {
      showToast(`Copy failed: ${err.message}`, 'error');
    }
  };

  if (modelList) {
    modelList.onchange = (event) => {
      const model = event.target.dataset.selectModel;
      if (!model) return;
      if (event.target.checked) state.modelSelected.add(model); else state.modelSelected.delete(model);
      syncModelSelection();
    };
    modelList.onclick = (event) => {
      const testBtn = event.target.closest('[data-test-key]');
      if (testBtn) {
        if (!testBtn.classList.contains('testing')) runModelTest(testBtn.dataset.testKey);
        return;
      }
      const publishBtn = event.target.closest('[data-quick-alias]');
      if (publishBtn) {
        openCreateAliasModal('', `${provId}/${publishBtn.dataset.quickAlias}`, 1);
        return;
      }
      const menuBtn = event.target.closest('[data-model-menu]');
      if (!menuBtn) return;
      const row = modelRows.find((r) => r.model === menuBtn.dataset.modelMenu);
      openRowMenu(menuBtn, [
        ...row.aliases.map((a) => ({ label: `Copy alias ${a.alias}`, run: () => copyValue(a.alias) })),
        { label: 'Copy upstream model ID', run: () => copyValue(row.model) },
        ...row.aliases.slice(1).filter((a) => a.active).map((a) => ({ label: `Test alias ${a.alias}`, run: async () => {
          await runModelTest(`alias:${a.alias}`);
          const result = state.tests.get(`alias:${a.alias}`);
          showToast(`${a.alias}: ${result.label}`, result.tone === 'ok' ? 'success' : 'error');
        } })),
        { label: 'Set context size', run: () => openContextSizeModal(provId, row.model, row.limit, (limit) => { row.limit = limit?.context ? limit : null; renderModelRows(); }) },
        row.aliases.length > 0 && { label: 'Publish another alias', run: () => openCreateAliasModal('', `${provId}/${row.model}`, 1) },
        row.inInventory && { label: 'Remove from inventory', danger: true, run: () => removeModels([row.model]) }
      ]);
    };
    document.querySelector('#model-search').oninput = (event) => { state.modelQuery = event.target.value; renderModelRows(); };
    document.querySelectorAll('[data-model-filter]').forEach((btn) => {
      btn.onclick = () => {
        state.modelFilter = btn.dataset.modelFilter;
        document.querySelectorAll('[data-model-filter]').forEach((b) => b.setAttribute('aria-pressed', String(b === btn)));
        renderModelRows();
      };
    });
    document.querySelector('#inv-select-all').onchange = (event) => {
      filterProviderModels(modelRows, state).forEach((row) => {
        if (event.target.checked) state.modelSelected.add(row.model); else state.modelSelected.delete(row.model);
      });
      renderModelRows();
    };
    document.querySelector('#btn-add-selected-aliases').onclick = () => openBatchAliasModal(provId, Array.from(state.modelSelected));
    document.querySelector('#btn-remove-selected-models').onclick = () => removeModels(modelRows.filter((r) => r.inInventory && state.modelSelected.has(r.model)).map((r) => r.model));
    document.querySelector('#btn-clear-selected-models').onclick = () => { state.modelSelected.clear(); renderModelRows(); };
    renderModelRows();
  }

  // Per-Provider Routing Strategy Selector Listener (Fallback vs Round-Robin with Sticky Limit)
  const provStratSelect = document.querySelector('#prov-routing-strategy-select');
  const provStickyInput = document.querySelector('#prov-sticky-input');
  const provStickyWrap = document.querySelector('#prov-sticky-wrapper');
  const provConcurrencyInput = document.querySelector('#prov-concurrency-input');

  const saveProvRoutingStrategy = async () => {
    if (!provStratSelect) return;
    const stratVal = provStratSelect.value;
    const stickyVal = Number(provStickyInput ? provStickyInput.value : 1) || 1;

    try {
      const curSettings = await request('/api/settings');
      const currentStrategies = curSettings.providerStrategies || {};
      const override = { ...(currentStrategies[provId] || {}) };

      const maxConcurrent = Math.max(0, Math.floor(Number(provConcurrencyInput?.value) || 0));
      if (maxConcurrent) override.maxConcurrentPerAccount = maxConcurrent;
      else delete override.maxConcurrentPerAccount;

      if (stratVal === 'round-robin') {
        override.fallbackStrategy = 'round-robin';
        override.stickyRoundRobinLimit = stickyVal;
      } else {
        delete override.fallbackStrategy;
        delete override.stickyRoundRobinLimit;
      }

      const updated = { ...currentStrategies };
      if (Object.keys(override).length === 0) {
        delete updated[provId];
      } else {
        updated[provId] = override;
      }
      await request('/api/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...curSettings, providerStrategies: updated })
      });
      showToast('Account routing saved', 'success');
    } catch (e) {
      showToast(`Failed to save routing strategy: ${e.message}`, 'error');
    }
  };

  if (provStratSelect) {
    provStratSelect.onchange = async () => {
      const isRR = provStratSelect.value === 'round-robin';
      if (provStickyWrap) provStickyWrap.style.display = isRR ? 'inline-flex' : 'none';
      await saveProvRoutingStrategy();
    };
  }
  if (provConcurrencyInput) provConcurrencyInput.onchange = saveProvRoutingStrategy;
  if (provStickyInput) {
    provStickyInput.onchange = async () => {
      await saveProvRoutingStrategy();
    };
  }

  // Per-provider gzip switch and live test
  const gzipSwitch = document.querySelector('#prov-gzip-switch');
  const gzipTest = document.querySelector('#btn-test-gzip');
  if (gzipSwitch) {
    gzipSwitch.onclick = async () => {
      const enabled = gzipSwitch.getAttribute('aria-checked') !== 'true';
      gzipSwitch.disabled = true;
      try {
        const curSettings = await request('/api/settings');
        const strategies = curSettings.providerStrategies || {};
        await request('/api/settings', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ ...curSettings, providerStrategies: { ...strategies, [provId]: { ...strategies[provId], gzipRequests: enabled } } })
        });
        gzipSwitch.setAttribute('aria-checked', String(enabled));
        showToast(`Gzip turned ${enabled ? 'on' : 'off'} for ${meta.name}`, 'success');
      } catch (err) {
        showToast(`Could not save the gzip setting: ${err.message}`, 'error');
      } finally {
        gzipSwitch.disabled = false;
      }
    };
  }
  if (gzipTest) {
    gzipTest.onclick = async () => {
      const output = document.querySelector('#gzip-test-result');
      const tested = modelRows.find((r) => [`model:${r.model}`, ...r.aliases.map((a) => `alias:${a.alias}`)].some((key) => state.tests.get(key)?.tone === 'ok'));
      const model = (tested || modelRows.find((r) => r.published) || modelRows[0])?.model;
      if (!model) {
        output.textContent = 'Add or fetch a model first. The test needs one to send a request.';
        return;
      }
      gzipTest.disabled = true;
      output.className = '';
      output.textContent = `Testing with ${model}...`;
      try {
        const data = await postJSON(`/api/providers/${encodeURIComponent(provId)}/test-gzip`, { model });
        output.className = { supported: 'ui-text-success', unsupported: 'ui-text-danger' }[data.result] || '';
        output.textContent = `${data.message} Tested with ${model}.`;
      } catch (err) {
        output.textContent = `Test failed: ${err.message}`;
      } finally {
        gzipTest.disabled = false;
      }
    };
  }

  // Provider-wide proxy policy. Non-direct provider modes override account assignments.
  const providerProxyMode = document.querySelector('#provider-proxy-mode');
  const providerProxyPool = document.querySelector('#provider-proxy-pool');
  const saveProviderProxy = document.querySelector('#btn-save-provider-proxy');
  if (providerProxyMode && providerProxyPool) {
    providerProxyMode.onchange = () => {
      providerProxyPool.style.display = providerProxyMode.value === 'fixed' ? '' : 'none';
    };
  }
  if (saveProviderProxy && providerProxyMode && providerProxyPool) {
    saveProviderProxy.onclick = async () => {
      saveProviderProxy.disabled = true;
      const originalText = saveProviderProxy.textContent;
      saveProviderProxy.textContent = 'Saving...';
      try {
        const curSettings = await request('/api/settings');
        const currentStrategies = curSettings.providerStrategies || {};
        const override = { ...(currentStrategies[provId] || {}) };
        const mode = providerProxyMode.value;
        delete override.rotateStrategy;
        delete override.proxyPoolId;
        if (mode === 'fixed') {
          if (providerProxyPool.value === '__none__') throw new Error('Select an active proxy pool first');
          override.proxyPoolId = providerProxyPool.value;
        } else if (mode === 'round-robin' || mode === 'random') {
          override.rotateStrategy = mode;
        }
        const updated = { ...currentStrategies };
        if (Object.keys(override).length === 0) delete updated[provId];
        else updated[provId] = override;
        const response = await fetch(`${apiBase}/api/settings`, {
          method: 'PUT',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ ...curSettings, providerStrategies: updated })
        });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        showToast(`Provider proxy mode saved: ${mode}`, 'success');
        await refresh();
      } catch (err) {
        showToast(`Provider proxy update failed: ${err.message}`, 'error');
      } finally {
        saveProviderProxy.disabled = false;
        saveProviderProxy.textContent = originalText;
      }
    };
  }
  // Save Free Node Proxy Settings (OpenCode Zen / Free Providers)
  const saveFreeProxyBtn = document.querySelector('#btn-save-free-proxy');
  const freeProxySelect = document.querySelector('#free-node-proxy-select');
  const freeRotateSelect = document.querySelector('#free-node-rotate-select');
  const freeExplNote = document.querySelector('#free-proxy-explanation-note');
  const freeStatusEl = document.querySelector('#free-proxy-save-status');

  if (freeRotateSelect && freeProxySelect && freeExplNote) {
    freeRotateSelect.onchange = () => {
      const isRot = freeRotateSelect.value !== 'none';
      freeProxySelect.disabled = isRot;
      freeProxySelect.style.opacity = isRot ? '0.45' : '1';
      freeProxySelect.style.cursor = isRot ? 'not-allowed' : 'default';
      if (isRot) {
        freeExplNote.textContent = `🔄 Dynamic rotation is ACTIVE: Requests cycle across all active proxy pools. The single pool selector above is bypassed.`;
      } else {
        const isDirect = freeProxySelect.value === '__none__';
        freeExplNote.textContent = isDirect 
          ? `🔗 Requests connect directly from your machine's local IP.` 
          : `🔗 Requests route through the single fixed proxy pool selected above.`;
      }
    };
  }
  if (saveFreeProxyBtn && freeProxySelect && freeRotateSelect) {
    saveFreeProxyBtn.onclick = async () => {
      saveFreeProxyBtn.disabled = true;
      const origText = saveFreeProxyBtn.innerHTML;
      saveFreeProxyBtn.innerHTML = '<span class="spinner-icon"></span> Saving...';
      if (freeStatusEl) freeStatusEl.textContent = '';
      try {
        const curSettings = await request('/api/settings');
        const currentStrategies = curSettings.providerStrategies || {};
        const override = { ...(currentStrategies[provId] || {}) };

        const poolId = freeProxySelect.value;
        const rotateStrat = freeRotateSelect.value;

        if (poolId === '__none__') delete override.proxyPoolId;
        else override.proxyPoolId = poolId;

        if (rotateStrat === 'none') delete override.rotateStrategy;
        else override.rotateStrategy = rotateStrat;

        const updated = { ...currentStrategies };
        if (Object.keys(override).length === 0) {
          delete updated[provId];
        } else {
          updated[provId] = override;
        }
        await request('/api/settings', {
          method: 'PUT',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ ...curSettings, providerStrategies: updated })
        });
        showToast(`Proxy settings for ${meta.name} saved!`, 'success');
        if (freeStatusEl) freeStatusEl.textContent = '✓ Saved';
        setTimeout(() => { if (freeStatusEl) freeStatusEl.textContent = ''; }, 2000);
      } catch (err) {
        showToast(`Save failed: ${err.message}`, 'error');
      } finally {
        saveFreeProxyBtn.disabled = false;
        saveFreeProxyBtn.innerHTML = origText;
      }
    };
  }

  // Delete Provider Node Action (for OpenAI / Anthropic Compatible Nodes)
  const deleteNodeBtn = document.querySelector('#btn-delete-provider-node');
  if (deleteNodeBtn) {
    deleteNodeBtn.onclick = async () => {
      const confirmed = await showConfirmModal({
        title: 'Delete Provider Node',
        kicker: `DELETE NODE / ${meta.name.toUpperCase()}`,
        message: `Are you sure you want to delete "${meta.name}" (${meta.alias}/)? All of its accounts and stored API keys will be removed. Aliases that point to it will stop working. This cannot be undone.`,
        confirmText: 'Delete Node',
        danger: true
      });
      if (!confirmed) return;
      deleteNodeBtn.disabled = true;
      try {
        const res = await fetch(`${apiBase}/api/provider-nodes/${encodeURIComponent(provId)}`, {
          method: 'DELETE',
          headers: getHeaders()
        });
        if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
        showToast(`Provider node "${meta.name}" deleted`, 'info');
        setView('providers');
      } catch (err) {
        showToast(`Failed to delete node: ${err.message}`, 'error');
        deleteNodeBtn.disabled = false;
      }
    };
  }
}

// ─────────────────────────────────────────────────────────────
// 4. PROVIDER-NATIVE CONNECTION POP-UP MODAL
// ─────────────────────────────────────────────────────────────
function providerConnectionModal(presetProviderId = 'antigravity', customNodeMeta = null) {
  let meta = customNodeMeta || KNOWN_PROVIDER_CATALOG.find((p) => p.id === presetProviderId);
  const isCustomNode = presetProviderId.startsWith('openai-compatible') || presetProviderId.startsWith('anthropic-compatible') || (meta && meta.category === 'custom');
  if (!meta) {
    meta = {
      id: presetProviderId,
      name: presetProviderId,
      authType: 'apikey',
      icon: '🔌',
      category: isCustomNode ? 'custom' : 'apikey'
    };
  }
  const authType = meta.authType || 'apikey';
  const hasApiTabs = authType === 'apikey' && !['azure', 'cloudflare', 'cookie', 'deepseek-web', 'custom-embedding'].includes(authType) && !['azure', 'cloudflare-ai', 'iflow', 'grok-web', 'deepseek-web', 'custom-embedding'].includes(meta.id);
  const hasOAuthTabs = authType === 'oauth' && ['antigravity', 'codex', 'github', 'claude', 'kiro', 'zcode'].includes(meta.id);
  const firstOAuthLabel = meta.id === 'zcode' ? 'Auto Device Flow' : 'Token / Auth JSON';
  const secondOAuthLabel = meta.id === 'zcode' ? 'Manual Plan JWT' : (meta.id === 'github' || meta.id === 'codex' || meta.id === 'kiro' ? 'OAuth Flow' : 'OAuth Device Flow');
  const firstOAuthTab = meta.id === 'zcode' ? 'zcode-device' : 'import-token';
  const secondOAuthTab = meta.id === 'zcode' ? 'zcode-manual' : 'oauth-flow';
  const authBadgeText = isCustomNode ? 'Custom node' : sentenceCase(authType);

  return `
    <form class="prov-modal-card provider-account-form" id="provider-account-form" data-provider-id="${escapeHtml(meta.id)}" data-auth-type="${escapeHtml(authType)}" role="dialog" aria-modal="true" aria-labelledby="prov-modal-title">
      <div class="prov-modal-head">
        <div class="prov-modal-identity">
          <div class="prov-modal-icon-box">${renderProviderIcon(meta.id, meta.icon)}</div>
          <div style="min-width:0;">
            <div class="alias-modal-title-row">
              <span class="kicker" style="color:var(--lime);">Add account</span>
              <span class="table-badge active">${escapeHtml(authBadgeText)}</span>
            </div>
            <h2 id="prov-modal-title">${isCustomNode ? `Add API Key · ${escapeHtml(meta.name)}` : `Connect ${escapeHtml(meta.name)}`}</h2>
          </div>
        </div>
        <div class="prov-modal-head-actions">
          <button class="alias-modal-close" type="button" id="btn-close-provider-modal" aria-label="Close modal">&times;</button>
        </div>
      </div>

      ${(hasApiTabs || hasOAuthTabs) ? `
        <div class="prov-modal-subbar">
          <div class="prov-mode-tabs">
            ${hasApiTabs ? `
              ${meta.id === 'freepi' ? `
                <button type="button" class="mode-tab active" data-tab="freepi-oauth">Browser OAuth</button>
                <button type="button" class="mode-tab" data-tab="single">Single JWT</button>
                <button type="button" class="mode-tab" data-tab="bulk">Bulk Import</button>
              ` : `
                <button type="button" class="mode-tab active" data-tab="single">Single Key</button>
                <button type="button" class="mode-tab" data-tab="bulk">Bulk Import</button>
              `}
            ` : `
              <button type="button" class="mode-tab active" data-tab="${firstOAuthTab}">${firstOAuthLabel}</button>
              <button type="button" class="mode-tab" data-tab="${secondOAuthTab}">${secondOAuthLabel}</button>
            `}
          </div>
          <span class="ui-mono-muted">Stored encrypted in local SQLite</span>
        </div>
      ` : ''}

      <div class="prov-modal-body">
        <!-- 1. GOOGLE CLOUD / ANTIGRAVITY -->
        ${meta.id === 'antigravity' ? `
          <div id="tab-pane-import-token" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:var(--lime);">
              <strong>Google Cloud Code / Antigravity Credentials</strong>
              <p>Paste <code>application_default_credentials.json</code>, token dari <code>gcloud auth print-access-token</code>, atau raw access token (<code>ya29...</code>).</p>
            </div>
            <label>
              OAuth Access Token / Auth JSON Content
              <textarea name="oauthToken" id="antigravity-json-input" rows="5" placeholder='{\n  "client_id": "...",\n  "client_secret": "...",\n  "refresh_token": "1//...",\n  "type": "authorized_user"\n}' required></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Account Name
                <input name="name" id="antigravity-name-input" value="Antigravity Account" />
              </label>
              <label>
                Account Email (Optional)
                <input type="email" name="email" id="antigravity-email-input" placeholder="developer@gmail.com" />
              </label>
            </div>
          </div>

          <div id="tab-pane-oauth-flow" class="tab-pane hidden">
            <div class="prov-flow-card">
              <h3>Google Cloud OAuth Code Flow</h3>
              <p>Buka halaman otorisasi Google dengan Client ID Antigravity resmi, lalu salin Authorization Code atau callback URL ke bawah.</p>
              <div class="prov-flow-actions">
                <button type="button" class="solid-button" id="btn-start-google-oauth">Buka Halaman OAuth</button>
                <button type="button" class="secondary-button" id="btn-copy-google-oauth">Salin Link OAuth</button>
              </div>
              <label>
                Authorization Code / Callback URL
                <input type="text" id="antigravity-auth-code-input" placeholder="Paste kode (4/0A...) atau callback URL..." />
              </label>
              <div class="prov-flow-actions">
                <button type="button" class="secondary-button" id="btn-exchange-antigravity-code">Exchange Code &amp; Hubungkan Akun</button>
                <span id="antigravity-exchange-status" style="font-size:12px; color:var(--lime);"></span>
              </div>
            </div>
          </div>
        ` : ''}

        <!-- 2. OPENAI CODEX -->
        ${meta.id === 'codex' ? `
          <div id="tab-pane-import-token" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:var(--emerald);">
              <strong>OpenAI Codex OAuth / Auth JSON</strong>
              <p>Paste <code>~/.codex/auth.json</code>, refresh/access token OpenAI Codex, atau multi-baris token (otomatis bulk import jika &gt; 1 baris).</p>
            </div>
            <label>
              Codex Auth JSON / Access Token(s)
              <textarea name="oauthToken" id="codex-token-input" rows="5" placeholder='Paste {"tokens": {"access_token": "...", "refresh_token": "..."}} atau 1 token per baris...' required></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Account Name
                <input name="name" value="Codex Account" />
              </label>
              <label>
                Account Email (Optional)
                <input type="email" name="email" placeholder="developer@openai.com" />
              </label>
            </div>
          </div>

          <div id="tab-pane-oauth-flow" class="tab-pane hidden">
            <div class="prov-flow-card">
              <h3>OpenAI Codex OAuth PKCE Flow</h3>
              <p>Buka halaman login resmi OpenAI (<code>auth.openai.com</code>), lalu tempel callback URL / authorization code di bawah.</p>
              <div class="prov-flow-actions">
                <button type="button" class="solid-button" id="btn-start-codex-oauth">Buka Login OpenAI</button>
                <button type="button" class="secondary-button" id="btn-copy-codex-oauth">Salin Link OAuth</button>
                <button type="button" class="secondary-button" id="btn-copy-codex-verifier">Salin PKCE Verifier</button>
              </div>
              <label>
                Authorization Code / Callback URL
                <input type="text" id="codex-auth-code-input" placeholder="Paste callback URL atau authorization code..." />
              </label>
              <label>
                PKCE Verifier (Otomatis terisi untuk tab ini)
                <input type="text" id="codex-code-verifier-input" placeholder="Opsional jika approve di browser/tab yang sama" />
              </label>
              <div class="prov-flow-actions">
                <button type="button" class="secondary-button" id="btn-exchange-codex-code">Exchange Code &amp; Hubungkan Codex</button>
                <span id="codex-exchange-status" style="font-size:12px; color:var(--lime);"></span>
              </div>
            </div>
          </div>
        ` : ''}

        <!-- 3. GITHUB COPILOT -->
        ${meta.id === 'github' ? `
          <div id="tab-pane-import-token" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:#63a4ff;">
              <strong>GitHub Copilot OAuth Token</strong>
              <p>Paste token GitHub Copilot (<code>ghu_...</code> / <code>gho_...</code>) atau JSON yang berisi <code>accessToken</code>.</p>
            </div>
            <label>
              GitHub Copilot Token / Auth JSON
              <textarea name="oauthToken" rows="4" placeholder="ghu_1234567890abcdef..." required></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Account Name
                <input name="name" value="GitHub Copilot Account" />
              </label>
              <label>
                GitHub Username / Email (Optional)
                <input name="email" placeholder="octocat@github.com" />
              </label>
            </div>
          </div>

          <div id="tab-pane-oauth-flow" class="tab-pane hidden">
            <div class="prov-flow-card">
              <h3>GitHub Device Code Flow</h3>
              <p>Hubungkan akun GitHub Copilot secara instan via Device Authorization tanpa menyalin token manual.</p>
              <div class="prov-flow-actions">
                <button type="button" class="solid-button" id="btn-start-github-device">Mulai GitHub Device Flow</button>
              </div>
              <div id="github-device-status-box" class="prov-steps-guide hidden">
                <div style="margin-bottom:8px;">1. Masukkan kode otorisasi berikut di GitHub:</div>
                <div class="prov-flow-actions" style="margin-bottom:10px;">
                  <code id="github-user-code" style="font-size:16px; font-weight:700; color:var(--accent-text); background:var(--surface-input); padding:6px 12px; border-radius:7px; border:1px solid var(--line);">----</code>
                  <button type="button" class="secondary-button" id="btn-copy-github-code">Copy Kode</button>
                  <a href="https://github.com/login/device" target="_blank" rel="noopener noreferrer" class="solid-button" style="text-decoration:none; padding:6px 12px; font-size:12px;">Buka github.com/login/device</a>
                </div>
                <p id="github-poll-status" style="margin:0; font-size:12px; color:var(--muted);">Menunggu konfirmasi di GitHub...</p>
              </div>
            </div>
          </div>
        ` : ''}

        <!-- 4. CLAUDE CODE (OAUTH) -->
        ${meta.id === 'claude' ? `
          <div id="tab-pane-import-token" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:#d97757;">
              <strong>Claude Code OAuth Token</strong>
              <p>Paste session token (<code>sk-ant-oat01-...</code> / <code>sk-ant-sid01-...</code>) atau JSON kredensial dari Anthropic.</p>
            </div>
            <label>
              OAuth Code / Session Token
              <textarea name="oauthToken" rows="4" placeholder="Paste Claude Code access token atau JSON..." required></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Account Name
                <input name="name" value="Claude Code Account" />
              </label>
              <label>
                Account Email (Optional)
                <input type="email" name="email" placeholder="developer@anthropic.com" />
              </label>
            </div>
          </div>

          <div id="tab-pane-oauth-flow" class="tab-pane hidden">
            <div class="prov-flow-card">
              <h3>Anthropic Claude Code PKCE Flow</h3>
              <p>Buka halaman izin Claude AI, lalu salin Authorization Code yang muncul.</p>
              <div class="prov-flow-actions">
                <button type="button" class="solid-button" id="btn-start-claude-oauth">Buka Halaman OAuth</button>
                <button type="button" class="secondary-button" id="btn-copy-claude-oauth">Salin Link OAuth</button>
                <button type="button" class="secondary-button" id="btn-copy-claude-verifier">Salin PKCE Verifier</button>
              </div>
              <label>
                Authorization Code
                <input type="text" id="claude-auth-code-input" placeholder="Paste kode otorisasi dari Claude AI..." />
              </label>
              <label>
                PKCE Verifier (wajib jika approve di browser/device lain)
                <input type="text" id="claude-code-verifier-input" placeholder="Opsional jika menggunakan tab ini" />
              </label>
              <div class="prov-flow-actions">
                <button type="button" class="secondary-button" id="btn-exchange-claude-code">Exchange Code &amp; Hubungkan Akun</button>
                <span id="claude-exchange-status" style="font-size:12px; color:var(--lime);"></span>
              </div>
            </div>
          </div>
        ` : ''}

        <!-- 5. KIRO IDE (TOKEN + SOCIAL PKCE) -->
        ${meta.id === 'kiro' ? `
          <div id="tab-pane-import-token" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:#a855f7;">
              <strong>Kiro IDE Access Token / Auth JSON</strong>
              <p>Paste Kiro OAuth access token atau JSON kredensial AWS/Kiro, atau gunakan tab <strong>OAuth Flow</strong> untuk login Google / GitHub.</p>
            </div>
            <label>
              OAuth Token / Auth JSON Content
              <textarea name="oauthToken" rows="4" placeholder="Paste access_token or full Kiro auth JSON here..." required></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Connection Name
                <input name="name" value="Kiro IDE Account" />
              </label>
              <label>
                Account Email (Optional)
                <input type="email" name="email" placeholder="developer@domain.com" />
              </label>
            </div>
          </div>

          <div id="tab-pane-oauth-flow" class="tab-pane hidden">
            <div class="prov-flow-card">
              <h3>Kiro Social OAuth (Google / GitHub)</h3>
              <p>Generate link login Kiro Cognito PKCE via Google atau GitHub, lalu tempel kode/redirect URL <code>kiro://oauth?code=...</code>.</p>
              <div class="prov-flow-actions">
                <button type="button" class="solid-button" id="btn-start-kiro-google">Login via Google</button>
                <button type="button" class="secondary-button" id="btn-start-kiro-github">Login via GitHub</button>
              </div>
              <label>
                Authorization Code / kiro:// Callback URL
                <input type="text" id="kiro-auth-code-input" placeholder="Paste code atau kiro://oauth?code=..." />
              </label>
              <div class="prov-flow-actions">
                <button type="button" class="secondary-button" id="btn-exchange-kiro-code">Exchange Code &amp; Hubungkan Kiro</button>
                <span id="kiro-exchange-status" style="font-size:12px; color:var(--lime);"></span>
              </div>
            </div>
          </div>
        ` : ''}

        <!-- 6. CURSOR IDE -->
        ${meta.id === 'cursor' ? `
          <div class="prov-hero-banner" style="--accent-color:#a855f7;">
            <strong>Cursor IDE Session Import</strong>
            <p>Auto-detect kredensial langsung dari instalasi lokal Cursor IDE (<code>state.vscdb</code>) atau isi Access Token &amp; Machine ID manual.</p>
          </div>
          <div class="prov-flow-card">
            <div class="prov-flow-actions">
              <button type="button" class="solid-button" id="btn-auto-detect-cursor">Auto-Detect dari Cursor Lokal</button>
              <span id="cursor-detect-status" style="font-size:12px; color:var(--muted);"></span>
            </div>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Cursor Access Token
              <input type="password" name="apiKey" id="cursor-token-input" placeholder="workos_... or cursor jwt token" required />
            </label>
            <label>
              Machine ID (machineId)
              <input name="machineId" id="cursor-machine-input" placeholder="e.g. 1a2b3c4d5e6f..." required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="Cursor IDE Account" />
            </label>
            <label>
              Priority
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 7. COOKIE / WEB SSO PROVIDERS (iFlow, Grok Web) -->
        ${(authType === 'cookie' && meta.id !== 'deepseek-web') ? `
          <div class="prov-hero-banner" style="--accent-color:#eab308;">
            <strong>${escapeHtml(meta.name)} Browser Session Cookie</strong>
            <p>${meta.id === 'grok-web'
              ? 'Buka grok.com &rarr; DevTools (F12) &rarr; Application &rarr; Cookies &rarr; salin header cookie (<code>sso=...; sso-rw=...</code>).'
              : 'Open DevTools (F12) &rarr; Application &rarr; Cookies &rarr; Copy the session cookie (<code>sso=...</code>).'}</p>
          </div>
          <label>
            Session Cookie String
            <textarea name="sessionCookie" rows="3" placeholder="${meta.id === 'grok-web' ? 'sso=...; sso-rw=...' : 'sso=eyJhbGciOi...'}" required></textarea>
          </label>
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="${escapeHtml(meta.name)} Account" />
            </label>
            <label>
              Account Email / ID (Optional)
              <input name="email" placeholder="user@domain.com" />
            </label>
          </div>
        ` : ''}

        <!-- 8. LOCAL & NO-AUTH PROVIDERS (Ollama, LM Studio, vLLM) -->
        ${authType === 'noauth' ? `
          <div class="prov-hero-banner" style="--accent-color:var(--lime);">
            <strong>Local Inference Engine</strong>
            <p>Menghubungkan langsung ke endpoint model lokal tanpa API key.</p>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="${escapeHtml(meta.name)} Node" />
            </label>
            <label>
              Host Base URL
              <input name="baseUrl" value="${escapeHtml(meta.defaultUrl || 'http://localhost:11434')}" placeholder="http://localhost:11434" required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Custom Models (Optional, comma-separated)
              <input name="customModels" placeholder="e.g. qwen3.5, deepseek-r1:14b" />
            </label>
            <label>
              Priority (1 = Highest)
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 9. FREE 1-CLICK ENDPOINTS -->
        ${authType === 'free' ? `
          <div class="prov-hero-banner" style="--accent-color:var(--lime);">
            <strong>Free Community Endpoint</strong>
            <p>Provider ini tidak memerlukan subscription atau API key pribadi. Klik Save untuk mengaktifkan node publik.</p>
          </div>
          <input type="hidden" name="name" value="${escapeHtml(meta.name)} Free Node" />
          <input type="hidden" name="apiKey" value="public" />
          <input type="hidden" name="priority" value="10" />
        ` : ''}

        <!-- 10. AZURE OPENAI -->
        ${authType === 'azure' ? `
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="Azure OpenAI Account" />
            </label>
            <label>
              Azure Resource Endpoint
              <input name="azureEndpoint" placeholder="https://your-resource.openai.azure.com/" required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Azure API Key
              <input type="password" name="apiKey" placeholder="Azure Resource API Key" required />
            </label>
            <label>
              API Version
              <input name="apiVersion" value="2025-04-01-preview" required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Deployment Name (Model route)
              <input name="deployment" placeholder="e.g. gpt-5.4" required />
            </label>
            <label>
              Priority
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 11. CLOUDFLARE WORKERS AI -->
        ${authType === 'cloudflare' ? `
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="Cloudflare AI Account" />
            </label>
            <label>
              Cloudflare Account ID
              <input name="accountId" placeholder="32-char hexadecimal ID" required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              API Token
              <input type="password" name="apiKey" placeholder="Cloudflare API Token" required />
            </label>
            <label>
              Priority
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 12. CUSTOM COMPATIBLE -->
        ${(authType === 'custom-openai' || authType === 'custom-anthropic') ? `
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="Custom ${escapeHtml(meta.name)} Node" />
            </label>
            <label>
              Base URL
              <input name="baseUrl" placeholder="https://api.example.com/v1" required />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              API Key / Bearer Token (Optional)
              <input type="password" name="apiKey" placeholder="Leave empty if open endpoint" />
            </label>
            <label>
              Default Model
              <input name="defaultModel" placeholder="e.g. custom-model-1" />
            </label>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Custom Models (comma-separated)
              <input name="customModels" placeholder="e.g. model-a, model-b" />
            </label>
            <label>
              Priority
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 13. CLINE / CLINEPASS OAUTH -->
        ${(meta.id === 'cline' || meta.id === 'clinepass') ? `
          <div class="prov-hero-banner" style="--accent-color:#5b9bd5;">
            <strong>${escapeHtml(meta.name)} OAuth</strong>
            <p>Buka halaman login Cline, lalu salin callback URL atau authorization code yang dikembalikan.</p>
          </div>
          <div class="prov-flow-actions">
            <button type="button" class="solid-button" id="btn-start-cline-oauth">Buka Login Cline</button>
            <button type="button" class="secondary-button" id="btn-copy-cline-oauth">Salin Link OAuth</button>
          </div>
          <label>
            Authorization Code / Callback URL
            <textarea id="cline-auth-code-input" rows="4" placeholder="Paste code atau callback URL dari Cline..." required></textarea>
          </label>
          <div class="prov-modal-grid-2">
            <label>
              Account Name
              <input name="name" value="${escapeHtml(meta.name)} Account" />
            </label>
            <label>
              Account Email (Optional)
              <input type="email" name="email" placeholder="developer@example.com" />
            </label>
          </div>
          <div class="prov-flow-actions">
            <button type="button" class="secondary-button" id="btn-exchange-cline-code">Exchange Code &amp; Hubungkan Akun</button>
            <span id="cline-exchange-status" style="font-size:12px; color:var(--lime);"></span>
          </div>
        ` : ''}

        <!-- 14. GROK CLI DEVICE FLOW -->
        ${meta.id === 'grok-cli' ? `
          <div class="prov-hero-banner" style="--accent-color:var(--accent);">
            <strong>Grok CLI / Grok Build Device OAuth</strong>
            <p>Login menggunakan device code xAI. Akun akan tersimpan otomatis setelah otorisasi selesai.</p>
          </div>
          <div class="prov-flow-card">
            <div class="prov-flow-actions">
              <button type="button" class="solid-button" id="btn-start-grok-device">Mulai Device Login</button>
            </div>
            <div id="grok-device-details" class="prov-steps-guide hidden">
              <p id="grok-device-status" style="font-size:12px; margin:0 0 8px; color:var(--lime);"></p>
              <p id="grok-device-code" style="font-family:var(--mono); font-size:15px; letter-spacing:2px; margin:0 0 8px; color:var(--text-bright);"></p>
              <button type="button" class="secondary-button" id="btn-open-grok-device">Buka Halaman Verifikasi</button>
            </div>
          </div>
          <div class="prov-modal-grid-2">
            <label>
              Account Name (Optional)
              <input name="name" value="Grok CLI Account" />
            </label>
            <label>
              Priority (1 = Highest)
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 15. ZCODE OAUTH DEVICE + MANUAL JWT -->
        ${meta.id === 'zcode' ? `
          <div id="tab-pane-zcode-device" class="tab-pane active" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:#818cf8;">
              <strong>ZCode (Z.ai) Device Authorization</strong>
              <p>Link verifikasi dibuat otomatis. Salin link di bawah dan selesaikan login Z.ai di browser yang sudah login.</p>
            </div>
            <div id="zcode-device-details" class="prov-flow-card">
              <div style="display:flex; justify-content:space-between; align-items:center; gap:8px; flex-wrap:wrap;">
                <span id="zcode-status-pill" style="font-size:12px; font-weight:600; color:var(--lime);">Menyiapkan link verifikasi...</span>
                <button type="button" class="secondary-button" id="btn-start-zcode-device">Generate Ulang Link</button>
              </div>
              <label>
                Link Verifikasi Z.ai
                <div class="ui-row">
                  <input type="text" readonly id="zcode-verification-url-input" value="Menghubungkan ke Z.ai..." onclick="this.select()" style="flex:1;" />
                  <button type="button" class="solid-button" id="btn-copy-zcode-url" style="white-space:nowrap;" disabled>Salin Link</button>
                </div>
              </label>
              <div class="prov-flow-actions">
                <a href="#" target="_blank" rel="noopener noreferrer" id="zcode-direct-link" class="secondary-button" style="display:none; text-decoration:none;">Buka di Tab Baru &rarr;</a>
                <span id="zcode-poll-live-indicator" class="ui-text-accent" style="font-size:12px;">Menunggu otorisasi...</span>
              </div>
            </div>
            <div class="prov-modal-grid-2">
              <label>
                Account Name (Optional)
                <input name="name" value="ZCode Account" />
              </label>
              <label>
                Priority (1 = Highest)
                <input type="number" name="priority" value="10" min="1" max="100" />
              </label>
            </div>
          </div>

          <div id="tab-pane-zcode-manual" class="tab-pane hidden" style="display:grid; gap:12px;">
            <div class="prov-hero-banner" style="--accent-color:var(--accent);">
              <strong>Manual ZCode Plan JWT / Token</strong>
              <p>Jika Anda sudah memiliki Plan JWT atau Token dari Z.ai CLI / DevTools, tempel langsung di bawah.</p>
            </div>
            <label>
              ZCode Plan JWT / Access Token
              <textarea name="zcodeManualToken" id="zcode-manual-token-input" rows="4" placeholder="Paste Plan JWT (eyJ...) atau auth JSON..."></textarea>
            </label>
            <div class="prov-modal-grid-2">
              <label>
                Account Name
                <input name="manualName" value="ZCode Account" />
              </label>
              <label>
                Priority (1 = Highest)
                <input type="number" name="manualPriority" value="10" min="1" max="100" />
              </label>
            </div>
          </div>
        ` : ''}

        <!-- 16. OTHER OAUTH PROVIDERS (Qoder, Windsurf, Trae, Devin, Kimi, Zed) -->
        ${(authType === 'oauth' && !['antigravity', 'codex', 'github', 'claude', 'kiro', 'cursor', 'cline', 'clinepass', 'grok-cli', 'zcode'].includes(meta.id)) ? `
          <div class="prov-hero-banner" style="--accent-color:var(--lime);">
            <strong>${escapeHtml(meta.name)} Token / Session Import</strong>
            <p>Paste the OAuth Access Token, Session Key, or JSON configuration.</p>
          </div>
          <label>
            OAuth Token / Auth JSON Content
            <textarea name="oauthToken" rows="4" placeholder="Paste access_token or full auth JSON here..." required></textarea>
          </label>
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" value="${escapeHtml(meta.name)} Account" />
            </label>
            <label>
              Account Email (Optional)
              <input type="email" name="email" placeholder="developer@domain.com" />
            </label>
          </div>
        ` : ''}

        <!-- 17. DEEPSEEK WEB -->
        ${meta.id === 'deepseek-web' ? `
          <div class="prov-hero-banner" style="--accent-color:var(--accent);">
            <strong>DeepSeek Web Browser Session (Tanpa API Key)</strong>
            <p>Menggunakan <code>userToken</code> dari <a href="https://chat.deepseek.com" target="_blank" rel="noopener noreferrer">chat.deepseek.com</a> dengan PoW bawaan.</p>
          </div>
          <div class="prov-steps-guide">
            <strong style="color:var(--text-bright);">Cara mengambil userToken:</strong><br />
            1. Login ke <a href="https://chat.deepseek.com" target="_blank" rel="noopener noreferrer">chat.deepseek.com</a><br />
            2. Tekan <code>F12</code> &rarr; <strong>Application</strong> &rarr; <strong>Local Storage</strong> &rarr; <code>https://chat.deepseek.com</code><br />
            3. Salin nilai item <code>userToken</code> (teks JWT atau <code>{"value":"..."}</code>)
          </div>
          <label>
            DeepSeek userToken *
            <textarea name="deepseekUserToken" id="deepseek-usertoken-input" rows="3" placeholder='{"value":"eyJhbGciOi..."} atau eyJhbGciOi...' required></textarea>
          </label>
          <label>
            Browser Cookie (Opsional, untuk WAF / Cloudflare)
            <textarea name="deepseekCookie" id="deepseek-cookie-input" rows="2" placeholder='ds_session_id=...; aws-waf-token=...'></textarea>
          </label>
          <div class="prov-modal-grid-2">
            <label>
              Connection Name
              <input name="name" id="deepseek-name-input" value="DeepSeek Web Account" />
            </label>
            <label>
              Priority (1 = Highest)
              <input type="number" name="priority" value="10" min="1" max="100" />
            </label>
          </div>
        ` : ''}

        <!-- 18. STANDARD & CUSTOM COMPATIBLE API KEY FORM -->
        ${hasApiTabs ? `
          ${meta.id === 'freepi' ? `
            <div id="tab-pane-freepi-oauth" class="tab-pane active" style="display:grid; gap:12px;">
              <div class="prov-hero-banner" style="--accent-color:var(--accent);">
                <strong>FreePi Browser OAuth (Temp Mail / Email / GitHub)</strong>
                <p>Login lewat halaman <code>freepi.ai</code> di browser. Setelah disetujui, session JWT otomatis tersimpan sebagai koneksi FreePi di Zyrouter.</p>
              </div>
              <div id="freepi-oauth-details" class="prov-flow-card">
                <div style="display:flex; align-items:center; justify-content:space-between; gap:8px;">
                  <span id="freepi-status-pill" style="font-size:12px; font-weight:600; color:var(--lime);">Menyiapkan link login FreePi...</span>
                  <button type="button" class="secondary-button" id="btn-start-freepi-oauth">Generate Ulang Link</button>
                </div>
                <div style="margin-top:8px;">
                  <label style="font-size:12px; color:var(--text-secondary);">Confirm Code: <strong id="freepi-confirm-code" class="ui-mono-muted">--</strong></label>
                  <div style="display:flex; gap:6px; margin-top:4px;">
                    <input type="text" readonly id="freepi-verification-url-input" value="Menghubungkan ke api.freepi.ai..." onclick="this.select()" style="flex:1;" />
                    <button type="button" class="solid-button" id="btn-copy-freepi-url" style="white-space:nowrap;" disabled>Salin Link</button>
                  </div>
                </div>
                <div style="display:flex; align-items:center; justify-content:space-between; margin-top:10px;">
                  <a href="#" target="_blank" rel="noopener noreferrer" id="freepi-direct-link" class="secondary-button" style="display:none; text-decoration:none;">Buka di Tab Baru &rarr;</a>
                  <span id="freepi-poll-live-indicator" class="ui-text-accent" style="font-size:12px;">Menunggu otorisasi...</span>
                </div>
              </div>
            </div>
          ` : ''}
          <div id="tab-single-key-content" class="tab-pane ${meta.id === 'freepi' ? 'hidden' : 'active'}" style="display:grid; gap:12px;">
            ${meta.id === 'freepi' ? `
              <div class="prov-hero-banner" style="--accent-color:var(--accent);">
                <strong>FreePi Session JWT (free-pi-cli)</strong>
                <p>Salin <code>token</code> dari <code>~/.free-pi/agent/credentials.json</code>. FreePi memakai katalog model lokal (tanpa <code>/v1/models</code>), meniadakan <code>x-session-id</code>, dan memverifikasi model upstream terhadap silent-fallback.</p>
              </div>
            ` : ''}
            <div class="prov-modal-grid-2">
              <label>
                Key Name / Label
                <input name="name" value="Primary ${escapeHtml(meta.name)} Key" />
              </label>
              <label>
                ${meta.id === 'freepi' ? 'FreePi Session JWT' : 'API Key'}
                <input type="password" name="apiKey" placeholder="${escapeHtml(meta.keyPlaceholder || 'sk-...')}" required />
              </label>
            </div>
            ${!isCustomNode ? `
              <div class="prov-modal-grid-2">
                <label>
                  Base URL Override (Optional)
                  <input name="baseUrl" placeholder="Leave empty for official endpoint" />
                </label>
                <label>
                  Priority (1 = Highest)
                  <input type="number" name="priority" value="10" min="1" max="100" />
                </label>
              </div>
              ${meta.id === 'mistral' ? `
                <div class="prov-modal-grid-2">
                  <label>
                    Mistral Quota Pool Mode
                    <select name="poolMode">
                      <option value="vibe,apikey" selected>Vibe $300 → API $30 Fallback (Recommended)</option>
                      <option value="vibe">Vibe $300 Only (Never Use Studio/API)</option>
                      <option value="apikey">API / Studio $30 Only (Standard)</option>
                    </select>
                  </label>
                  <label>
                    Account Email (Optional)
                    <input type="email" name="email" placeholder="account@domain.com" />
                  </label>
                </div>
              ` : meta.id === 'freepi' ? `
                <div class="prov-modal-grid-2">
                  <label>
                    Client Version Header (Optional)
                    <input name="clientVersion" placeholder="0.6.28" />
                  </label>
                  <label>
                    Account Email / Handle (Optional)
                    <input type="email" name="email" placeholder="handle@example.com" />
                  </label>
                </div>
              ` : `
                <label>
                  Account Email (Optional)
                  <input type="email" name="email" placeholder="account@domain.com" />
                </label>
              `}
            ` : `
              <label>
                Priority (1 = Highest)
                <input type="number" name="priority" value="10" min="1" max="100" />
              </label>
            `}
          </div>

          <div id="tab-bulk-key-content" class="tab-pane hidden">
            <label>
              Bulk Key Paste (Format: <code>name|key</code> or <code>key</code> per line)
              <textarea name="bulkKeys" rows="6" placeholder="Key1|sk-proj-123456\nKey2|sk-proj-789012\nsk-proj-only-auto-named"></textarea>
            </label>
          </div>
        ` : ''}
      </div>

      <div class="prov-modal-footer">
        <p class="form-error" role="alert" style="margin:0; flex:1;"></p>
        <div style="display:flex; gap:8px; flex-shrink:0;">
          <button class="cancel-button" type="button" id="btn-cancel-provider-modal">Cancel</button>
          <button class="solid-button" type="submit">Save Account</button>
        </div>
      </div>
    </form>
  `;
}

async function openProviderModal(provId = 'antigravity') {
  document.querySelector('#provider-modal-overlay')?.remove();

  let customNodeMeta = null;
  if (provId.startsWith('openai-compatible') || provId.startsWith('anthropic-compatible')) {
    try {
      const nodesData = await fetchProviderNodes();
      const node = (nodesData.nodes || []).find((n) => n.id === provId);
      if (node) {
        customNodeMeta = {
          id: node.id,
          name: node.name || (node.type === 'anthropic-compatible' ? 'Anthropic Compatible' : 'OpenAI Compatible'),
          desc: node.baseUrl || 'Custom Endpoint',
          icon: node.type === 'anthropic-compatible' ? '🎭' : '🔌',
          category: 'custom',
          authType: 'apikey'
        };
      }
    } catch {}
  }

  const backdrop = document.createElement('div');
  backdrop.id = 'provider-modal-overlay';
  backdrop.className = 'zy-modal-backdrop modal-backdrop';
  backdrop.innerHTML = providerConnectionModal(provId, customNodeMeta);
  document.body.appendChild(backdrop);

  const form = backdrop.querySelector('#provider-account-form');
  if (!form) return;

  let modalDisposed = false;
  const cleanupCallbacks = [];
  let isSavingProvider = false;

  const closeModal = () => {
    if (modalDisposed) return;
    modalDisposed = true;
    cleanupCallbacks.forEach((fn) => {
      try { fn(); } catch {}
    });
    document.removeEventListener('keydown', onEscKey);
    backdrop.remove();
  };
  backdrop.__modalClose = closeModal;

  const onEscKey = (e) => {
    if (e.key === 'Escape' && !isSavingProvider) {
      closeModal();
    }
  };
  document.addEventListener('keydown', onEscKey);
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop && !isSavingProvider) closeModal();
  });
  form.querySelector('#btn-close-provider-modal')?.addEventListener('click', () => {
    if (!isSavingProvider) closeModal();
  });

  // Names and priorities are generated by the backend from account data/order.
  form.querySelectorAll('input[name="name"], input[name="priority"]').forEach((input) => {
    input.value = '';
    input.required = false;
    input.placeholder = input.name === 'name' ? 'Automatic, such as mistral-1' : 'Auto (next priority)';
  });

  const submitBtn = form.querySelector('button[type="submit"]');
  const cancelBtn = form.querySelector('#btn-cancel-provider-modal');

  // Tab switching (Single vs Bulk or Import vs Flow)
  form.querySelectorAll('.mode-tab').forEach((tab) => {
    tab.onclick = () => {
      form.querySelectorAll('.mode-tab').forEach((t) => t.classList.remove('active'));
      tab.classList.add('active');
      const tabName = tab.dataset.tab;
      // A required field in a hidden tab would silently block the submit.
      const singleKeyInput = form.querySelector('#tab-single-key-content input[name="apiKey"]');
      if (singleKeyInput) singleKeyInput.required = tabName === 'single';

      if (tabName === 'zcode-device' || tabName === 'zcode-manual') {
        const isDevice = tabName === 'zcode-device';
        form.querySelector('#tab-pane-zcode-device')?.classList.toggle('hidden', !isDevice);
        form.querySelector('#tab-pane-zcode-manual')?.classList.toggle('hidden', isDevice);
        if (submitBtn) {
          submitBtn.style.display = isDevice ? 'none' : 'inline-flex';
          submitBtn.disabled = isDevice;
          submitBtn.textContent = isDevice ? 'Complete OAuth Above' : 'Simpan Token ZCode';
        }
        return;
      }

      if (tabName === 'freepi-oauth' || (form.dataset.providerId === 'freepi' && (tabName === 'single' || tabName === 'bulk'))) {
        const isOAuth = tabName === 'freepi-oauth';
        form.querySelector('#tab-pane-freepi-oauth')?.classList.toggle('hidden', !isOAuth);
        form.querySelector('#tab-single-key-content')?.classList.toggle('hidden', tabName !== 'single');
        form.querySelector('#tab-bulk-key-content')?.classList.toggle('hidden', tabName !== 'bulk');
        if (submitBtn) {
          submitBtn.style.display = isOAuth ? 'none' : 'inline-flex';
          submitBtn.disabled = isOAuth;
        }
        return;
      }

      const isSingle = tabName === 'single' || tabName === 'import-token';
      const pane1 = form.querySelector('#tab-single-key-content') || form.querySelector('#tab-pane-import-token');
      const pane2 = form.querySelector('#tab-bulk-key-content') || form.querySelector('#tab-pane-oauth-flow');
      if (pane1) pane1.classList.toggle('hidden', !isSingle);
      if (pane2) pane2.classList.toggle('hidden', isSingle);

      if (submitBtn && form.dataset.authType === 'oauth') {
        submitBtn.style.display = isSingle ? 'inline-flex' : 'none';
      }
    };
  });

  // Auto-parse Antigravity JSON input
  const agJsonInput = form.querySelector('#antigravity-json-input');
  if (agJsonInput) {
    agJsonInput.oninput = () => {
      const val = agJsonInput.value.trim();
      if (val.startsWith('{') && val.endsWith('}')) {
        try {
          const parsed = JSON.parse(val);
          if (parsed.email && form.querySelector('#antigravity-email-input')) {
            form.querySelector('#antigravity-email-input').value = parsed.email;
          }
          if (parsed.client_email && form.querySelector('#antigravity-email-input')) {
            form.querySelector('#antigravity-email-input').value = parsed.client_email;
          }
          if (parsed.project_id && form.querySelector('#antigravity-name-input')) {
            form.querySelector('#antigravity-name-input').value = `Antigravity (${parsed.project_id})`;
          }
        } catch {}
      }
    };
  }

  const finishOAuthConnect = async (targetProv) => {
    closeModal();
    if (window.location.hash.startsWith('#provider/')) {
      await renderProviderDetail(targetProv);
    } else {
      await renderView('providers');
    }
  };

  // Antigravity Google OAuth interactive flow
  const btnStartGoogle = form.querySelector('#btn-start-google-oauth');
  const btnCopyGoogle = form.querySelector('#btn-copy-google-oauth');
  let googleAuthData = null;
  const prepareGoogleAuth = async () => {
    if (!googleAuthData) googleAuthData = await request('/api/oauth/antigravity/authorize');
    if (!googleAuthData?.authUrl) throw new Error('OAuth URL tidak tersedia');
    return googleAuthData;
  };
  if (btnStartGoogle) {
    btnStartGoogle.onclick = async () => {
      btnStartGoogle.disabled = true;
      btnStartGoogle.textContent = 'Menyiapkan URL Google...';
      try {
        const authData = await prepareGoogleAuth();
        window.open(authData.authUrl, '_blank', 'noopener,noreferrer');
        btnStartGoogle.textContent = 'Buka Ulang Halaman OAuth';
      } catch (err) {
        btnStartGoogle.textContent = `Gagal: ${err.message}`;
      } finally {
        btnStartGoogle.disabled = false;
      }
    };
  }
  if (btnCopyGoogle) {
    btnCopyGoogle.onclick = async () => {
      try {
        const authData = await prepareGoogleAuth();
        await copyText(authData.authUrl);
        btnCopyGoogle.textContent = 'Link Tersalin!';
        setTimeout(() => { btnCopyGoogle.textContent = 'Salin Link OAuth'; }, 1600);
      } catch (err) {
        btnCopyGoogle.textContent = `Gagal: ${err.message}`;
        setTimeout(() => { btnCopyGoogle.textContent = 'Salin Link OAuth'; }, 2000);
      }
    };
  }

  const btnExchangeAg = form.querySelector('#btn-exchange-antigravity-code');
  if (btnExchangeAg) {
    btnExchangeAg.onclick = async () => {
      const input = form.querySelector('#antigravity-auth-code-input');
      const statusEl = form.querySelector('#antigravity-exchange-status');
      let rawCode = (input?.value || '').trim();
      if (!rawCode) {
        statusEl.style.color = 'var(--danger-text)';
        statusEl.textContent = 'Harap masukkan Authorization Code atau Callback URL';
        return;
      }
      if (rawCode.includes('code=')) {
        try {
          rawCode = new URL(rawCode).searchParams.get('code') || rawCode;
        } catch {
          const match = rawCode.match(/code=([^&]+)/);
          if (match) rawCode = decodeURIComponent(match[1]);
        }
      }
      btnExchangeAg.disabled = true;
      statusEl.style.color = 'var(--lime)';
      statusEl.textContent = 'Menghubungkan ke Google Token Endpoint...';
      try {
        const res = await fetch(`${apiBase}/api/oauth/antigravity/exchange`, {
          method: 'POST',
          headers: { ...headers, 'Content-Type': 'application/json' },
          body: JSON.stringify({ code: rawCode })
        });
        const data = await res.json();
        if (!res.ok) throw new Error(data.error || 'Exchange token gagal');
        statusEl.textContent = `Berhasil terhubung sebagai ${data.email || data.name || 'Antigravity'}!`;
        showToast('Antigravity account connected!', 'success');
        setTimeout(() => finishOAuthConnect('antigravity'), 750);
      } catch (err) {
        btnExchangeAg.disabled = false;
        statusEl.style.color = 'var(--danger-text)';
        statusEl.textContent = `Gagal: ${err.message}`;
      }
    };
  }

  // OpenAI Codex PKCE OAuth Flow
  const btnStartCodex = form.querySelector('#btn-start-codex-oauth');
  if (btnStartCodex) {
    let codexVerifier = '';
    let codexAuthData = null;
    const prepareCodexAuth = async () => {
      if (!codexAuthData) codexAuthData = await request('/api/oauth/codex/authorize');
      if (!codexAuthData?.authUrl) throw new Error('OAuth URL Codex tidak tersedia');
      codexVerifier = codexAuthData.codeVerifier || codexVerifier;
      const vInput = form.querySelector('#codex-code-verifier-input');
      if (vInput && !vInput.value && codexVerifier) vInput.value = codexVerifier;
      return codexAuthData;
    };
    btnStartCodex.onclick = async () => {
      btnStartCodex.disabled = true;
      btnStartCodex.textContent = 'Menyiapkan URL OpenAI...';
      try {
        const authData = await prepareCodexAuth();
        window.open(authData.authUrl, '_blank', 'noopener,noreferrer');
        btnStartCodex.textContent = 'Buka Ulang Login OpenAI';
      } catch (err) {
        btnStartCodex.textContent = `Gagal: ${err.message}`;
      } finally {
        btnStartCodex.disabled = false;
      }
    };
    form.querySelector('#btn-copy-codex-oauth')?.addEventListener('click', async () => {
      const btn = form.querySelector('#btn-copy-codex-oauth');
      try {
        const authData = await prepareCodexAuth();
        await copyText(authData.authUrl);
        btn.textContent = 'Link Tersalin!';
        setTimeout(() => { btn.textContent = 'Salin Link OAuth'; }, 1600);
      } catch (err) {
        btn.textContent = `Gagal: ${err.message}`;
      }
    });
    form.querySelector('#btn-copy-codex-verifier')?.addEventListener('click', async () => {
      const btn = form.querySelector('#btn-copy-codex-verifier');
      try {
        await prepareCodexAuth();
        await copyText(codexVerifier);
        btn.textContent = 'Verifier Tersalin!';
        setTimeout(() => { btn.textContent = 'Salin PKCE Verifier'; }, 1600);
      } catch (err) {
        btn.textContent = `Gagal: ${err.message}`;
      }
    });
    const btnExchangeCodex = form.querySelector('#btn-exchange-codex-code');
    if (btnExchangeCodex) {
      btnExchangeCodex.onclick = async () => {
        const rawCode = (form.querySelector('#codex-auth-code-input')?.value || '').trim();
        const statusEl = form.querySelector('#codex-exchange-status');
        if (!rawCode) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = 'Harap masukkan Authorization Code atau Callback URL';
          return;
        }
        btnExchangeCodex.disabled = true;
        statusEl.style.color = 'var(--lime)';
        statusEl.textContent = 'Menghubungkan ke OpenAI OAuth...';
        try {
          const verifier = (form.querySelector('#codex-code-verifier-input')?.value || codexVerifier).trim();
          const res = await fetch(`${apiBase}/api/oauth/codex/exchange`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({ code: rawCode, codeVerifier: verifier })
          });
          const data = await res.json();
          if (!res.ok) throw new Error(data.error || 'Exchange token gagal');
          statusEl.textContent = 'Berhasil terhubung ke OpenAI Codex!';
          showToast('Codex account connected!', 'success');
          setTimeout(() => finishOAuthConnect('codex'), 750);
        } catch (err) {
          btnExchangeCodex.disabled = false;
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = `Gagal: ${err.message}`;
        }
      };
    }
  }

  // GitHub Copilot Device Flow interactive logic
  const btnStartGithub = form.querySelector('#btn-start-github-device');
  if (btnStartGithub) {
    let pollTimer = null;
    cleanupCallbacks.push(() => { if (pollTimer) clearInterval(pollTimer); });
    btnStartGithub.onclick = async () => {
      btnStartGithub.disabled = true;
      btnStartGithub.textContent = 'Meminta Device Code...';
      try {
        const res = await fetch(`${apiBase}/api/oauth/github/device-code`, { method: 'POST', headers });
        const data = await res.json();
        if (!res.ok || !data.device_code) throw new Error(data.error || 'Gagal meminta device code');

        const box = form.querySelector('#github-device-status-box');
        const codeEl = form.querySelector('#github-user-code');
        const pollStatus = form.querySelector('#github-poll-status');
        if (box) box.classList.remove('hidden');
        if (codeEl) codeEl.textContent = data.user_code || '----';

        btnStartGithub.textContent = 'Mulai Ulang Device Code';
        btnStartGithub.disabled = false;

        const copyBtn = form.querySelector('#btn-copy-github-code');
        if (copyBtn) {
          copyBtn.onclick = async () => {
            await copyText(data.user_code);
            copyBtn.textContent = 'Tersalin!';
            setTimeout(() => { copyBtn.textContent = 'Copy Kode'; }, 1500);
          };
        }

        const intervalMs = Math.max(5, Number(data.interval) || 5) * 1000;
        if (pollTimer) clearInterval(pollTimer);

        pollTimer = setInterval(async () => {
          if (modalDisposed) {
            clearInterval(pollTimer);
            return;
          }
          try {
            const pRes = await fetch(`${apiBase}/api/oauth/github/poll`, {
              method: 'POST',
              headers: { ...headers, 'Content-Type': 'application/json' },
              body: JSON.stringify({ deviceCode: data.device_code })
            });
            const pData = await pRes.json();
            if (pData.access_token) {
              clearInterval(pollTimer);
              if (pollStatus) {
                pollStatus.style.color = 'var(--lime)';
                pollStatus.textContent = 'Berhasil terhubung ke GitHub Copilot!';
              }
              showToast('GitHub Copilot connected!', 'success');
              setTimeout(() => finishOAuthConnect('github'), 900);
            } else if (pData.error === 'authorization_pending') {
              if (pollStatus) pollStatus.textContent = 'Menunggu Anda mengizinkan kode di browser...';
            } else if (pData.error === 'slow_down') {
              if (pollStatus) pollStatus.textContent = 'Memperlambat polling...';
            } else if (pData.error) {
              clearInterval(pollTimer);
              if (pollStatus) {
                pollStatus.style.color = 'var(--danger-text)';
                pollStatus.textContent = `Polling error: ${pData.error_description || pData.error}`;
              }
            }
          } catch (err) {
            console.debug('GitHub poll error:', err);
          }
        }, intervalMs);
      } catch (err) {
        btnStartGithub.disabled = false;
        btnStartGithub.textContent = `Gagal: ${err.message}`;
      }
    };
  }

  // Claude Code OAuth Flow logic
  const btnStartClaude = form.querySelector('#btn-start-claude-oauth');
  if (btnStartClaude) {
    let claudeVerifier = '';
    let claudeAuthData = null;
    const prepareClaudeAuth = async () => {
      if (!claudeAuthData) claudeAuthData = await request('/api/oauth/claude/authorize');
      if (!claudeAuthData?.authUrl) throw new Error('OAuth URL tidak tersedia');
      claudeVerifier = claudeAuthData.codeVerifier || claudeVerifier;
      const vInput = form.querySelector('#claude-code-verifier-input');
      if (vInput && !vInput.value && claudeVerifier) vInput.value = claudeVerifier;
      return claudeAuthData;
    };
    btnStartClaude.onclick = async () => {
      btnStartClaude.disabled = true;
      btnStartClaude.textContent = 'Menyiapkan URL Claude...';
      try {
        const authData = await prepareClaudeAuth();
        claudeVerifier = authData.codeVerifier;
        window.open(authData.authUrl, '_blank', 'noopener,noreferrer');
        btnStartClaude.textContent = 'Buka Ulang Izin Claude AI';
      } catch (err) {
        btnStartClaude.textContent = `Gagal: ${err.message}`;
      } finally {
        btnStartClaude.disabled = false;
      }
    };

    const btnCopyClaude = form.querySelector('#btn-copy-claude-oauth');
    if (btnCopyClaude) {
      btnCopyClaude.onclick = async () => {
        try {
          const authData = await prepareClaudeAuth();
          await copyText(authData.authUrl);
          btnCopyClaude.textContent = 'Link Tersalin!';
          setTimeout(() => { btnCopyClaude.textContent = 'Salin Link OAuth'; }, 1600);
        } catch (err) {
          btnCopyClaude.textContent = `Gagal: ${err.message}`;
          setTimeout(() => { btnCopyClaude.textContent = 'Salin Link OAuth'; }, 2000);
        }
      };
    }
    const btnCopyVerifier = form.querySelector('#btn-copy-claude-verifier');
    if (btnCopyVerifier) {
      btnCopyVerifier.onclick = async () => {
        try {
          await prepareClaudeAuth();
          await copyText(claudeVerifier);
          btnCopyVerifier.textContent = 'Verifier Tersalin!';
          setTimeout(() => { btnCopyVerifier.textContent = 'Salin PKCE Verifier'; }, 1600);
        } catch (err) {
          btnCopyVerifier.textContent = `Gagal: ${err.message}`;
          setTimeout(() => { btnCopyVerifier.textContent = 'Salin PKCE Verifier'; }, 2000);
        }
      };
    }

    const btnExchangeClaude = form.querySelector('#btn-exchange-claude-code');
    if (btnExchangeClaude) {
      btnExchangeClaude.onclick = async () => {
        const input = form.querySelector('#claude-auth-code-input');
        const statusEl = form.querySelector('#claude-exchange-status');
        const rawCode = (input?.value || '').trim();
        if (!rawCode) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = 'Harap masukkan Authorization Code dari Claude';
          return;
        }
        btnExchangeClaude.disabled = true;
        statusEl.style.color = 'var(--lime)';
        statusEl.textContent = 'Menghubungkan ke Anthropic...';
        try {
          const verifier = (form.querySelector('#claude-code-verifier-input')?.value || claudeVerifier).trim();
          if (!verifier) throw new Error('PKCE verifier diperlukan; salin dari tab/browser yang membuat link OAuth');
          const res = await fetch(`${apiBase}/api/oauth/claude/exchange`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({ code: rawCode, codeVerifier: verifier })
          });
          const data = await res.json();
          if (!res.ok) throw new Error(data.error || 'Exchange token gagal');
          statusEl.textContent = 'Berhasil terhubung ke Claude Code!';
          showToast('Claude Code connected!', 'success');
          setTimeout(() => finishOAuthConnect('claude'), 750);
        } catch (err) {
          btnExchangeClaude.disabled = false;
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = `Gagal: ${err.message}`;
        }
      };
    }
  }

  // Kiro Social OAuth Flow
  const btnKiroGoogle = form.querySelector('#btn-start-kiro-google');
  const btnKiroGithub = form.querySelector('#btn-start-kiro-github');
  if (btnKiroGoogle || btnKiroGithub) {
    let kiroVerifier = '';
    const startKiroSocial = async (socialProv, btn) => {
      btn.disabled = true;
      try {
        const data = await request(`/api/oauth/kiro/social-authorize?provider=${encodeURIComponent(socialProv)}`);
        kiroVerifier = data.codeVerifier || '';
        if (data.authUrl) window.open(data.authUrl, '_blank', 'noopener,noreferrer');
      } catch (err) {
        const statusEl = form.querySelector('#kiro-exchange-status');
        if (statusEl) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = `Gagal: ${err.message}`;
        }
      } finally {
        btn.disabled = false;
      }
    };
    btnKiroGoogle?.addEventListener('click', () => startKiroSocial('google', btnKiroGoogle));
    btnKiroGithub?.addEventListener('click', () => startKiroSocial('github', btnKiroGithub));

    const btnExchangeKiro = form.querySelector('#btn-exchange-kiro-code');
    if (btnExchangeKiro) {
      btnExchangeKiro.onclick = async () => {
        const statusEl = form.querySelector('#kiro-exchange-status');
        let rawCode = (form.querySelector('#kiro-auth-code-input')?.value || '').trim();
        if (!rawCode) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = 'Harap masukkan authorization code atau URL kiro://oauth';
          return;
        }
        if (rawCode.includes('code=')) {
          try {
            rawCode = new URL(rawCode).searchParams.get('code') || rawCode;
          } catch {
            const m = rawCode.match(/code=([^&]+)/);
            if (m) rawCode = decodeURIComponent(m[1]);
          }
        }
        btnExchangeKiro.disabled = true;
        statusEl.style.color = 'var(--lime)';
        statusEl.textContent = 'Menghubungkan ke Kiro...';
        try {
          const res = await fetch(`${apiBase}/api/oauth/kiro/social-exchange`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({ code: rawCode, codeVerifier: kiroVerifier })
          });
          const data = await res.json();
          if (!res.ok || data.error) throw new Error(data.error_description || data.error || 'Exchange Kiro gagal');
          statusEl.textContent = 'Berhasil terhubung ke Kiro IDE!';
          showToast('Kiro account connected!', 'success');
          setTimeout(() => finishOAuthConnect('kiro'), 750);
        } catch (err) {
          btnExchangeKiro.disabled = false;
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = `Gagal: ${err.message}`;
        }
      };
    }
  }

  // Cursor Auto-Detect Logic
  const btnAutoCursor = form.querySelector('#btn-auto-detect-cursor');
  if (btnAutoCursor) {
    btnAutoCursor.onclick = async () => {
      btnAutoCursor.disabled = true;
      btnAutoCursor.textContent = 'Mencari state.vscdb...';
      const statusEl = form.querySelector('#cursor-detect-status');
      try {
        const res = await fetch(`${apiBase}/api/oauth/cursor/auto-import`, { headers });
        const data = await res.json();
        if (data.found && data.accessToken) {
          form.querySelector('#cursor-token-input').value = data.accessToken;
          if (data.machineId && form.querySelector('#cursor-machine-input')) {
            form.querySelector('#cursor-machine-input').value = data.machineId;
          }
          statusEl.style.color = 'var(--lime)';
          statusEl.textContent = 'Berhasil terdeteksi & disimpan dari Cursor!';
          btnAutoCursor.textContent = 'Terdeteksi!';
          setTimeout(() => finishOAuthConnect('cursor'), 900);
        } else {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = data.error || 'Tidak menemukan token di file instalasi Cursor.';
          btnAutoCursor.disabled = false;
          btnAutoCursor.textContent = 'Coba Deteksi Lagi';
        }
      } catch (err) {
        btnAutoCursor.disabled = false;
        statusEl.style.color = 'var(--danger-text)';
        statusEl.textContent = `Error: ${err.message}`;
      }
    };
  }

  // Cline / ClinePass OAuth authorization-code flow.
  const btnStartCline = form.querySelector('#btn-start-cline-oauth');
  const btnCopyCline = form.querySelector('#btn-copy-cline-oauth');
  const btnExchangeCline = form.querySelector('#btn-exchange-cline-code');
  let clineAuthData = null;
  const clineRedirectUri = `${window.location.origin}/callback`;
  const prepareClineAuth = async () => {
    if (!clineAuthData) {
      clineAuthData = await request(`/api/oauth/${encodeURIComponent(provId)}/authorize?redirect_uri=${encodeURIComponent(clineRedirectUri)}`);
    }
    if (!clineAuthData?.authUrl) throw new Error('OAuth URL Cline tidak tersedia');
    return clineAuthData;
  };
  if (btnStartCline) {
    btnStartCline.onclick = async () => {
      btnStartCline.disabled = true;
      try {
        const authData = await prepareClineAuth();
        window.open(authData.authUrl, '_blank', 'noopener,noreferrer');
        btnStartCline.textContent = 'Buka Ulang Login Cline';
      } catch (err) {
        btnStartCline.textContent = `Gagal: ${err.message}`;
      } finally {
        btnStartCline.disabled = false;
      }
    };
  }
  if (btnCopyCline) {
    btnCopyCline.onclick = async () => {
      try {
        const authData = await prepareClineAuth();
        await copyText(authData.authUrl);
        btnCopyCline.textContent = 'Link Tersalin!';
        setTimeout(() => { btnCopyCline.textContent = 'Salin Link OAuth'; }, 1600);
      } catch (err) {
        btnCopyCline.textContent = `Gagal: ${err.message}`;
      }
    };
  }
  if (btnExchangeCline) {
    btnExchangeCline.onclick = async () => {
      const statusEl = form.querySelector('#cline-exchange-status');
      let code = (form.querySelector('#cline-auth-code-input')?.value || '').trim();
      if (!code) {
        statusEl.style.color = 'var(--danger-text)';
        statusEl.textContent = 'Harap masukkan authorization code atau callback URL.';
        return;
      }
      if (code.includes('code=')) {
        try {
          code = new URL(code).searchParams.get('code') || code;
        } catch {
          const match = code.match(/[?&]code=([^&]+)/);
          if (match) code = decodeURIComponent(match[1]);
        }
      }
      btnExchangeCline.disabled = true;
      statusEl.style.color = 'var(--lime)';
      statusEl.textContent = 'Menghubungkan ke Cline...';
      try {
        const response = await fetch(`${apiBase}/api/oauth/${encodeURIComponent(provId)}/exchange`, {
          method: 'POST',
          headers: { ...headers, 'Content-Type': 'application/json' },
          body: JSON.stringify({
            code,
            redirectUri: clineRedirectUri,
            name: form.querySelector('input[name="name"]')?.value || ''
          })
        });
        const data = await response.json();
        if (!response.ok) throw new Error(data.error || 'Exchange token gagal');
        statusEl.textContent = `Berhasil terhubung${data.email ? ` sebagai ${data.email}` : ''}!`;
        showToast('Cline account connected!', 'success');
        setTimeout(() => finishOAuthConnect(provId), 750);
      } catch (err) {
        btnExchangeCline.disabled = false;
        statusEl.style.color = 'var(--danger-text)';
        statusEl.textContent = `Gagal: ${err.message}`;
      }
    };
  }

  // Grok CLI OAuth device-code flow.
  const btnStartGrok = form.querySelector('#btn-start-grok-device');
  if (btnStartGrok) {
    const detailEl = form.querySelector('#grok-device-details');
    const statusEl = form.querySelector('#grok-device-status');
    const codeEl = form.querySelector('#grok-device-code');
    const openBtn = form.querySelector('#btn-open-grok-device');
    let verificationUrl = '';
    let polling = false;
    btnStartGrok.onclick = async () => {
      if (polling) return;
      polling = true;
      btnStartGrok.disabled = true;
      btnStartGrok.textContent = 'Meminta device code...';
      detailEl.classList.remove('hidden');
      try {
        const startResponse = await fetch(`${apiBase}/api/oauth/grok-cli/device-code`, { headers });
        const device = await startResponse.json();
        if (!startResponse.ok || !device.device_code) throw new Error(device.error || 'Device code gagal dibuat');
        verificationUrl = device.verification_uri_complete || device.verification_url || device.verification_uri || '';
        codeEl.textContent = device.user_code ? `Kode: ${device.user_code}` : 'Kode device diterima';
        statusEl.textContent = verificationUrl ? 'Silakan selesaikan login di halaman verifikasi.' : 'Silakan selesaikan login pada device Anda.';
        if (verificationUrl) window.open(verificationUrl, '_blank', 'noopener,noreferrer');
        if (openBtn) {
          openBtn.classList.toggle('hidden', !verificationUrl);
          openBtn.onclick = () => window.open(verificationUrl, '_blank', 'noopener,noreferrer');
        }

        const deadline = Date.now() + ((Number(device.expires_in) > 0 ? Number(device.expires_in) : 600) * 1000);
        while (!modalDisposed && Date.now() < deadline) {
          await new Promise((resolve) => setTimeout(resolve, Math.max(3000, (Number(device.interval) || 5) * 1000)));
          if (modalDisposed) return;
          const pollResponse = await fetch(`${apiBase}/api/oauth/grok-cli/poll`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({
              deviceCode: device.device_code,
              name: form.querySelector('input[name="name"]')?.value || ''
            })
          });
          const result = await pollResponse.json();
          if (result.success) {
            statusEl.textContent = `Berhasil terhubung${result.email ? ` sebagai ${result.email}` : ''}!`;
            showToast('Grok CLI account connected!', 'success');
            setTimeout(() => finishOAuthConnect('grok-cli'), 750);
            return;
          }
          if (!result.pending) throw new Error(result.error || result.errorDescription || 'Device login gagal');
          statusEl.textContent = 'Menunggu persetujuan login Grok...';
        }
        if (!modalDisposed) throw new Error('Device login timeout');
      } catch (err) {
        if (!modalDisposed) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = `Gagal: ${err.message}`;
        }
      } finally {
        polling = false;
        if (!modalDisposed) {
          btnStartGrok.disabled = false;
          btnStartGrok.textContent = 'Coba Device Login Lagi';
        }
      }
    };
  }

  // ZCode OAuth device-code flow.
  const btnStartZcode = form.querySelector('#btn-start-zcode-device');
  if (btnStartZcode) {
    const copyBtn = form.querySelector('#btn-copy-zcode-url');
    const urlInput = form.querySelector('#zcode-verification-url-input');
    const statusPill = form.querySelector('#zcode-status-pill');
    const pollIndicator = form.querySelector('#zcode-poll-live-indicator');
    const directLink = form.querySelector('#zcode-direct-link');
    let verificationUrl = '';
    let polling = false;

    const startZCodeFlow = async (isAuto = false) => {
      if (polling || modalDisposed) return;
      polling = true;
      btnStartZcode.disabled = true;
      btnStartZcode.textContent = 'Meminta link...';
      if (statusPill) statusPill.textContent = 'Menghubungkan ke Z.ai...';
      if (urlInput) urlInput.value = 'Menghubungkan ke server Z.ai...';
      if (copyBtn) {
        copyBtn.disabled = true;
        copyBtn.textContent = 'Salin Link';
      }

      let popup = null;
      if (!isAuto) {
        try {
          popup = window.open('', '_blank');
          if (popup && popup.document) {
            const isDark = document.documentElement.dataset.theme !== 'light';
            popup.document.write(`<!DOCTYPE html><html><head><title>Otorisasi ZCode...</title><style>body{background:${isDark ? '#161618' : '#f5f5f7'};color:${isDark ? '#f5f5f7' : '#1d1d1f'};font-family:-apple-system,BlinkMacSystemFont,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;}p{font-size:15px;font-weight:500;}</style></head><body><p>Menghubungkan ke Z.ai, mohon tunggu...</p></body></html>`);
          }
        } catch {}
      }

      try {
        const startResponse = await fetch(`${apiBase}/api/oauth/zcode/device-code`, { headers });
        const device = await startResponse.json();
        if (modalDisposed) {
          if (popup && !popup.closed) popup.close();
          return;
        }
        if (!startResponse.ok || !device.device_code) {
          if (popup && !popup.closed) popup.close();
          throw new Error(device.error || 'Flow ZCode gagal dibuat');
        }
        verificationUrl = device.verification_uri_complete || device.verification_uri || '';
        if (popup && !popup.closed && verificationUrl) popup.location.href = verificationUrl;

        if (urlInput && verificationUrl) urlInput.value = verificationUrl;
        if (statusPill) {
          statusPill.textContent = 'Link Siap Disalin!';
          statusPill.style.color = 'var(--lime)';
        }
        if (pollIndicator) pollIndicator.textContent = 'Menunggu persetujuan di browser Z.ai...';
        if (directLink && verificationUrl) {
          directLink.href = verificationUrl;
          directLink.style.display = 'inline-flex';
        }
        if (copyBtn && verificationUrl) {
          copyBtn.disabled = false;
          copyBtn.onclick = async () => {
            try {
              await copyText(verificationUrl);
              copyBtn.textContent = 'Tersalin!';
              setTimeout(() => { copyBtn.textContent = 'Salin Link'; }, 2000);
              showToast('Link verifikasi ZCode berhasil disalin!', 'success');
            } catch {
              if (urlInput) {
                urlInput.select();
                document.execCommand('copy');
                copyBtn.textContent = 'Tersalin!';
                setTimeout(() => { copyBtn.textContent = 'Salin Link'; }, 2000);
              }
            }
          };
        }

        const deadline = Date.now() + ((Number(device.expires_in) > 0 ? Number(device.expires_in) : 300) * 1000);
        while (!modalDisposed && Date.now() < deadline) {
          await new Promise((resolve) => setTimeout(resolve, Math.max(2000, (Number(device.interval) || 2) * 1000)));
          if (modalDisposed) return;
          const pollResponse = await fetch(`${apiBase}/api/oauth/zcode/poll`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({
              deviceCode: device.device_code,
              session: device.session || {},
              name: form.querySelector('input[name="name"]')?.value || ''
            })
          });
          const result = await pollResponse.json();
          if (result.success) {
            if (pollIndicator) {
              pollIndicator.style.color = 'var(--lime)';
              pollIndicator.textContent = `Berhasil terhubung${result.email ? ` sebagai ${result.email}` : ''}!`;
            }
            showToast('ZCode berhasil terhubung!', 'success');
            setTimeout(() => finishOAuthConnect('zcode'), 750);
            return;
          }
          if (!result.pending) throw new Error(result.error || 'Device login ZCode gagal');
          if (pollIndicator) pollIndicator.textContent = 'Menunggu persetujuan di browser Z.ai...';
        }
        if (!modalDisposed) throw new Error('Device login timeout');
      } catch (err) {
        if (popup && !popup.closed) popup.close();
        if (!modalDisposed) {
          if (statusPill) {
            statusPill.style.color = 'var(--danger-text)';
            statusPill.textContent = `Gagal: ${err.message}`;
          }
          if (urlInput) urlInput.value = `Gagal: ${err.message}`;
        }
      } finally {
        polling = false;
        if (!modalDisposed) {
          btnStartZcode.disabled = false;
          btnStartZcode.textContent = 'Generate Ulang Link';
        }
      }
    };

    btnStartZcode.onclick = () => startZCodeFlow(false);
    startZCodeFlow(true);
  }

  // FreePi Browser Connect OAuth flow (/auth/connect/start -> /auth/connect/poll).
  const btnStartFreePi = form.querySelector('#btn-start-freepi-oauth');
  if (btnStartFreePi) {
    const copyBtn = form.querySelector('#btn-copy-freepi-url');
    const urlInput = form.querySelector('#freepi-verification-url-input');
    const confirmCodeEl = form.querySelector('#freepi-confirm-code');
    const statusPill = form.querySelector('#freepi-status-pill');
    const pollIndicator = form.querySelector('#freepi-poll-live-indicator');
    const directLink = form.querySelector('#freepi-direct-link');
    let verificationUrl = '';
    let polling = false;

    const startFreePiFlow = async (isAuto = false) => {
      if (polling || modalDisposed) return;
      polling = true;
      btnStartFreePi.disabled = true;
      btnStartFreePi.textContent = 'Meminta link...';
      if (statusPill) statusPill.textContent = 'Menghubungkan ke api.freepi.ai...';
      if (urlInput) urlInput.value = 'Menghubungkan ke server FreePi...';
      if (copyBtn) {
        copyBtn.disabled = true;
        copyBtn.textContent = 'Salin Link';
      }

      let popup = null;
      if (!isAuto) {
        try {
          popup = window.open('', '_blank');
          if (popup && popup.document) {
            const isDark = document.documentElement.dataset.theme !== 'light';
            popup.document.write(`<!DOCTYPE html><html><head><title>Otorisasi FreePi...</title><style>body{background:${isDark ? '#161618' : '#f5f5f7'};color:${isDark ? '#f5f5f7' : '#1d1d1f'};font-family:-apple-system,BlinkMacSystemFont,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;}p{font-size:15px;font-weight:500;}</style></head><body><p>Menghubungkan ke FreePi, mohon tunggu...</p></body></html>`);
          }
        } catch {}
      }

      try {
        const startResponse = await fetch(`${apiBase}/api/oauth/freepi/device-code`, { headers });
        const device = await startResponse.json();
        if (modalDisposed) {
          if (popup && !popup.closed) popup.close();
          return;
        }
        if (!startResponse.ok || !device.device_code) {
          if (popup && !popup.closed) popup.close();
          throw new Error(device.error || 'Flow FreePi gagal dibuat');
        }
        verificationUrl = device.verification_uri_complete || device.verification_uri || '';
        if (popup && !popup.closed && verificationUrl) popup.location.href = verificationUrl;

        if (confirmCodeEl) confirmCodeEl.textContent = device.user_code || '--';
        if (urlInput && verificationUrl) urlInput.value = verificationUrl;
        if (statusPill) {
          statusPill.textContent = 'Link Siap! Silakan Login';
          statusPill.style.color = 'var(--lime)';
        }
        if (pollIndicator) pollIndicator.textContent = 'Menunggu login di freepi.ai...';
        if (directLink && verificationUrl) {
          directLink.href = verificationUrl;
          directLink.style.display = 'inline-flex';
        }
        if (copyBtn && verificationUrl) {
          copyBtn.disabled = false;
          copyBtn.onclick = async () => {
            try {
              await copyText(verificationUrl);
              copyBtn.textContent = 'Tersalin!';
              setTimeout(() => { copyBtn.textContent = 'Salin Link'; }, 2000);
              showToast('Link login FreePi berhasil disalin!', 'success');
            } catch {
              if (urlInput) {
                urlInput.select();
                document.execCommand('copy');
                copyBtn.textContent = 'Tersalin!';
                setTimeout(() => { copyBtn.textContent = 'Salin Link'; }, 2000);
              }
            }
          };
        }

        const deadline = Date.now() + ((Number(device.expires_in) > 0 ? Number(device.expires_in) : 300) * 1000);
        while (!modalDisposed && Date.now() < deadline) {
          await new Promise((resolve) => setTimeout(resolve, Math.max(2000, (Number(device.interval) || 2) * 1000)));
          if (modalDisposed) return;
          const pollResponse = await fetch(`${apiBase}/api/oauth/freepi/poll`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({
              deviceCode: device.device_code,
              session: device.session || {},
              name: form.querySelector('input[name="name"]')?.value || ''
            })
          });
          const result = await pollResponse.json();
          if (result.success) {
            if (pollIndicator) {
              pollIndicator.style.color = 'var(--lime)';
              pollIndicator.textContent = `Berhasil terhubung${result.email ? ` sebagai ${result.email}` : ''}!`;
            }
            showToast('FreePi berhasil terhubung!', 'success');
            setTimeout(() => finishOAuthConnect('freepi'), 750);
            return;
          }
          if (!result.pending) throw new Error(result.error || 'Login FreePi gagal');
          if (pollIndicator) pollIndicator.textContent = 'Menunggu persetujuan di browser freepi.ai...';
        }
        if (!modalDisposed) throw new Error('Login FreePi timeout');
      } catch (err) {
        if (popup && !popup.closed) popup.close();
        if (!modalDisposed) {
          if (statusPill) {
            statusPill.style.color = 'var(--danger-text)';
            statusPill.textContent = `Gagal: ${err.message}`;
          }
          if (urlInput) urlInput.value = `Gagal: ${err.message}`;
        }
      } finally {
        polling = false;
        if (!modalDisposed) {
          btnStartFreePi.disabled = false;
          btnStartFreePi.textContent = 'Generate Ulang Link';
        }
      }
    };

    btnStartFreePi.onclick = () => startFreePiFlow(false);
    startFreePiFlow(true);
  }

  // Dedicated OAuth flows persist through their exchange/device actions.
  const dedicatedOAuthProvider = provId === 'cline' || provId === 'clinepass' || provId === 'grok-cli' || provId === 'zcode';
  if ((provId === 'zcode' || provId === 'freepi') && submitBtn) {
    submitBtn.style.display = 'none';
  } else if (provId === 'deepseek-web' && submitBtn) {
    submitBtn.textContent = 'Hubungkan DeepSeek Web';
  } else if (dedicatedOAuthProvider && submitBtn) {
    submitBtn.type = 'button';
    submitBtn.disabled = true;
    submitBtn.textContent = 'Complete OAuth Above';
  }

  if (cancelBtn) {
    cancelBtn.onclick = () => {
      if (isSavingProvider) return;
      closeModal();
    };
  }

  form.onsubmit = async (event) => {
    event.preventDefault();
    if (dedicatedOAuthProvider) {
      if (provId === 'zcode') {
        const isManual = form.querySelector('.mode-tab[data-tab="zcode-manual"]')?.classList.contains('active');
        if (!isManual) return;
      } else {
        let flowBtn = null;
        if (provId === 'grok-cli') flowBtn = form.querySelector('#btn-start-grok-device');
        else flowBtn = form.querySelector('#btn-exchange-cline-code');
        if (flowBtn && !flowBtn.disabled) flowBtn.click();
        return;
      }
    }
    if (isSavingProvider) return;

    isSavingProvider = true;
    submitBtn.disabled = true;
    cancelBtn.disabled = true;
    const originalBtnHtml = submitBtn.innerHTML;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving Account...';
    form.querySelector('.form-error').textContent = '';

    const values = Object.fromEntries(new FormData(form).entries());
    const selectedProv = provId;
    const meta = KNOWN_PROVIDER_CATALOG.find((p) => p.id === selectedProv) || { authType: 'apikey' };
    const authType = meta.authType || 'apikey';

    // Bulk Codex Token Import (>1 non-JSON lines)
    if (selectedProv === 'codex' && values.oauthToken && !values.oauthToken.trim().startsWith('{')) {
      const tokenLines = values.oauthToken.split('\n').map((l) => l.trim()).filter(Boolean);
      if (tokenLines.length > 1) {
        try {
          const res = await fetch(`${apiBase}/api/oauth/codex/bulk-import`, {
            method: 'POST',
            headers: { ...headers, 'Content-Type': 'application/json' },
            body: JSON.stringify({
              tokens: tokenLines.map((t, i) => ({ accessToken: t, name: values.name ? `${values.name} #${i + 1}` : '' }))
            })
          });
          const data = await res.json().catch(() => ({}));
          if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);
          showToast(`Imported ${data.count ?? 0} of ${tokenLines.length} Codex accounts`, data.count === tokenLines.length ? 'success' : 'error');
          await finishOAuthConnect(selectedProv);
        } catch (err) {
          form.querySelector('.form-error').textContent = `Codex bulk import error: ${err.message}`;
        } finally {
          isSavingProvider = false;
          if (document.body.contains(form)) {
            submitBtn.disabled = false;
            submitBtn.innerHTML = originalBtnHtml;
            cancelBtn.disabled = false;
          }
        }
        return;
      }
    }

    // Bulk API Key Import Mode
    const activeTab = form.querySelector('.mode-tab.active');
    const isBulk = activeTab && activeTab.dataset.tab === 'bulk' && values.bulkKeys?.trim();

    if (isBulk) {
      const lines = values.bulkKeys.split('\n').map((l) => l.trim()).filter(Boolean);
      if (!lines.length) {
        form.querySelector('.form-error').textContent = 'Please paste at least one key for bulk import';
        isSavingProvider = false;
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
        cancelBtn.disabled = false;
        return;
      }

      try {
        const connections = lines.map((line) => {
          const split = line.indexOf('|');
          const bulkData = { apiKey: (split < 0 ? line : line.slice(split + 1)).trim() };
          if (selectedProv === 'mistral') {
            bulkData.providerSpecificData = { poolMode: values.poolMode || 'vibe,apikey' };
          }
          return {
            provider: selectedProv,
            name: split < 0 ? '' : line.slice(0, split).trim(),
            authType: 'apikey',
            priority: values.priority ? Number(values.priority) : undefined,
            data: JSON.stringify(bulkData)
          };
        });
        const parts = await postInChunks(connections, '/api/providers/bulk-create', (part) => ({ connections: part, namePrefix: values.name || '' }));
        const sum = (field) => parts.reduce((total, part) => total + (part[field] || 0), 0);
        const failures = parts.flatMap((part) => part.errors || []);
        const summary = [
          `Added ${sum('created')} of ${lines.length} keys`,
          sum('skipped') ? `${sum('skipped')} already existed` : '',
          failures.length ? `${failures.length} failed (${failures[0].id}: ${failures[0].error})` : ''
        ].filter(Boolean).join(', ');
        showToast(summary, failures.length ? 'error' : 'success');
        await finishOAuthConnect(selectedProv);
      } catch (err) {
        form.querySelector('.form-error').textContent = `Bulk import error: ${err.message}`;
      } finally {
        isSavingProvider = false;
        if (document.body.contains(form)) {
          submitBtn.disabled = false;
          submitBtn.innerHTML = originalBtnHtml;
          cancelBtn.disabled = false;
        }
      }
      return;
    }

    let authTypeToSave = 'apikey';
    const dataObj = {};

    if (authType === 'noauth') {
      authTypeToSave = 'noauth';
      dataObj.baseUrl = values.baseUrl || meta.defaultUrl || 'http://localhost:11434';
      if (values.apiKey) dataObj.apiKey = values.apiKey;
      if (values.customModels) {
        dataObj.customModels = values.customModels.split(',').map((s) => s.trim()).filter(Boolean);
      }
    } else if (authType === 'free') {
      authTypeToSave = 'apikey';
      dataObj.apiKey = 'public';
      if (meta.defaultUrl) dataObj.baseUrl = meta.defaultUrl;
    } else if (authType === 'azure') {
      authTypeToSave = 'apikey';
      dataObj.apiKey = values.apiKey;
      dataObj.azureEndpoint = values.azureEndpoint;
      dataObj.apiVersion = values.apiVersion || '2025-04-01-preview';
      dataObj.deployment = values.deployment;
    } else if (authType === 'cloudflare') {
      authTypeToSave = 'apikey';
      dataObj.apiKey = values.apiKey;
      dataObj.accountId = values.accountId;
    } else if (authType === 'oauth') {
      authTypeToSave = 'oauth';
      let rawToken = (values.oauthToken || values.apiKey || '').trim();
      if (rawToken.startsWith('{') && rawToken.endsWith('}')) {
        try {
          const parsed = JSON.parse(rawToken);
          Object.assign(dataObj, parsed);
          const tok = parsed.access_token || parsed.accessToken || parsed.token || parsed.tokens?.access_token || rawToken;
          dataObj.apiKey = tok;
          dataObj.accessToken = tok;
          const refTok = parsed.refresh_token || parsed.refreshToken || parsed.tokens?.refresh_token;
          if (refTok) dataObj.refreshToken = refTok;
        } catch {
          dataObj.apiKey = rawToken;
          dataObj.accessToken = rawToken;
        }
      } else {
        dataObj.apiKey = rawToken;
        dataObj.accessToken = rawToken;
      }
      if (values.machineId) dataObj.machineId = values.machineId;
    } else if (selectedProv === 'deepseek-web' || authType === 'deepseek-web') {
      authTypeToSave = 'cookie';
      let rawUserToken = (values.deepseekUserToken || values.apiKey || '').trim();
      if (!rawUserToken) {
        form.querySelector('.form-error').textContent = 'Harap masukkan userToken dari chat.deepseek.com';
        isSavingProvider = false;
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
        cancelBtn.disabled = false;
        return;
      }
      let userToken = rawUserToken;
      if (rawUserToken.startsWith('{') && rawUserToken.includes('"value"')) {
        try {
          const parsed = JSON.parse(rawUserToken);
          if (parsed && parsed.value) userToken = parsed.value.trim();
        } catch {}
      }
      dataObj.apiKey = userToken;
      dataObj.userToken = userToken;
      const cookie = (values.deepseekCookie || '').trim();
      if (cookie) {
        dataObj.deepSeekCookie = cookie;
        dataObj.cookie = cookie;
        dataObj.sessionCookie = cookie;
      }
    } else if (selectedProv === 'zcode') {
      authTypeToSave = 'oauth';
      let manualToken = (values.zcodeManualToken || values.apiKey || '').trim();
      if (!manualToken) {
        form.querySelector('.form-error').textContent = 'Harap masukkan Plan JWT atau Access Token ZCode';
        isSavingProvider = false;
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
        cancelBtn.disabled = false;
        return;
      }
      dataObj.apiKey = manualToken;
      dataObj.accessToken = manualToken;
      if (values.manualName) values.name = values.manualName;
      if (values.manualPriority) values.priority = values.manualPriority;
    } else if (authType === 'cookie') {
      authTypeToSave = 'cookie';
      dataObj.sessionCookie = values.sessionCookie;
      dataObj.apiKey = values.sessionCookie;
    } else if (authType === 'custom-openai' || authType === 'custom-anthropic') {
      authTypeToSave = 'apikey';
      dataObj.baseUrl = values.baseUrl;
      if (values.apiKey) dataObj.apiKey = values.apiKey;
      if (values.defaultModel) dataObj.defaultModel = values.defaultModel;
      if (values.customModels) {
        dataObj.customModels = values.customModels.split(',').map((s) => s.trim()).filter(Boolean);
      }
    } else {
      authTypeToSave = 'apikey';
      dataObj.apiKey = values.apiKey;
      if (values.baseUrl) dataObj.baseUrl = values.baseUrl;
      const psd = {};
      if (values.poolMode) psd.poolMode = values.poolMode;
      if (values.clientVersion && values.clientVersion.trim()) psd.clientVersion = values.clientVersion.trim();
      if (Object.keys(psd).length > 0) {
        dataObj.providerSpecificData = psd;
      }
    }

    try {
      const response = await fetch(`${apiBase}/api/providers`, {
        method: 'POST',
        headers: { ...headers, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          provider: selectedProv,
          name: values.name?.trim() || undefined,
          authType: authTypeToSave,
          email: values.email || undefined,
          priority: values.priority ? Number(values.priority) : undefined,
          data: JSON.stringify(dataObj)
        })
      });
      const payload = await response.json();
      if (!response.ok) throw new Error(payload.error || `${response.status} ${response.statusText}`);
      showToast(`Account connected to ${selectedProv}!`, 'success');
      await finishOAuthConnect(selectedProv);
    } catch (err) {
      form.querySelector('.form-error').textContent = err.message;
    } finally {
      isSavingProvider = false;
      if (document.body.contains(form)) {
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
        cancelBtn.disabled = false;
      }
    }
  };
}

function bindProviderGroupActions() {
  const addOpenAINodeBtn = document.querySelector('#btn-add-openai-node');
  if (addOpenAINodeBtn) {
    addOpenAINodeBtn.onclick = () => openCompatibleNodeModal('openai');
  }

  const addAnthropicNodeBtn = document.querySelector('#btn-add-anthropic-node');
  if (addAnthropicNodeBtn) {
    addAnthropicNodeBtn.onclick = () => openCompatibleNodeModal('anthropic');
  }

  document.querySelectorAll('[data-open-provider]').forEach((card) => {
    card.onclick = () => {
      const provId = card.dataset.openProvider;
      if (provId) setView(`provider/${provId}`);
    };
  });

  document.querySelectorAll('[data-provider-page]').forEach((button) => {
    button.onclick = async () => {
      providerCurrentPage = Math.max(1, Number(button.dataset.providerPage) || 1);
      await renderView('providers', { keepContent: true, anchorEl: button, anchorSelector: '.aliases-pagination-bar' });
    };
  });
}
function openCompatibleNodeModal(variant = 'openai', existingNode = null) {
  const isAnthropic = variant === 'anthropic' || (existingNode && existingNode.type === 'anthropic-compatible');
  const isEdit = !!existingNode;
  const existing = document.querySelector('#compatible-node-modal');
  if (existing) existing.remove();

  const title = isEdit
    ? `Edit ${isAnthropic ? 'Anthropic' : 'OpenAI'} Compatible Node`
    : `Add ${isAnthropic ? 'Anthropic' : 'OpenAI'} Compatible Node`;
  const defaultBaseUrl = isAnthropic ? 'https://api.anthropic.com/v1' : 'https://api.openai.com/v1';

  const html = `
    <div id="compatible-node-modal" class="modal-backdrop">
      <div class="cyber-modal-card" style="max-width:520px;" role="dialog" aria-modal="true" aria-label="${escapeHtml(title)}">
        <div class="cyber-modal-head">
          <div>
            <span class="kicker">Custom Runtime Node</span>
            <h3>${escapeHtml(title)}</h3>
          </div>
          <button type="button" class="alias-modal-close" id="btn-close-node-modal" aria-label="Close">&times;</button>
        </div>
        <form id="compatible-node-form" class="inline-form" style="margin:0; border:0; border-radius:0; box-shadow:none; padding:18px;">
          <label>
            Node Name
            <input name="name" value="${escapeHtml(existingNode?.name || '')}" placeholder="${isAnthropic ? 'Anthropic Compatible (Prod)' : 'OpenAI Compatible (Prod)'}" required />
            <small class="card-subtitle">A friendly display label for this custom endpoint node.</small>
          </label>

          <label>
            Internal Node Identifier (not public model prefix)
            <input name="prefix" value="${escapeHtml(existingNode?.prefix || '')}" placeholder="${isAnthropic ? 'ac-prod' : 'oc-prod'}" required />
            <small class="card-subtitle">Used only for internal provider mapping. Clients can use published aliases only.</small>
          </label>

          ${!isAnthropic ? `
            <label>
              API Type
              <select name="apiType">
                <option value="chat" ${existingNode?.apiType === 'chat' ? 'selected' : ''}>Chat Completions (/v1/chat/completions)</option>
                <option value="responses" ${existingNode?.apiType === 'responses' ? 'selected' : ''}>Responses API (/v1/responses)</option>
              </select>
            </label>
          ` : ''}

          <label>
            Base URL
            <input name="baseUrl" value="${escapeHtml(existingNode?.baseUrl || defaultBaseUrl)}" placeholder="${escapeHtml(defaultBaseUrl)}" required />
            <small class="card-subtitle">Use the base URL (ending in /v1).</small>
          </label>

          <div class="builder-section">
            <span class="kicker">Connectivity Check (Optional)</span>
            <div class="ui-row" style="margin-top:4px;">
              <input type="password" id="node-check-key" placeholder="API Key for test (optional)" style="flex:1;" />
              <button type="button" class="secondary-button" id="btn-validate-node">Test Connection</button>
            </div>
            <p id="node-validate-status" class="ui-mono-muted" style="margin:0;"></p>
          </div>

          <p class="form-error" id="node-modal-error" style="margin:0;"></p>

          <div class="cyber-modal-actions" style="margin:4px -18px -18px;">
            <button type="button" class="cancel-button" id="btn-cancel-node-modal">Cancel</button>
            <button type="submit" class="solid-button" id="btn-submit-node-modal">${isEdit ? 'Save Changes' : 'Create Node'}</button>
          </div>
        </form>
      </div>
    </div>
  `;

  document.body.insertAdjacentHTML('beforeend', html);
  const modalEl = document.querySelector('#compatible-node-modal');
  const form = modalEl.querySelector('#compatible-node-form');
  const closeBtn = modalEl.querySelector('#btn-close-node-modal');
  const cancelBtn = modalEl.querySelector('#btn-cancel-node-modal');
  const submitBtn = modalEl.querySelector('#btn-submit-node-modal');
  const valBtn = modalEl.querySelector('#btn-validate-node');
  const valStatus = modalEl.querySelector('#node-validate-status');
  const errEl = modalEl.querySelector('#node-modal-error');

  const onEscNode = (e) => {
    if (e.key === 'Escape') cleanup();
  };
  const cleanup = () => {
    document.removeEventListener('keydown', onEscNode);
    modalEl.remove();
  };
  document.addEventListener('keydown', onEscNode);
  modalEl.addEventListener('click', (e) => {
    if (e.target === modalEl) cleanup();
  });
  if (closeBtn) closeBtn.onclick = cleanup;
  if (cancelBtn) cancelBtn.onclick = cleanup;

  if (valBtn) {
    valBtn.onclick = async () => {
      const baseUrl = form.querySelector('[name="baseUrl"]').value.trim();
      const apiKey = form.querySelector('#node-check-key').value.trim();
      if (!baseUrl) {
        valStatus.style.color = 'var(--danger-text)';
        valStatus.textContent = 'Please enter Base URL first';
        return;
      }
      valBtn.disabled = true;
      valStatus.style.color = 'var(--lime)';
      valStatus.innerHTML = '<span class="spinner-icon"></span> Testing connection...';
      try {
        const res = await fetch(`${apiBase}/api/provider-nodes/validate`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({
            baseUrl,
            apiKey,
            type: isAnthropic ? 'anthropic-compatible' : 'openai-compatible'
          })
        });
        const resText = await res.text();
        let data = {};
        try { data = JSON.parse(resText); } catch {}
        
        if (data.valid) {
          valStatus.style.color = 'var(--lime)';
          valStatus.textContent = '✓ Endpoint reachable and responsive';
        } else {
          let errStr = '';
          if (typeof data.error === 'string') {
            errStr = data.error;
          } else if (data.error && typeof data.error.message === 'string') {
            errStr = data.error.message;
          } else if (typeof data.message === 'string') {
            errStr = data.message;
          } else if (typeof data.error === 'object') {
            errStr = JSON.stringify(data.error);
          }
          if (!errStr) errStr = resText || (res.status !== 200 ? `HTTP ${res.status}` : 'Unknown validation error');
          valStatus.style.color = 'var(--danger-text)';
          valStatus.textContent = `✕ Connection test failed: ${errStr}`;
        }
      } catch (err) {
        valStatus.style.color = 'var(--danger-text)';
        valStatus.textContent = `✕ Test error: ${err.message}`;
      } finally {
        valBtn.disabled = false;
      }
    };
  }

  form.onsubmit = async (e) => {
    e.preventDefault();
    const values = Object.fromEntries(new FormData(form).entries());
    submitBtn.disabled = true;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving...';
    errEl.textContent = '';
    try {
      const payload = {
        name: values.name.trim(),
        prefix: values.prefix.trim(),
        baseUrl: values.baseUrl.trim(),
        type: isAnthropic ? 'anthropic-compatible' : 'openai-compatible'
      };
      if (!isAnthropic && values.apiType) {
        payload.apiType = values.apiType;
      }

      const url = isEdit ? `${apiBase}/api/provider-nodes/${existingNode.id}` : `${apiBase}/api/provider-nodes`;
      const method = isEdit ? 'PUT' : 'POST';

      const res = await fetch(url, {
        method,
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      const resText = await res.text();
      let data = {};
      try { data = JSON.parse(resText); } catch {}
      if (!res.ok) throw new Error(data.error || resText || `${res.status} ${res.statusText}`);

      showToast(isEdit ? 'Compatible node updated!' : 'Compatible node created!', 'success');
      cleanup();
      await renderView('providers');
    } catch (err) {
      errEl.textContent = err.message;
    } finally {
      submitBtn.disabled = false;
      submitBtn.innerHTML = isEdit ? 'Save Changes' : 'Create Node';
    }
  };
}
// ─────────────────────────────────────────────────────────────
// 5. OTHER PAGES (Combos, Keys, Usage, Logs, Pools, Tools, Chat)
// ─────────────────────────────────────────────────────────────
function parseComboModels(raw) {
  if (!raw) return [];
  if (Array.isArray(raw)) return raw;
  try {
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed : [String(raw)];
  } catch {
    return [String(raw)];
  }
}

function renderCombos(payload) {
  const rows = payload.combos || [];
  const comboAliases = Object.fromEntries(Object.entries(payload.modelAliases || {}).filter(([, target]) => String(target).startsWith('combo:')));
  if (!rows.length) return emptySurface('No route combos configured. Click "+ Create combo" to compose a fallback or round-robin route.');
  return `
    <div class="data-table-container">
      <table class="data-table api-keys-table">
        <thead>
          <tr>
            <th>Strategy</th>
            <th>Combo Name</th>
            <th>Public Alias</th>
            <th>Models Pipeline Sequence</th>
            <th class="table-cell-actions">Actions</th>
          </tr>
        </thead>
        <tbody>
          ${rows.map((item) => {
            const models = parseComboModels(item.models);
            const aliasRecord = findComboAliasRecord(payload.modelAliasRecords, item.name);
            const strategyClass = item.strategy === 'fallback' ? 'active' : item.strategy === 'round-robin' ? 'purple' : 'active';
            return `
              <tr>
                <td><span class="table-badge ${strategyClass}">${escapeHtml(sentenceCase(item.strategy || 'fallback'))}</span></td>
                <td><strong style="color:var(--text-bright); font-size:12px;">${escapeHtml(item.name)}</strong></td>
                <td><code class="model-id-code" style="color:var(--lime);">${escapeHtml(aliasRecord?.alias || Object.entries(comboAliases).find(([, target]) => target === `combo:${item.name}`)?.[0] || 'not published')}</code>${String(aliasRecord?.systemPrompt || '').trim() ? ' <span class="table-badge active" title="A system prompt is injected into every request">System prompt</span>' : ''}</td>
                <td>
                  <div style="display:flex; align-items:center; flex-wrap:wrap; gap:4px;">
                    ${models.map((m, idx) => `
                      <span style="display:inline-flex; align-items:center; gap:4px;">
                        <code class="model-id-code" style="font-size:12px;" title="${escapeHtml(m)}">${escapeHtml(withProviderNames(m))}</code>
                        ${idx < models.length - 1 ? '<span style="color:var(--dim); font-size:12px;">&rarr;</span>' : ''}
                      </span>
                    `).join('')}
                  </div>
                </td>
                <td class="table-cell-actions">
                  <button class="secondary-button" data-edit-combo="${escapeHtml(item.id)}">Edit Flow</button>
                  <button class="danger-button" data-delete="orchestrator" data-id="${escapeHtml(item.id)}">Delete</button>
                </td>
              </tr>
            `;
          }).join('')}
        </tbody>
      </table>
    </div>
  `;
}

let keyScopeFilter = 'all';
let keyCurrentPage = 1;
let keyPageSize = 25;
let keyAccountTypeFilter = 'all';
let keyCreatedFrom = '';
let keyCreatedTo = '';

function getKeysRequestPath(page = keyCurrentPage) {
  const params = new URLSearchParams({ page, pageSize: keyPageSize, scope: keyScopeFilter });
  if (keyAccountTypeFilter !== 'all') params.set('accountTypeId', keyAccountTypeFilter);
  if (keyCreatedFrom) params.set('createdFrom', keyCreatedFrom);
  if (keyCreatedTo) params.set('createdTo', keyCreatedTo);
  return `/api/keys?${params.toString()}`;
}

function getKeyScope() {
  return 'gateway';
}

function keyLimitSummary(item) {
  const parts = [];
  if (item.tokenBudget) parts.push(`${formatTokenAmount(item.tokensUsed)} of ${formatTokenAmount(item.tokenBudget)} tokens used`);
  const { expiresAt } = parseRestrictionsObject(item.restrictions);
  if (expiresAt) parts.push(formatTimeLeft(expiresAt));
  return parts.length ? `<small class="key-limits">${escapeHtml(parts.join(', '))}</small>` : '';
}

// Expiry and budget have their own line, so only the other rules are listed here.
function keyPolicyMarkup(item) {
  const policy = parseRestrictionsObject(item.restrictions);
  const rate = policy.rateLimit || {};
  const rules = [
    policy.allowedModels.length && `Models: ${policy.allowedModels.join(', ')}`,
    policy.allowedPrefixes.length && `Prefixes: ${policy.allowedPrefixes.join(', ')}`,
    policy.allowedProviders.length && `Providers: ${policy.allowedProviders.join(', ')}`,
    policy.blockedModels.length && `Blocked: ${policy.blockedModels.join(', ')}`,
    rate.requestsPerMinute > 0 && `${rate.requestsPerMinute} req/min`,
    rate.tokensPerDay > 0 && `${formatTokenAmount(rate.tokensPerDay)} tokens/day`
  ].filter(Boolean).join('; ');
  if (rules) return `<span class="policy-text" title="${escapeHtml(rules)}">${escapeHtml(rules)}</span>`;
  return keyLimitSummary(item) ? '' : '<span class="policy-text">No restrictions</span>';
}

function renderKeys(payload) {
  const allRows = payload.keys || [];
  const rows = allRows;
  const scopeCounts = { all: allRows.length, gateway: allRows.length };
  return `
    <div class="card" style="padding:14px; margin-bottom:10px;">
      <div style="display:flex; justify-content:space-between; align-items:center; gap:10px; flex-wrap:wrap;">
        <p style="font-size:12px; color:var(--muted); margin:0;">Encrypted at rest (AES-256-GCM) and restricted to your authenticated session. Rotate legacy hash-only keys to copy them.</p>
        <span class="table-badge purple">${Number(payload.total || allRows.length)} keys</span>
      </div>
      <div style="display:flex; gap:6px; flex-wrap:wrap; margin-top:10px;">
        ${[['all','All'],['gateway','Gateway']].map(([scope, label]) => `<button type="button" class="alias-filter-chip ${keyScopeFilter === scope ? 'active' : ''}" data-key-scope="${scope}">${label} (${scopeCounts[scope]})</button>`).join('')}
      </div>
      <div class="api-key-filters">
        <label>Account Type<select data-key-account-type><option value="all" ${keyAccountTypeFilter === 'all' ? 'selected' : ''}>All account types</option><option value="administrator" ${keyAccountTypeFilter === 'administrator' ? 'selected' : ''}>Administrator</option><option value="user" ${keyAccountTypeFilter === 'user' ? 'selected' : ''}>User</option><option value="paid_user" ${keyAccountTypeFilter === 'paid_user' ? 'selected' : ''}>Paid User</option><option value="bansos_creator" ${keyAccountTypeFilter === 'bansos_creator' ? 'selected' : ''}>Bansos Creator</option></select></label>
        <label>Generated from<input type="date" data-key-created-from value="${escapeHtml(keyCreatedFrom)}"></label>
        <label>Generated to<input type="date" data-key-created-to value="${escapeHtml(keyCreatedTo)}"></label>
        <button type="button" class="secondary-button filter-apply" data-key-filter-apply>Apply Filters</button>
        <button type="button" class="secondary-button filter-clear" data-key-filter-clear>Clear</button>
      </div>
    </div>
    <div class="data-table-container paginated-surface">
      <table class="data-table">
        <thead>
          <tr>
            <th>Status</th>
            <th>Name</th>
            <th>Key</th>
            <th>Account type</th>
            <th>Limits</th>
            <th class="table-cell-actions">Actions</th>
          </tr>
        </thead>
        <tbody>
          ${rows.length ? rows.map((item, rowIndex) => `
            <tr class="usage-row-enter" style="--row-i:${Math.min(rowIndex, 24)}">
              <td>
                <span class="table-badge ${item.isActive === 1 ? 'active' : 'inactive'}">
                  ${item.isActive === 1 ? 'Active' : 'Inactive'}
                </span>
              </td>
              <td><strong>${escapeHtml(item.name || 'Unnamed key')}</strong></td>
              <td>
                <div style="display:flex; align-items:center; gap:6px; flex-wrap:wrap;">
                  <span class="table-cell-mono" style="color:var(--text);">${escapeHtml(item.key || '***')}</span>
                  ${item.recoverable ? `
                                        <button type="button" class="secondary-button" data-copy-key="${escapeHtml(item.id)}" title="Securely reveal &amp; copy to clipboard">Copy</button>
                    <button type="button" class="secondary-button" data-reveal-key="${escapeHtml(item.id)}" title="View full key (auto-clears in 30s)">View</button>
                  ` : `
                    <span style="font-size:12px; color:var(--muted);" title="Legacy hash-only secret. Click Rotate to generate a recoverable encrypted key.">create-only secret</span>
                  `}
                </div>
              </td>
              <td>${escapeHtml(sentenceCase(String(item.accountTypeId || 'administrator').replaceAll('_', ' ')))}</td>
              <td>
                ${keyPolicyMarkup(item)}
                ${keyLimitSummary(item)}
              </td>
              <td class="table-cell-actions">
                ${item.bansosId ? '<button type="button" class="secondary-button" data-open-bansos>Manage in Bansos</button>' : `
                <button type="button" class="secondary-button" data-rotate-key="${escapeHtml(item.id)}" title="Generate a new encrypted secret for this key">Rotate</button>
                <button class="secondary-button" data-edit-key="${escapeHtml(item.id)}">Edit</button>
                <button class="danger-button" data-delete="keys" data-id="${escapeHtml(item.id)}">Delete</button>`}
              </td>
            </tr>
          `).join('') : '<tr><td colspan="6" style="padding:18px; text-align:center; color:var(--muted);">No API keys match the current filters.</td></tr>'}
        </tbody>
      </table>
    </div>
    <div class="aliases-pagination-bar api-keys-pagination">
      <span>Page <strong>${Number(payload.page || 1)}</strong> / <strong>${Number(payload.totalPages || 1)}</strong> · ${Number(payload.total || allRows.length)} total keys</span>
      <div class="aliases-pagination-controls">
        <button type="button" class="alias-page-btn" data-key-page="${Math.max(1, Number(payload.page || 1) - 1)}" ${Number(payload.page || 1) <= 1 ? 'disabled' : ''}>&larr; Prev</button>
        <button type="button" class="alias-page-btn" data-key-page="${Number(payload.page || 1) + 1}" ${Number(payload.page || 1) >= Number(payload.totalPages || 1) ? 'disabled' : ''}>Next &rarr;</button>
      </div>
    </div>
  `;
}


function renderAccountTypes(payload) {
  const accountTypes = (payload && payload.accountTypes) || [];
  const modelAliases = (payload && payload.modelAliases) || [];

  return `
    <div class="card" style="padding:12px 16px; margin-bottom:12px;">
      <div style="display:flex; justify-content:space-between; align-items:center; gap:10px; flex-wrap:wrap;">
        <p style="font-size:12px; color:var(--muted); margin:0;">
          Model restrictions, rate limits, and token-saver policies are enforced at the tier level for assigned gateway API keys.
        </p>
        <span class="table-badge purple">${accountTypes.length} tiers</span>
      </div>
    </div>

    ${renderTiersList(accountTypes, modelAliases)}
  `;
}

function renderTiersList(accountTypes, modelAliases) {
  if (!accountTypes.length) return emptySurface('No account types configured.');

  return `
    <div class="data-table-container card">
      <table class="data-table">
        <thead>
          <tr>
            <th style="width:90px;">Status</th>
            <th>Tier ID &amp; Name</th>
            <th>Quota Mode</th>
            <th>Token Limits</th>
            <th>Rate Limit</th>
            <th>Feature Flags</th>
            <th class="table-cell-actions">Tier Governance</th>
          </tr>
        </thead>
        <tbody>
          ${accountTypes.map((typ) => {
            const isSystem = typ.isSystem === 1;
            return `
              <tr id="tier-row-${escapeHtml(typ.id)}">
                <td>
                  <span class="table-badge ${typ.isActive === 1 ? 'active' : 'inactive'}">
                    ${typ.isActive === 1 ? 'Active' : 'Inactive'}
                  </span>
                  ${isSystem ? '<span class="table-badge purple" style="margin-top:4px;">System</span>' : ''}
                </td>
                <td>
                  <strong style="color:var(--text-bright);">${escapeHtml(typ.name)}</strong>
                  <code style="display:block; font-size:12px; color:var(--muted); font-family:var(--mono);">${escapeHtml(typ.id)}</code>
                  ${typ.description ? `<small style="display:block; font-size:12px; color:var(--muted); margin-top:2px;">${escapeHtml(typ.description)}</small>` : ''}
                </td>
                <td>
                  <span class="table-badge">
                    ${escapeHtml(typ.quotaMode || 'unlimited')}
                  </span>
                </td>
                <td>
                  <div style="font-size:12px; font-family:var(--mono);">
                    <div>Daily: <strong>${typ.dailyTokenLimit > 0 ? formatTokenCount(typ.dailyTokenLimit) : 'Unlimited'}</strong></div>
                    <div style="color:var(--muted); font-size:12px;">Monthly: ${typ.monthlyTokenLimit > 0 ? formatTokenCount(typ.monthlyTokenLimit) : 'Unlimited'}</div>
                  </div>
                </td>
                <td>
                  <span style="font-size:12px; font-family:var(--mono);">
                    ${typ.requestsPerMinute > 0 ? `${typ.requestsPerMinute} req/min` : 'Unlimited'}
                  </span>
                </td>
                <td>
                  <div style="display:flex; gap:4px; flex-wrap:wrap; font-size:12px;">
                    <span class="table-badge ${typ.allowRTK ? 'active' : 'inactive'}">RTK</span>
                    <span class="table-badge ${typ.allowCaveman ? 'active' : 'inactive'}">Caveman</span>
                    <span class="table-badge ${typ.allowPonytail ? 'active' : 'inactive'}">Ponytail</span>
                  </div>
                </td>
                <td class="table-cell-actions">
                  ${typ.id === 'administrator' ? `
                    <span class="table-badge green">All Models Permitted</span>
                  ` : `
                    <button class="solid-button" data-manage-tier-models="${escapeHtml(typ.id)}" data-tier-name="${escapeHtml(typ.name)}">
                      Manage Models
                    </button>
                  `}
                  <button class="secondary-button" data-edit-tier="${escapeHtml(typ.id)}">
                    Edit Tier
                  </button>
                  ${!isSystem ? `
                    <button class="danger-button" data-delete-tier="${escapeHtml(typ.id)}">
                      Delete
                    </button>
                  ` : ''}
                </td>
              </tr>
            `;
          }).join('')}
        </tbody>
      </table>
    </div>
  `;
}

function openTierModal(tier = null) {
  const isEdit = Boolean(tier);
  let isSaving = false;

  const formHtml = `
    <form class="cyber-modal-card" id="tier-edit-form" role="dialog" aria-modal="true" style="max-width:560px;">
      <div class="cyber-modal-head">
        <div>
          <span class="kicker">Account Type Tier</span>
          <h3>${isEdit ? `Edit Tier: ${escapeHtml(tier.name)}` : 'Create New Account Type'}</h3>
        </div>
        <button type="button" class="alias-modal-close" id="btn-close-tier-modal" aria-label="Close">&times;</button>
      </div>

      <div class="cyber-modal-body">
        <div class="form-grid-2">
          <label>
            Tier Identifier (id)
            <input name="id" value="${escapeHtml(tier?.id || '')}" placeholder="e.g. pro_user" ${isEdit ? 'readonly style="opacity:0.7;"' : 'required'} />
          </label>
          <label>
            Tier Name
            <input name="name" value="${escapeHtml(tier?.name || '')}" placeholder="e.g. Pro User" required />
          </label>
        </div>

        <label>
          Description
          <input name="description" value="${escapeHtml(tier?.description || '')}" placeholder="Tier description and purpose" />
        </label>

        <div class="form-grid-2">
          <label>
            Quota Mode
            <select name="quotaMode">
              <option value="unlimited" ${(tier?.quotaMode || 'unlimited') === 'unlimited' ? 'selected' : ''}>Unlimited</option>
              <option value="custom" ${tier?.quotaMode === 'custom' ? 'selected' : ''}>Custom Token Quota</option>
            </select>
          </label>
          <label>
            Requests / Minute
            <input name="requestsPerMinute" type="number" min="0" value="${tier?.requestsPerMinute || 0}" placeholder="0 = Unlimited" />
          </label>
        </div>

        <div class="form-grid-2">
          <label>
            Daily Token Limit
            <input name="dailyTokenLimit" type="number" min="0" value="${tier?.dailyTokenLimit || 0}" placeholder="0 = Unlimited" />
          </label>
          <label>
            Monthly Token Limit
            <input name="monthlyTokenLimit" type="number" min="0" value="${tier?.monthlyTokenLimit || 0}" placeholder="0 = Unlimited" />
          </label>
        </div>

        <div class="ui-row" style="gap:14px; flex-wrap:wrap;">
          <label style="display:inline-flex; flex-direction:row; align-items:center; gap:6px; font-weight:500;">
            <input type="checkbox" name="allowRTK" ${tier?.allowRTK ? 'checked' : ''} style="width:auto;" /> Allow RTK Compression
          </label>
          <label style="display:inline-flex; flex-direction:row; align-items:center; gap:6px; font-weight:500;">
            <input type="checkbox" name="allowCaveman" ${tier?.allowCaveman ? 'checked' : ''} style="width:auto;" /> Allow Caveman Mode
          </label>
          <label style="display:inline-flex; flex-direction:row; align-items:center; gap:6px; font-weight:500;">
            <input type="checkbox" name="allowPonytail" ${tier?.allowPonytail ? 'checked' : ''} style="width:auto;" /> Allow Ponytail Mode
          </label>
          <label style="display:inline-flex; flex-direction:row; align-items:center; gap:6px; font-weight:500;">
            <input type="checkbox" name="isActive" ${tier?.isActive !== 0 ? 'checked' : ''} style="width:auto;" /> Active Tier
          </label>
        </div>
        <p class="form-error" style="margin:0;"></p>
      </div>

      <div class="cyber-modal-actions">
        <button type="button" class="cancel-button" id="btn-cancel-tier">Cancel</button>
        <button type="submit" class="solid-button" id="btn-save-tier">${isEdit ? 'Update Tier' : 'Create Tier'}</button>
      </div>
    </form>
  `;

  const { backdrop: modal, close } = mountModalBackdrop('tier-edit-modal', formHtml, () => !isSaving);
  const form = modal.querySelector('#tier-edit-form');

  modal.querySelector('#btn-close-tier-modal').onclick = () => { if (!isSaving) close(); };
  modal.querySelector('#btn-cancel-tier').onclick = () => { if (!isSaving) close(); };

  form.onsubmit = async (e) => {
    e.preventDefault();
    if (isSaving) return;
    isSaving = true;
    const saveBtn = form.querySelector('#btn-save-tier');
    saveBtn.disabled = true;
    saveBtn.innerHTML = '<span class="spinner-icon"></span> Saving...';
    form.querySelector('.form-error').textContent = '';

    const formData = new FormData(form);
    const body = {
      id: String(formData.get('id') || '').trim(),
      name: String(formData.get('name') || '').trim(),
      description: String(formData.get('description') || '').trim(),
      quotaMode: String(formData.get('quotaMode') || 'unlimited'),
      requestsPerMinute: Number(formData.get('requestsPerMinute')) || 0,
      dailyTokenLimit: Number(formData.get('dailyTokenLimit')) || 0,
      monthlyTokenLimit: Number(formData.get('monthlyTokenLimit')) || 0,
      allowRTK: formData.has('allowRTK'),
      allowCaveman: formData.has('allowCaveman'),
      allowPonytail: formData.has('allowPonytail'),
      isActive: formData.has('isActive') ? 1 : 0
    };

    try {
      const endpoint = isEdit ? `/api/admin/account-types/${encodeURIComponent(body.id)}` : '/api/admin/account-types';
      const method = isEdit ? 'PUT' : 'POST';
      const res = await fetch(`${apiBase}${endpoint}`, {
        method,
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);

      showToast(`Tier "${body.name}" saved successfully`, 'success');
      isSaving = false;
      close();
      await renderView('account-types');
    } catch (err) {
      isSaving = false;
      form.querySelector('.form-error').textContent = err.message;
      saveBtn.disabled = false;
      saveBtn.textContent = isEdit ? 'Update Tier' : 'Create Tier';
    }
  };
}

async function openManageTierModelsModal(tierId, tierName, allAliases = []) {
  const existing = document.querySelector('#manage-tier-models-modal');
  if (existing) existing.remove();

  let assignedAliases = [];
  try {
    const res = await fetch(`${apiBase}/api/admin/account-types/${encodeURIComponent(tierId)}/models`, { headers: getHeaders() });
    const payload = await res.json().catch(() => ({}));
    if (res.ok && Array.isArray(payload.aliases)) {
      assignedAliases = payload.aliases;
    }
  } catch {}

  const assignedSet = new Set(assignedAliases.map(a => a.toLowerCase()));
  const sortedAliases = [...allAliases].sort();

  const modalHtml = `
    <div id="manage-tier-models-modal" class="modal-backdrop">
      <div class="cyber-modal-card" style="max-width:650px; max-height:85vh; display:flex; flex-direction:column;">
        <div class="cyber-modal-head">
          <div>
            <span class="kicker">Model Restrictions &bull; Tier Level</span>
            <h3>Allowed Models: ${escapeHtml(tierName)}</h3>
            <p class="card-subtitle">
              Only checked published model aliases can be queried by users or keys assigned to this tier.
            </p>
          </div>
          <button type="button" class="alias-modal-close" id="btn-close-tier-models" aria-label="Close">&times;</button>
        </div>

        <div class="ui-stack" style="padding:16px 18px; min-height:0; flex:1;">
          <div class="ui-row">
            <input type="text" id="tier-model-search" placeholder="Search published aliases..." class="alias-modal-input" style="flex:1;" />
            <button type="button" class="secondary-button" id="btn-tier-select-all">Select All</button>
            <button type="button" class="secondary-button" id="btn-tier-deselect-all">Deselect All</button>
          </div>

          <div id="tier-models-grid" style="flex:1; overflow-y:auto; border:1px solid var(--line); border-radius:var(--radius-control); padding:10px; background:var(--surface-input); display:grid; grid-template-columns:repeat(auto-fill, minmax(200px, 1fr)); gap:6px; max-height:380px;">
            ${sortedAliases.length === 0 ? `
              <p class="card-subtitle" style="grid-column:1/-1; text-align:center; padding:20px 0;">No published model aliases found. Create aliases in Model Aliases view first.</p>
            ` : sortedAliases.map((alias) => `
              <label class="tier-model-checkbox-label provider-check-card">
                <input type="checkbox" class="tier-model-cb" value="${escapeHtml(alias)}" ${assignedSet.has(alias.toLowerCase()) ? 'checked' : ''} />
                <span style="overflow:hidden; text-overflow:ellipsis; white-space:nowrap; font:12px var(--mono);">${escapeHtml(alias)}</span>
              </label>
            `).join('')}
          </div>
          <p class="form-error" style="margin:0; text-align:right;"></p>
        </div>

        <div class="cyber-modal-actions" style="justify-content:space-between; align-items:center;">
          <span id="tier-models-selected-count" class="ui-mono-muted">
            ${assignedSet.size} of ${sortedAliases.length} models enabled
          </span>
          <div class="ui-row">
            <button type="button" class="cancel-button" id="btn-cancel-tier-models">Cancel</button>
            <button type="button" class="solid-button" id="btn-save-tier-models">Save Permissions</button>
          </div>
        </div>
      </div>
    </div>
  `;

  document.body.insertAdjacentHTML('beforeend', modalHtml);
  const modal = document.querySelector('#manage-tier-models-modal');
  const onEscTier = (e) => {
    if (e.key === 'Escape') close();
  };
  const close = () => {
    document.removeEventListener('keydown', onEscTier);
    modal.remove();
  };
  document.addEventListener('keydown', onEscTier);
  modal.addEventListener('click', (e) => {
    if (e.target === modal) close();
  });

  modal.querySelector('#btn-close-tier-models').onclick = close;
  modal.querySelector('#btn-cancel-tier-models').onclick = close;

  const searchInput = modal.querySelector('#tier-model-search');
  const countLabel = modal.querySelector('#tier-models-selected-count');
  const updateCount = () => {
    const checked = modal.querySelectorAll('.tier-model-cb:checked').length;
    countLabel.textContent = `${checked} of ${sortedAliases.length} models enabled`;
  };

  modal.querySelectorAll('.tier-model-cb').forEach(cb => cb.addEventListener('change', updateCount));

  searchInput.oninput = () => {
    const q = searchInput.value.trim().toLowerCase();
    modal.querySelectorAll('.tier-model-checkbox-label').forEach((label) => {
      const text = label.textContent.trim().toLowerCase();
      label.style.display = !q || text.includes(q) ? 'flex' : 'none';
    });
  };

  modal.querySelector('#btn-tier-select-all').onclick = () => {
    modal.querySelectorAll('.tier-model-cb').forEach(cb => { cb.checked = true; });
    updateCount();
  };
  modal.querySelector('#btn-tier-deselect-all').onclick = () => {
    modal.querySelectorAll('.tier-model-cb').forEach(cb => { cb.checked = false; });
    updateCount();
  };

  modal.querySelector('#btn-save-tier-models').onclick = async () => {
    const saveBtn = modal.querySelector('#btn-save-tier-models');
    saveBtn.disabled = true;
    saveBtn.innerHTML = '<span class="spinner-icon"></span> Saving...';
    modal.querySelector('.form-error').textContent = '';

    const selected = Array.from(modal.querySelectorAll('.tier-model-cb:checked')).map(cb => cb.value);

    try {
      const res = await fetch(`${apiBase}/api/admin/account-types/${encodeURIComponent(tierId)}/models`, {
        method: 'POST',
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ aliases: selected })
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);

      showToast(`Model permissions updated for ${tierName} (${selected.length} enabled)`, 'success');
      close();
    } catch (err) {
      modal.querySelector('.form-error').textContent = err.message;
      saveBtn.disabled = false;
      saveBtn.textContent = 'Save Permissions';
    }
  };
}

function bindAccountTypeActions(payload) {
  document.querySelectorAll('[data-edit-tier]').forEach((btn) => {
    btn.onclick = () => {
      const tierId = btn.dataset.editTier;
      const tier = (payload.accountTypes || []).find(t => t.id === tierId);
      if (tier) openTierModal(tier);
    };
  });

  document.querySelectorAll('[data-delete-tier]').forEach((btn) => {
    btn.onclick = async () => {
      const tierId = btn.dataset.deleteTier;
      if (!confirm(`Delete custom account type "${tierId}"?`)) return;
      try {
        const res = await fetch(`${apiBase}/api/admin/account-types/${encodeURIComponent(tierId)}`, {
          method: 'DELETE',
          headers: getHeaders()
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);
        showToast(`Account type "${tierId}" deleted`, 'success');
        await renderView('account-types');
      } catch (err) {
        alert(`Failed to delete tier: ${err.message}`);
      }
    };
  });

  document.querySelectorAll('[data-manage-tier-models]').forEach((btn) => {
    btn.onclick = () => {
      const tierId = btn.dataset.manageTierModels;
      const tierName = btn.dataset.tierName || tierId;
      openManageTierModelsModal(tierId, tierName, payload.modelAliases || []);
    };
  });
}


const PONYTAIL_LEVELS = [
  { id: 'lite', label: 'Lite', desc: 'Build asked, name lazier option' },
  { id: 'full', label: 'Full', desc: 'Ladder enforced: stdlib/native first' },
  { id: 'ultra', label: 'Ultra', desc: 'YAGNI extremist, deletion first' }
];

function normalizePonytailLevel(level) {
  const value = String(level || '').trim().toLowerCase();
  return PONYTAIL_LEVELS.some((item) => item.id === value) ? value : 'full';
}

function renderSettings(payload) {
  if (!payload) return emptySurface('No settings loaded');
  const source = JSON.stringify(payload, null, 2);
  const appearance = normalizeDashboardAppearance(payload);
  const ponytailLevel = normalizePonytailLevel(payload.ponytailLevel);
  const activePonytailMeta = PONYTAIL_LEVELS.find((item) => item.id === ponytailLevel) || PONYTAIL_LEVELS[1];
  const currentThemeMode = getThemeMode();
  return `
    <div class="aliases-deck-container">
      <!-- 1. Database Backup & Restore Card -->
      <div class="card" style="padding:18px;">
        <div class="card-top" style="border-bottom:1px solid var(--line); padding-bottom:10px; margin-bottom:14px;">
          <div>
            <span class="kicker">Migration &amp; Disaster Recovery</span>
            <h3 style="font-size:15px; margin:2px 0 0; color:var(--text-bright);">Database Backup &amp; Restore</h3>
          </div>
          <span class="table-badge purple">SQLite snapshot</span>
        </div>
        <p class="card-subtitle" style="margin-bottom:14px;">
          Export an entire snapshot of your SQLite database (all accounts, provider tokens, API keys, proxy pools, combos, and custom models) into a single backup JSON file, or restore from a previous backup.
        </p>
        <div class="ui-row">
          <button class="solid-button" id="btn-export-database" type="button">
            Export Full Database Backup
          </button>
          <label class="secondary-button" for="import-database-file">
            Restore Database Backup
          </label>
          <input id="import-database-file" type="file" accept="application/json" hidden />
          <span id="db-backup-status" class="ui-mono-muted"></span>
        </div>
      </div>

      ${renderMcpCard()}

      <!-- 2. Appearance & Branding Card -->
      <div class="card settings-surface appearance-surface" style="padding:18px;">
        <div class="card-top" style="border-bottom:1px solid var(--line); padding-bottom:10px; margin-bottom:14px;">
          <div>
            <span class="kicker">Visual System</span>
            <h3 style="font-size:15px; margin:2px 0 0; color:var(--text-bright);">Appearance &amp; Branding</h3>
          </div>
          <span class="table-badge purple">Persisted to SQLite</span>
        </div>
        <div class="ponytail-level-panel" style="margin-top:0; margin-bottom:14px;">
          <div class="ponytail-level-meta">
            <strong>Window Appearance Mode</strong>
            <span>Match macOS system theme automatically or lock Dark / Light surface mode.</span>
          </div>
          <div class="ponytail-level-pills" role="group" aria-label="Window appearance mode">
            <button type="button" class="ponytail-level-btn ${currentThemeMode === 'auto' ? 'active' : ''}" data-theme-choice="auto">Auto</button>
            <button type="button" class="ponytail-level-btn ${currentThemeMode === 'dark' ? 'active' : ''}" data-theme-choice="dark">Dark</button>
            <button type="button" class="ponytail-level-btn ${currentThemeMode === 'light' ? 'active' : ''}" data-theme-choice="light">Light</button>
          </div>
        </div>
        <div style="margin-bottom:14px;">
          <div style="margin-bottom:8px;">
            <strong style="display:block; font-size:13px; color:var(--text-bright);">Dark Theme Atmosphere</strong>
            <span style="font-size:12px; color:var(--muted);">Choose the tinted obsidian glass &amp; accent glow used in Dark mode.</span>
          </div>
          <div class="dark-preset-grid" role="group" aria-label="Dark theme atmosphere presets">
            ${Object.entries(DARK_PRESET_META).map(([id, item]) => `
              <button type="button" class="dark-preset-card ${getDarkPreset() === id ? 'active' : ''}" data-dark-preset-choice="${id}">
                <span class="dark-preset-swatch" style="background:${item.bg}; --swatch-accent:${item.accent};" aria-hidden="true"></span>
                <span class="dark-preset-copy">
                  <strong>${escapeHtml(item.name)}</strong>
                  <small>${escapeHtml(item.desc)}</small>
                </span>
              </button>
            `).join('')}
          </div>
        </div>
        <section class="appearance-panel">
          <div class="appearance-panel-head">
            <div>
              <span class="appearance-kicker">Identity</span>
              <h4>Branding</h4>
            </div>
          </div>
          <div class="branding-fields">
            <label class="setting-field" for="brand-name">Brand name
              <input id="brand-name" maxlength="80" value="${escapeHtml(appearance.brandName)}" />
            </label>
            <label class="setting-field" for="brand-subtitle-input">Subtitle
              <input id="brand-subtitle-input" maxlength="120" value="${escapeHtml(appearance.brandSubtitle)}" />
            </label>
          </div>
          <div class="branding-upload-grid">
            <div>
              <label class="file-dropzone compact" for="brand-icon-file"><span class="material-symbols-outlined">account_circle</span><span><strong>Brand icon</strong><small>PNG, JPG, or WebP · ≤ 2 MB</small></span></label>
              <input id="brand-icon-file" type="file" accept="image/png,image/jpeg,image/webp" hidden />
              <div class="branding-preview-wrap"><img id="brand-icon-preview" class="branding-preview" alt="Brand icon preview" /><button class="text-button" id="clear-brand-icon" type="button">Clear</button></div>
            </div>
            <div>
              <label class="file-dropzone compact" for="favicon-file"><span class="material-symbols-outlined">web</span><span><strong>Website icon</strong><small>PNG, JPG, or WebP · ≤ 256 KB</small></span></label>
              <input id="favicon-file" type="file" accept="image/png,image/jpeg,image/webp" hidden />
              <div class="branding-preview-wrap"><img id="favicon-preview" class="branding-preview favicon-preview" alt="Website icon preview" /><button class="text-button" id="clear-favicon" type="button">Clear</button></div>
            </div>
          </div>
        </section>
        <div class="appearance-actions">
          <span id="appearance-result" class="result-line" role="status" aria-live="polite"></span>
          <button class="solid-button" id="save-appearance" type="button">Save Appearance</button>
        </div>
      </div>

      <!-- 3. System Settings & Toggles Card -->
      <div class="card settings-surface" style="padding:18px;">
        <div class="card-top" style="border-bottom:1px solid var(--line); padding-bottom:10px; margin-bottom:14px;">
          <div>
            <span class="kicker">System Runtime</span>
            <h3 style="font-size:15px; margin:2px 0 0; color:var(--text-bright);">Optimization &amp; Token Savers</h3>
          </div>
          <div class="ui-row">
            <button class="cancel-button" id="export-settings" type="button">Export Settings JSON</button>
            <label class="cancel-button import-label" for="import-settings">Import Settings JSON</label>
            <input id="import-settings" type="file" accept="application/json" hidden />
          </div>
        </div>
        <div class="settings-toggles">
          <label><span>RTK compression</span><input type="checkbox" data-setting="rtkEnabled" ${payload.rtkEnabled ? 'checked' : ''} /></label>
          <label><span>Caveman mode</span><input type="checkbox" data-setting="cavemanEnabled" ${payload.cavemanEnabled ? 'checked' : ''} /></label>
          <label><span>Ponytail mode</span><input type="checkbox" data-setting="ponytailEnabled" ${payload.ponytailEnabled ? 'checked' : ''} /></label>
        </div>
        <div id="ponytail-level-controls" class="ponytail-level-panel ${payload.ponytailEnabled ? '' : 'is-inactive'}">
          <div class="ponytail-level-meta">
            <div class="ui-row">
              <strong>Lazy senior dev (Ponytail)</strong>
              <span id="ponytail-status-badge" class="table-badge ${payload.ponytailEnabled ? 'active' : 'inactive'}">${payload.ponytailEnabled ? 'On' : 'Off'}</span>
            </div>
            <span>Bias the model toward minimal code: YAGNI, reuse stdlib, deletion over addition</span>
          </div>
          <div class="ponytail-level-actions">
            <div class="ponytail-level-pills" role="group" aria-label="Ponytail level">
              ${PONYTAIL_LEVELS.map((lvl) => `
                <button
                  type="button"
                  class="ponytail-level-btn ${ponytailLevel === lvl.id ? 'active' : ''}"
                  data-ponytail-level="${lvl.id}"
                  title="${escapeHtml(lvl.desc)}"
                >${escapeHtml(lvl.label)}</button>
              `).join('')}
            </div>
            <small id="ponytail-level-desc" class="ponytail-level-desc">${escapeHtml(activePonytailMeta.desc)}</small>
          </div>
        </div>
        <div class="ponytail-level-panel">
          <div class="ponytail-level-meta">
            <strong>Usage history</strong>
            <span>Older request records are deleted automatically. Daily totals are kept.</span>
          </div>
          <select id="usage-retention" aria-label="Keep usage history for">
            ${[...new Set([0, 35, 60, 90, 180, 365, Number(payload.usageRetentionDays) || 0])].sort((a, b) => a - b).map((days) => `<option value="${days}" ${days === (Number(payload.usageRetentionDays) || 0) ? 'selected' : ''}>${days ? `Keep ${days} days` : 'Keep everything'}</option>`).join('')}
          </select>
        </div>
        <details class="settings-advanced-details">
          <summary>Advanced Raw Configuration (JSON)</summary>
          <textarea id="settings-json" rows="10" style="margin-top:10px;">${escapeHtml(source)}</textarea>
        </details>
        <div class="form-actions" style="margin-top:12px;">
          <button class="solid-button" id="save-settings" type="button">Save Settings</button>
        </div>
        <p id="settings-result" class="result-line"></p>
      </div>

      <!-- 4. Dashboard Password Security Card -->
      <div class="card" style="padding:18px;">
        <div class="card-top" style="border-bottom:1px solid var(--line); padding-bottom:10px; margin-bottom:14px;">
          <div>
            <span class="kicker">Dashboard Security</span>
            <h3 style="font-size:15px; margin:2px 0 0; color:var(--text-bright);">Change Dashboard Password</h3>
          </div>
          <span class="table-badge active">Encrypted SHA-256/salt</span>
        </div>
        <form id="change-password-form" class="inline-form" style="max-width:480px; border:0; padding:0; box-shadow:none; background:transparent; margin:0;">
          <label>
            Current Password
            <input type="password" name="currentPassword" placeholder="Current dashboard password" required />
          </label>
          <label>
            New Password
            <input type="password" name="newPassword" placeholder="12-128 characters" required minlength="12" maxlength="128" />
          </label>
          <div class="ui-row" style="margin-top:4px;">
            <button class="solid-button" type="submit" id="btn-change-password-submit">Update Password</button>
            <span id="change-password-status" class="ui-mono-muted"></span>
          </div>
        </form>
      </div>
    </div>
  `;
}

let aliasSearchQuery = '';
let aliasProviderFilter = 'all';
let aliasCurrentPage = 1;
let aliasPageSize = 25;
let cachedAliasesPayload = { aliases: {} };
let cachedProviderNodes = [];

// "round-robin" becomes "Round-robin". Keeps text already written with capitals.
function sentenceCase(value) {
  const text = String(value || '');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

// Custom providers have generated IDs such as openai-compatible-crl-56547. These
// show the name the user chose instead; the ID stays in tooltips and in data.
const providerName = (provId) => formatProviderBadge(provId).label;
function withProviderNames(text) {
  return String(text ?? '').replace(/(?:openai|anthropic)-compatible-[a-z0-9]+-\w+(?: #(?=\d))?/gi, (match) => {
    const numbered = match.endsWith(' #');
    return providerName(numbered ? match.slice(0, -2) : match) + (numbered ? '-' : '');
  });
}

function formatProviderBadge(provId) {
  if (!provId) return { label: 'Gateway', title: '', icon: '' };
  const raw = String(provId).trim();
  const lower = raw.toLowerCase();
  if (lower === '__combo__' || lower.startsWith('combo:')) {
    return { label: 'Combo', title: 'Orchestrator Combo Pipeline', icon: '🔀' };
  }

  // 1. Match against registered custom provider nodes
  const node = (cachedProviderNodes || []).find((n) => n && (n.id === raw || String(n.id || '').toLowerCase() === lower));
  if (node) {
    const isAnthropic = node.type === 'anthropic-compatible';
    const friendlyName = node.name || node.prefix || 'Node';
    const prefixHint = node.prefix ? ` (${node.prefix})` : '';
    const urlHint = node.baseUrl ? ` (${node.baseUrl})` : '';
    return {
      label: friendlyName,
      title: `${node.name || 'Node'}${prefixHint}${urlHint} [${node.id}]`,
      icon: isAnthropic ? '🎭' : '🔌'
    };
  }

  // 2. Match against official catalog
  const cat = (typeof KNOWN_PROVIDER_CATALOG !== 'undefined')
    ? KNOWN_PROVIDER_CATALOG.find((p) => p && (p.id === raw || String(p.id || '').toLowerCase() === lower || String(p.alias || '').toLowerCase() === lower))
    : null;
  if (cat) {
    return {
      label: cat.name || cat.id,
      title: `${cat.name || cat.id} (${cat.id})`,
      icon: cat.icon || '⚡'
    };
  }

  // 3. Fallback for raw UUID node IDs if not found in cache
  if (lower.startsWith('openai-compatible-') || lower.startsWith('anthropic-compatible-')) {
    const parts = raw.split('-');
    const shortId = parts[parts.length - 1] || raw;
    return {
      label: `Custom ${shortId.slice(0, 6)}`,
      title: raw,
      icon: lower.startsWith('anthropic') ? '🎭' : '🔌'
    };
  }

  return {
    label: raw,
    title: raw,
    icon: '⚡'
  };
}

const selectedAliases = new Set();

function renderAliases(payload) {
  if (payload && (payload.aliases || payload.records)) {
    const records = Array.isArray(payload.records) ? payload.records : [];
    const recordAliases = records.reduce((result, record) => {
      if (record.alias && record.provider && record.upstreamModel) result[record.alias] = record.provider === '__combo__' ? `combo:${record.upstreamModel}` : `${record.provider}/${record.upstreamModel}`;
      return result;
    }, {});
    cachedAliasesPayload = { ...payload, aliases: recordAliases };
  }
  if (payload && Array.isArray(payload.nodes)) {
    cachedProviderNodes = payload.nodes;
  }
  if (payload && payload.page != null) {
    aliasCurrentPage = Number(payload.page) || 1;
    aliasPageSize = Number(payload.pageSize) || aliasPageSize;
  }
  const allEntries = Object.entries(cachedAliasesPayload.aliases || {});
  const recordByAlias = new Map((cachedAliasesPayload.records || []).map((record) => [record.alias, record]));

  const serverPaged = payload && payload.page != null;
  const serverCounts = payload && payload.providerCounts && typeof payload.providerCounts === 'object' ? payload.providerCounts : null;
  const providerCounts = serverCounts ? { ...serverCounts } : {};
  let totalAll = serverCounts ? Number(payload.totalAll ?? allEntries.length) : allEntries.length;

  if (!serverCounts) {
    allEntries.forEach(([alias, target]) => {
      let prov = 'custom';
      if (target.includes('/')) prov = target.split('/')[0];
      else if (target.startsWith('combo:')) prov = '__combo__';
      providerCounts[prov] = (providerCounts[prov] || 0) + 1;
    });
  }

  // Apply local fallback filter only if server pagination isn't active
  const q = aliasSearchQuery.trim().toLowerCase();
  const filtered = serverPaged ? allEntries : allEntries.filter(([alias, target]) => {
    if (aliasProviderFilter !== 'all') {
      let prov = target.startsWith('combo:') ? '__combo__' : (target.includes('/') ? target.split('/')[0] : 'custom');
      if (prov !== aliasProviderFilter && prov.toLowerCase() !== aliasProviderFilter.toLowerCase()) return false;
    }
    if (q) {
      const provNode = (cachedProviderNodes || []).find((n) => n && n.id && target.toLowerCase().includes(n.id.toLowerCase()));
      const provName = provNode ? (provNode.name || provNode.prefix || '') : '';
      return alias.toLowerCase().includes(q) || target.toLowerCase().includes(q) || provName.toLowerCase().includes(q);
    }
    return true;
  });

  const totalPages = Math.max(1, payload && payload.totalPages != null
    ? Number(payload.totalPages)
    : (Math.ceil(filtered.length / aliasPageSize) || 1));
  if (aliasCurrentPage > totalPages) aliasCurrentPage = totalPages;
  if (aliasCurrentPage < 1) aliasCurrentPage = 1;

  const startIdx = (aliasCurrentPage - 1) * aliasPageSize;
  const endIdx = serverPaged ? startIdx + filtered.length : Math.min(startIdx + aliasPageSize, filtered.length);
  const pageItems = serverPaged ? filtered : filtered.slice(startIdx, endIdx);
  const displayTotal = serverPaged ? Number(payload.total || 0) : filtered.length;

  const pageAliasKeys = pageItems.map(([alias]) => alias);
  const pageSelectedCount = pageAliasKeys.filter((a) => selectedAliases.has(a)).length;
  const allOnPageSelected = pageAliasKeys.length > 0 && pageSelectedCount === pageAliasKeys.length;

  const providerTabs = Object.keys(providerCounts)
    .filter((p) => p !== 'all' && Number(providerCounts[p] || 0) > 0)
    .sort((a, b) => (providerCounts[b] || 0) - (providerCounts[a] || 0))
    .slice(0, 12);

  return `
    <div class="aliases-deck-container">
      <!-- 1. Toolbar Card -->
      <div class="aliases-toolbar-card">
        <div class="aliases-toolbar-top">
          <div class="aliases-search-box">
            <span class="material-symbols-outlined search-icon">search</span>
            <input type="text" id="alias-search-input" value="${escapeHtml(aliasSearchQuery)}" placeholder="Search aliases or models" />
          </div>

          <div style="display:flex; align-items:center; gap:8px; flex-wrap:wrap;">
            <span class="table-badge purple">
              ${(() => { const all = serverPaged ? totalAll : allEntries.length, shown = serverPaged ? displayTotal : filtered.length; return shown === all ? `${all} aliases` : `${shown} of ${all} aliases`; })()}
            </span>
            <button class="danger-button" id="btn-delete-selected-aliases" type="button" style="font-size:12px; padding:6px 12px; display:${selectedAliases.size > 0 ? 'inline-flex' : 'none'}; align-items:center; gap:4px;">
              <span class="material-symbols-outlined" style="font-size:16px;">delete</span> Delete selected (<span id="selected-alias-count">${selectedAliases.size}</span>)
            </button>
            ${totalAll > 0 ? `
              <button class="danger-button" id="btn-clear-all-aliases" type="button" style="display:inline-flex; align-items:center; gap:4px;">
                <span class="material-symbols-outlined" style="font-size:16px;">delete_sweep</span> Delete All (${totalAll})
              </button>
            ` : ''}
          </div>
        </div>

        <!-- Filter Chips -->
        <div class="aliases-filter-tabs">
          <button type="button" class="alias-filter-chip ${aliasProviderFilter === 'all' ? 'active' : ''}" data-filter-prov="all">
            All (${totalAll})
          </button>
          ${providerTabs.map((p) => {
            const meta = p === '__combo__' ? { label: 'Combo', title: 'Composite Combo', icon: '🔀' } : formatProviderBadge(p);
            return `
              <button type="button" class="alias-filter-chip ${aliasProviderFilter === p ? 'active' : ''}" data-filter-prov="${escapeHtml(p)}" title="${escapeHtml(meta.title || p)}">
                ${escapeHtml(meta.label)} (${providerCounts[p] || 0})
              </button>
            `;
          }).join('')}
        </div>
      </div>

      <!-- 2. Paginated Aliases Table -->
      <div class="data-table-container card paginated-surface" style="padding:0;">
        <table class="data-table">
          <thead>
            <tr>
              <th style="width:36px; text-align:center;">
                <input type="checkbox" id="alias-select-all" title="Select all aliases on this page" ${allOnPageSelected ? 'checked' : ''} />
              </th>
              <th>Public alias</th>
              <th>Provider</th>
              <th>Upstream model</th>
              <th>Context</th>
              <th>Status</th>
              <th class="table-cell-actions">Actions</th>
            </tr>
          </thead>
          <tbody>
            ${pageItems.length === 0 ? `
              <tr>
                <td colspan="7" style="text-align:center; color:var(--muted); padding:30px 14px;">
                  ${aliasSearchQuery || aliasProviderFilter !== 'all'
                    ? `No aliases match current filters.`
                    : `No model aliases configured yet. Click "+ Create New Alias" to expose a model.`}
                </td>
              </tr>
            ` : pageItems.map(([alias, target], rowIndex) => {
              const record = recordByAlias.get(alias);
              const active = !record || record.isActive !== 0;
              const isCombo = record?.provider === '__combo__' || String(target).startsWith('combo:');
              let targetProv = 'gateway';
              let upstreamModel = target;
              if (target.includes('/')) {
                const slashIdx = target.indexOf('/');
                targetProv = target.slice(0, slashIdx);
                upstreamModel = target.slice(slashIdx + 1);
              }
              if (record?.upstreamModel) {
                upstreamModel = record.upstreamModel;
              }
              if (record?.provider && record.provider !== '__combo__') {
                targetProv = record.provider;
              }
              const provMeta = isCombo ? { label: 'Combo', title: 'Composite Combo', icon: '🔀' } : formatProviderBadge(targetProv);
              return `
                <tr class="usage-row-enter" style="--row-i:${Math.min(rowIndex, 24)}" id="alias-row-${escapeHtml(alias)}">
                  <td style="text-align:center;">
                    <input type="checkbox" class="alias-row-checkbox" data-select-alias="${escapeHtml(alias)}" ${selectedAliases.has(alias) ? 'checked' : ''} />
                  </td>
                  <td>
                    <span class="id-cell">
                      <code class="id-text">${escapeHtml(alias)}</code>
                      <button type="button" class="model-copy-btn" data-copy-text="${escapeHtml(alias)}" title="Copy alias" aria-label="Copy ${escapeHtml(alias)}"><span class="material-symbols-outlined" aria-hidden="true">content_copy</span></button>
                      ${String(record?.systemPrompt || '').trim() ? '<span class="table-badge" title="A system prompt is injected into every request">System prompt</span>' : ''}
                    </span>
                  </td>
                  <td><span title="${escapeHtml(provMeta.title || targetProv)}">${escapeHtml(provMeta.label)}</span></td>
                  <td>
                    <code class="id-text is-quiet">${escapeHtml(upstreamModel)}</code>
                    ${record?.capabilities?.length ? `<small class="cell-note">${escapeHtml(record.capabilities.join(', '))}</small>` : ''}
                  </td>
                  <td>${active ? contextSizeMarkup(cachedAliasesPayload.limits?.[alias], '') : ''}</td>
                  <td><span class="table-badge ${active ? 'active' : 'inactive'}">${active ? 'Active' : 'Disabled'}</span></td>
                  <td class="table-cell-actions">
                    ${active && !isCombo ? `<button type="button" class="secondary-button model-test-btn" data-test-alias="${escapeHtml(alias)}">Test</button>` : ''}
                    ${isCombo ? '<button type="button" class="secondary-button" data-view="orchestrator" title="Edit this alias on the Combos page">Open combo</button>' : `<button type="button" class="secondary-button" data-edit-alias="${escapeHtml(alias)}" data-target="${escapeHtml(target)}" data-active="${active ? '1' : '0'}" data-connection-id="${escapeHtml(record?.connectionId || '')}" data-capabilities="${escapeHtml(JSON.stringify(record?.capabilities || []))}">Edit</button>`}
                    <button type="button" class="danger-button" data-delete-alias="${escapeHtml(alias)}">Delete</button>
                  </td>
                </tr>
              `;
            }).join('')}
          </tbody>
        </table>

        <!-- 3. Pagination Footer -->
        <div class="aliases-pagination-bar">
          <div>
            Showing <strong>${pageItems.length > 0 ? startIdx + 1 : 0}&ndash;${pageItems.length > 0 ? endIdx : 0}</strong> of <strong>${displayTotal}</strong> mappings
          </div>

          <div class="aliases-pagination-controls">
            <label style="display:flex; align-items:center; gap:4px; font-size:12px; margin-right:8px;">
              Per page:
              <select id="alias-page-size-select" class="console-prov-select" style="padding:3px 6px;">
                <option value="15" ${aliasPageSize === 15 ? 'selected' : ''}>15</option>
                <option value="25" ${aliasPageSize === 25 ? 'selected' : ''}>25</option>
                <option value="50" ${aliasPageSize === 50 ? 'selected' : ''}>50</option>
                <option value="100" ${aliasPageSize === 100 ? 'selected' : ''}>100</option>
              </select>
            </label>

            <button type="button" class="alias-page-btn" id="btn-alias-prev" ${aliasCurrentPage <= 1 ? 'disabled' : ''}>&larr; Prev</button>
            <span style="padding:0 4px;">Page <strong>${aliasCurrentPage}</strong> / ${totalPages}</span>
            <button type="button" class="alias-page-btn" id="btn-alias-next" ${aliasCurrentPage >= totalPages ? 'disabled' : ''}>Next &rarr;</button>
          </div>
        </div>
      </div>
    </div>
  `;
}

let usageRecentPage = 1;
const usageRecentPageSize = 10;
let usageHistoryCursor = '';
let usageHistoryNextCursor = '';
let usageHistoryStack = [];
let cachedUsagePayload = {};

function renderSparkline(points = [], color = 'var(--emerald)') {
  if (!points || points.length < 2) {
    return `
      <svg class="metric-sparkline-svg" viewBox="0 0 100 24" preserveAspectRatio="none">
        <path d="M 0 20 Q 50 18 100 16" fill="none" stroke="${color}" stroke-width="1.5" stroke-linecap="round" opacity="0.4" />
      </svg>
    `;
  }

  const min = Math.min(...points);
  const max = Math.max(...points);
  const range = max - min || 1;
  const width = 100;
  const height = 24;
  const padY = 3;

  const coords = points.map((p, i) => {
    const x = (i / (points.length - 1)) * width;
    const y = height - padY - ((p - min) / range) * (height - padY * 2);
    return [x, y];
  });

  const pathD = coords.map((c, i) => `${i === 0 ? 'M' : 'L'} ${c[0].toFixed(1)} ${c[1].toFixed(1)}`).join(' ');
  const areaD = `${pathD} L ${width} ${height} L 0 ${height} Z`;
  const gradId = `grad-${Math.random().toString(36).slice(2, 7)}`;

  return `
    <svg class="metric-sparkline-svg" viewBox="0 0 ${width} ${height}" preserveAspectRatio="none">
      <defs>
        <linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="${color}" stop-opacity="0.3" />
          <stop offset="100%" stop-color="${color}" stop-opacity="0.0" />
        </linearGradient>
      </defs>
      <path d="${areaD}" fill="url(#${gradId})" />
      <path d="${pathD}" fill="none" stroke="${color}" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
  `;
}

let labsSelectedModel = '';

// Reads one OpenAI-style chunk or full completion. Providers name the thinking
// field differently, and some send content as a list of typed parts.
function readCompletionChunk(chunk) {
  const failure = chunk?.error;
  if (failure) {
    return { text: '', reasoning: '', finishReason: '', error: String(failure.message || (typeof failure === 'string' ? failure : 'The provider stopped with an error')) };
  }
  const choice = chunk?.choices?.[0] || {};
  const body = choice.delta || choice.message || {};
  const asText = (value) => typeof value === 'string'
    ? value
    : Array.isArray(value) ? value.map((part) => typeof part === 'string' ? part : asText(part?.text)).join('') : '';
  let text = typeof body.content === 'string' ? body.content : '';
  let reasoning = asText(body.reasoning_content) || asText(body.reasoning);
  if (Array.isArray(body.content)) {
    body.content.forEach((part) => {
      if (part?.type === 'thinking') reasoning += asText(part.thinking);
      else text += asText(part?.text);
    });
  }
  return { text, reasoning, finishReason: String(choice.finish_reason || ''), error: '' };
}

// Explains a missing or cut-off answer. Empty when the answer is complete.
function completionNotice(result) {
  const cutOff = result.finishReason === 'length';
  if (result.text.trim()) return cutOff ? 'The answer was cut off at the output limit of the provider or model. Send "continue" to get the rest.' : '';
  if (cutOff) return result.reasoning
    ? 'The model reached its output limit while thinking and wrote no answer. Try a shorter system prompt or another model.'
    : 'The model reached its output limit without writing an answer.';
  return result.reasoning
    ? 'The model finished thinking but wrote no answer. Try again, or try another model.'
    : 'The model sent an empty response. Try again, or check Console Stream for details.';
}

// Shows thinking in a collapsible block above the answer. Nodes are updated in
// place so an open block stays open while the stream continues.
function renderCompletion(target, result, done = false) {
  if (!target) return;
  let answer = target.querySelector('.mlab-answer');
  if (!answer) {
    target.innerHTML = '<details class="mlab-reasoning" open hidden><summary></summary><div class="mlab-reasoning-text"></div></details><div class="mlab-answer"></div><p class="mlab-notice" role="status" hidden></p>';
    answer = target.querySelector('.mlab-answer');
  }
  const details = target.querySelector('.mlab-reasoning');
  const hasText = Boolean(result.text.trim());
  if (result.reasoning) {
    details.hidden = false;
    details.querySelector('summary').textContent = hasText || done ? 'Thinking' : 'Thinking…';
    details.querySelector('.mlab-reasoning-text').textContent = result.reasoning;
  }
  if (hasText && !answer.textContent) details.open = false;
  answer.textContent = result.text;
  const notice = target.querySelector('.mlab-notice');
  notice.textContent = done ? completionNotice(result) : '';
  notice.hidden = !notice.textContent;
}

function modelLabsWelcomeMarkup() {
  return `
    <div class="mlab-welcome" id="labs-welcome">
      <div class="mlab-welcome-icon">
        <span class="material-symbols-outlined">science</span>
      </div>
      <h2>Model Lab Playground</h2>
      <p>Direct gateway testbed. Responses stream in real-time through Zyrouter with multi-provider routing and zero masking.</p>
      <div class="mlab-suggestions">
        ${[
          ['Explain TCP handshake vs TLS 1.3 resumption briefly', 'lan'],
          ['Write a concise Go HTTP handler with timeout context', 'code'],
          ['Analyze reasoning trade-offs: latency vs depth', 'psychology'],
          ['Compose a haiku about packet loss on high ping', 'auto_awesome'],
        ].map(([label, icon]) => `
          <button type="button" class="mlab-suggestion" data-labs-suggestion="${escapeHtml(label)}">
            <span class="material-symbols-outlined">${icon}</span>
            <span>${escapeHtml(label)}</span>
          </button>
        `).join('')}
      </div>
    </div>
  `;
}

function renderModelLabs(payload = {}) {
  const models = Array.isArray(payload.models) ? payload.models.filter((model) => model && model.id) : [];
  const aliases = Array.isArray(payload.aliases) ? payload.aliases : [];
  const aliasMap = new Map(aliases.filter((record) => record && record.alias).map((record) => [record.alias, record]));
  if (!models.some((model) => model.id === labsSelectedModel)) {
    labsSelectedModel = models[0]?.id || '';
  }
  const providerGroups = new Map();
  models.forEach((model) => {
    const record = aliasMap.get(model.id) || {};
    const provider = String(record.provider || 'gateway').trim() || 'gateway';
    if (!providerGroups.has(provider)) providerGroups.set(provider, []);
    providerGroups.get(provider).push(model);
  });
  const activeRecord = aliasMap.get(labsSelectedModel) || {};
  const activeProvider = String(activeRecord.provider || (labsSelectedModel.includes('/') ? labsSelectedModel.split('/')[0] : 'gateway'));

  const providerRows = Array.from(providerGroups.entries()).sort(([a], [b]) => a.localeCompare(b)).map(([provider, entries]) => `
    <button type="button" class="mlab-provider-card" data-labs-provider="${escapeHtml(provider)}" data-labs-search="${escapeHtml(`${provider} ${providerName(provider)}`.toLowerCase())}">
      <span class="material-symbols-outlined mlab-provider-icon">hub</span>
      <span>
        <strong>${escapeHtml(providerName(provider))}</strong>
        <small>${entries.length} published model${entries.length === 1 ? '' : 's'}</small>
      </span>
      <span class="material-symbols-outlined mlab-model-check">arrow_forward</span>
    </button>
  `).join('');

  const modelRows = models.map((model) => {
    const record = aliasMap.get(model.id) || {};
    const hasCustomPrompt = Boolean(String(record.systemPrompt || '').trim());
    const target = record.provider && record.upstreamModel ? `${providerName(record.provider)} / ${record.upstreamModel}` : 'Published gateway alias';
    const prov = String(record.provider || (model.id.includes('/') ? model.id.split('/')[0] : 'gateway')).toLowerCase();
    return `
      <button type="button" class="mlab-model-row${model.id === labsSelectedModel ? ' selected' : ''}" data-labs-model="${escapeHtml(model.id)}" data-labs-provider="${escapeHtml(prov)}" data-labs-search="${escapeHtml(`${model.id} ${target} ${prov}`.toLowerCase())}">
        <span class="material-symbols-outlined">${hasCustomPrompt ? 'auto_awesome' : 'neurology'}</span>
        <span>
          <strong>${escapeHtml(model.id)}${hasCustomPrompt ? ' <span class="table-badge active" style="margin-left:4px;">System prompt</span>' : ''}</strong>
          <small title="${escapeHtml(target)}">${escapeHtml(target)}</small>
        </span>
        <span class="material-symbols-outlined mlab-model-check">${model.id === labsSelectedModel ? 'check_circle' : 'radio_button_unchecked'}</span>
      </button>
    `;
  }).join('');

  const compareModelOptions = models.map((model) => `<option value="${escapeHtml(model.id)}"${model.id === labsSelectedModel ? ' selected' : ''}>${escapeHtml(model.id)}</option>`).join('');
  const customModels = aliases.filter((rec) => rec && rec.alias && String(rec.systemPrompt || '').trim().length > 0);
  const benchBaseOptions = models
    .filter((model) => !String(aliasMap.get(model.id)?.systemPrompt || '').trim())
    .map((model) => `<option value="${escapeHtml(model.id)}"${model.id === labsSelectedModel ? ' selected' : ''}>${escapeHtml(model.id)}</option>`)
    .join('');
  const benchPublishedOptions = customModels
    .map((rec) => `<option value="${escapeHtml(rec.alias)}">${escapeHtml(rec.alias)}</option>`)
    .join('');
  const customModelItems = customModels.length
    ? customModels.map((rec) => {
        const promptText = String(rec.systemPrompt || '').trim();
        const estToks = Math.max(1, Math.ceil(promptText.length / 4));
        const mode = String(rec.systemPromptMode || 'append').toLowerCase();
        const targetLabel = rec.provider === '__combo__' ? `combo: ${rec.upstreamModel}` : `${providerName(rec.provider)}/${rec.upstreamModel}`;
        return `
          <div class="mlab-studio-item" data-studio-alias="${escapeHtml(rec.alias)}">
            <div class="mlab-studio-item-head">
              <div style="min-width:0; flex:1;">
                <code class="model-id-code">${escapeHtml(rec.alias)}</code>
                <small class="mlab-studio-item-target">${escapeHtml(targetLabel)}</small>
              </div>
              <div class="ui-row" style="gap:6px;">
                <span class="table-badge ${mode === 'override' ? 'inactive' : 'active'}">${escapeHtml(sentenceCase(mode))}</span>
                <span class="ui-mono-muted">~${estToks} tok</span>
              </div>
            </div>
            <p class="mlab-studio-item-preview">${escapeHtml(promptText.slice(0, 220))}${promptText.length > 220 ? '…' : ''}</p>
            <div class="mlab-studio-item-actions">
              <button type="button" class="secondary-button" data-studio-chat="${escapeHtml(rec.alias)}">Test in Chat</button>
              <button type="button" class="secondary-button" data-studio-edit="${escapeHtml(rec.alias)}">Edit</button>
              <button type="button" class="danger-button" data-studio-delete="${escapeHtml(rec.alias)}">Delete</button>
            </div>
          </div>
        `;
      }).join('')
    : '<div class="generic-empty" style="padding:26px 14px;"><p>No custom models yet. Create one with the form on this page, or use <strong>Publish as Model</strong> in the System Prompt panel.</p></div>';

  return `
    <div class="mlab-page">
      <section class="mlab-surface card">
        <!-- Topbar: Model Selector + Mode Switcher + Session Controls -->
        <header class="mlab-topbar" id="labs-topbar" data-active-mode="chat">
          <div class="mlab-topbar-left">
            <button type="button" class="mlab-model-badge" id="labs-open-picker" title="Switch active model">
              <span class="material-symbols-outlined mlab-model-badge-icon">psychology</span>
              <div class="mlab-model-badge-text">
                <span class="mlab-model-badge-provider" id="labs-selected-provider-pill">${escapeHtml(providerName(activeProvider))}</span>
                <strong class="mlab-model-badge-name" id="labs-selected-model">${escapeHtml(labsSelectedModel || 'Select model')}</strong>
              </div>
              <span class="material-symbols-outlined mlab-model-badge-arrow">unfold_more</span>
            </button>
          </div>

          <div class="mlab-topbar-center">
            <div class="mlab-mode-tabs" role="tablist">
              <button type="button" class="mlab-mode-tab active" id="labs-tab-chat" data-mode="chat">
                <span class="material-symbols-outlined">forum</span>
                <span>Chat</span>
              </button>
              <button type="button" class="mlab-mode-tab" id="labs-tab-compare" data-mode="compare">
                <span class="material-symbols-outlined">compare_arrows</span>
                <span>Injection Bench</span>
              </button>
              <button type="button" class="mlab-mode-tab" id="labs-tab-studio" data-mode="studio">
                <span class="material-symbols-outlined">auto_awesome</span>
                <span>Custom Models</span>
              </button>
            </div>
          </div>

          <div class="mlab-topbar-right">
            <button type="button" class="mlab-header-button" id="labs-open-tune" title="Configure system instruction" aria-label="System prompt">
              <span class="material-symbols-outlined">tune</span>
              <span>System Prompt</span>
              <span class="mlab-tune-indicator" id="labs-tune-indicator" hidden></span>
            </button>
            <button type="button" class="mlab-header-button" id="btn-labs-clear" title="Start new session" aria-label="New session">
              <span class="material-symbols-outlined">restart_alt</span>
              <span>New</span>
            </button>
          </div>
        </header>

        <!-- Collapsible System Prompt Drawer -->
        <div class="mlab-tune-drawer" id="labs-tune-panel" hidden>
          <div class="mlab-tune-drawer-content">
            <div class="mlab-tune-header">
              <div>
                <strong>System Instruction</strong>
                <small>Injected before the conversation with <code>role: system</code>.</small>
              </div>
              <div class="mlab-tune-actions">
                <button type="button" class="mlab-paste-button" id="labs-publish-from-tune" title="Save as a reusable custom model alias">
                  <span class="material-symbols-outlined" style="font-size:16px;">publish</span> Publish as Model
                </button>
                <button type="button" class="mlab-paste-button" data-labs-paste="#labs-system-prompt">
                  <span class="material-symbols-outlined" style="font-size:16px;">content_paste</span> Paste
                </button>
                <button type="button" class="mlab-picker-back" id="labs-reset-system-prompt">Clear</button>
                <button type="button" class="mlab-close-button" id="labs-close-tune" aria-label="Close system prompt">
                  <span class="material-symbols-outlined">close</span>
                </button>
              </div>
            </div>
            <textarea id="labs-system-prompt" rows="3" placeholder="You are a concise, helpful assistant answering questions via Zyrouter gateway…"></textarea>
            <div class="mlab-tune-footer">
              <span>Active for this session only. Server configuration remains untouched.</span>
              <span id="labs-tune-chars" class="mlab-tune-charcount">0 chars</span>
            </div>
          </div>
        </div>

        <!-- Main Workspace Stage -->
        <div class="mlab-stage">
          <!-- 1. Single Chat View -->
          <div class="mlab-view-chat" id="labs-view-chat">
            <div class="mlab-transcript" id="labs-transcript">${modelLabsWelcomeMarkup()}</div>
          </div>

          <!-- 2. Injection Bench: same prompt, same model, before vs after system prompt injection -->
          <div class="mlab-view-compare" id="labs-view-compare" hidden>
            <div class="ib-shell">
              <header class="ib-head">
                <div class="ib-head-copy">
                  <h3>Injection Bench</h3>
                  <p>One question, one model. See what changes once the system prompt is injected.</p>
                </div>
                <div class="ib-source" role="tablist" aria-label="What to compare">
                  <button type="button" class="ib-source-btn is-active" data-ib-source="draft" role="tab" aria-selected="true">Draft prompt</button>
                  <button type="button" class="ib-source-btn" data-ib-source="published" role="tab" aria-selected="false"${customModels.length ? '' : ' disabled title="Publish a custom model first"'}>Published model</button>
                </div>
              </header>

              <section class="ib-setup">
                <div class="ib-pane" data-ib-pane="draft">
                  <label class="ib-field">
                    <span class="ib-label">Base model (published alias)</span>
                    <select id="labs-compare-model">
                      ${benchBaseOptions || '<option value="">No base models published</option>'}
                    </select>
                    <span class="ib-hint" id="ib-base-target"></span>
                  </label>
                  <label class="ib-field ib-field-grow">
                    <span class="ib-label">System prompt to inject <span class="ib-hint" id="ib-draft-tokens">~0 tokens</span></span>
                    <textarea id="labs-compare-b" rows="4" placeholder="e.g. Reply in concise Indonesian. Prefer Go idioms and explain trade-offs briefly."></textarea>
                  </label>
                  <div class="ib-field">
                    <span class="ib-label">Injection mode</span>
                    <div class="ib-seg" role="radiogroup" aria-label="Injection mode">
                      <button type="button" class="ib-seg-btn is-active" data-ib-mode="append" role="radio" aria-checked="true">Append</button>
                      <button type="button" class="ib-seg-btn" data-ib-mode="prepend" role="radio" aria-checked="false">Prepend</button>
                      <button type="button" class="ib-seg-btn" data-ib-mode="override" role="radio" aria-checked="false">Override</button>
                    </div>
                  </div>
                </div>

                <div class="ib-pane" data-ib-pane="published" hidden>
                  <label class="ib-field">
                    <span class="ib-label">Custom model</span>
                    <select id="ib-published-model">
                      ${benchPublishedOptions || '<option value="">No custom models yet</option>'}
                    </select>
                  </label>
                  <div class="ib-field ib-field-grow">
                    <span class="ib-label">Stored system prompt <span class="ib-hint" id="ib-published-meta"></span></span>
                    <pre class="ib-stored-prompt" id="ib-published-prompt"></pre>
                  </div>
                </div>

                <details class="ib-client-sim">
                  <summary>Simulate a client system prompt <span class="ib-hint">optional · paste Hermes, Cursor, or Claude Code instructions</span></summary>
                  <textarea id="labs-compare-a" rows="3" placeholder="Sent on both sides, as a real agent client would. Shows how Append / Prepend / Override interact with it."></textarea>
                </details>
              </section>

              <section class="ib-ask">
                <textarea id="labs-compare-input" rows="2" placeholder="Ask something to run through both sides…"></textarea>
                <div class="ib-ask-actions">
                  <span class="ib-hint"><kbd>Ctrl</kbd> <kbd>↵</kbd> to run</span>
                  <button type="button" class="solid-button ib-run" id="labs-run-compare">
                    <span class="material-symbols-outlined" aria-hidden="true">play_arrow</span>
                    <span class="ib-run-label">Run both</span>
                  </button>
                </div>
              </section>

              <section class="ib-results">
                <article class="ib-col is-before">
                  <header class="ib-col-head">
                    <div class="ib-col-title">
                      <span class="ib-tag">Before</span>
                      <code class="ib-col-model" id="ib-before-label">Baseline · no injection</code>
                    </div>
                    <button type="button" class="mlab-copy-btn" id="labs-copy-a" title="Copy response" hidden>
                      <span class="material-symbols-outlined">content_copy</span>
                    </button>
                  </header>
                  <div class="ib-metrics" id="ib-metrics-a"></div>
                  <div class="ib-body" id="labs-compare-body-a"><div class="mlab-bench-empty">Baseline response appears here</div></div>
                </article>
                <article class="ib-col is-after">
                  <header class="ib-col-head">
                    <div class="ib-col-title">
                      <span class="ib-tag is-after">After</span>
                      <code class="ib-col-model" id="ib-after-label">With injected system prompt</code>
                    </div>
                    <button type="button" class="mlab-copy-btn" id="labs-copy-b" title="Copy response" hidden>
                      <span class="material-symbols-outlined">content_copy</span>
                    </button>
                  </header>
                  <div class="ib-metrics" id="ib-metrics-b"></div>
                  <div class="ib-body" id="labs-compare-body-b"><div class="mlab-bench-empty">Injected response appears here</div></div>
                </article>
              </section>

              <footer class="ib-foot">
                <div class="ib-foot-status">
                  <span class="ib-status" id="labs-bench-status">Ready</span>
                  <span class="ib-delta" id="ib-delta"></span>
                </div>
                <div class="ib-foot-actions">
                  <button type="button" class="secondary-button" id="ib-use-chat">Open in Chat</button>
                  <button type="button" class="secondary-button" id="ib-publish">Publish as custom model</button>
                </div>
              </footer>
            </div>
          </div>

          <!-- 3. Custom Models Studio (System Prompt-Injected Public Aliases) -->
          <div class="mlab-view-studio" id="labs-view-studio" hidden>
            <div class="mlab-studio-grid">
              <form class="mlab-studio-card" id="labs-studio-form">
                <div class="mlab-studio-head">
                  <div>
                    <h3 id="labs-studio-form-title">Create a custom model</h3>
                    <p>Wrap a model or combo with a permanent system prompt and publish it as a new alias. Other aliases stay unchanged.</p>
                  </div>
                </div>

                <div class="mlab-studio-fields">
                  <label class="setting-field">
                    Public Model Alias ID
                    <input id="labs-studio-alias" type="text" placeholder="e.g. hermes-golang" autocomplete="off" required />
                  </label>
                  <label class="setting-field">
                    Base Model / Combo Alias
                    <select id="labs-studio-base" required>
                      ${compareModelOptions || '<option value="">No published models yet</option>'}
                    </select>
                  </label>
                  <label class="setting-field">
                    Injection Mode
                    <select id="labs-studio-mode">
                      <option value="append" selected>Append — Recommended for Hermes / Cursor / Claude Code</option>
                      <option value="prepend">Prepend — Global framing before client system prompt</option>
                      <option value="override">Override — Non-agent chat only (replaces client prompt)</option>
                    </select>
                  </label>
                  <div class="mlab-studio-warn" id="labs-studio-override-warn" hidden>
                    <strong>Careful with agents.</strong> <code>Override</code> removes the system prompt sent by Hermes, Cursor, or Claude Code and can break tool calling. Use <code>Append</code> for those clients.
                  </div>
                  <label class="setting-field">
                    <span style="display:flex; justify-content:space-between; align-items:center; gap:8px;">
                      <span>System Prompt</span>
                      <span id="labs-studio-token-est" class="ui-mono-muted">0 chars · ~0 tokens</span>
                    </span>
                    <textarea id="labs-studio-prompt" rows="7" placeholder="Persona, language, coding standards, or any permanent instruction" required></textarea>
                  </label>
                  <div class="mlab-studio-warn" id="labs-studio-length-warn" hidden>
                    This prompt is over 2,000 tokens and is sent with every request. Agent clients such as Hermes work best below 1,500.
                  </div>
                </div>

                <div class="mlab-studio-footer">
                  <span id="labs-studio-status" class="ui-mono-muted">Ready · opt-in alias</span>
                  <div class="ui-row" style="gap:8px;">
                    <button type="button" class="secondary-button" id="labs-studio-reset">Reset</button>
                    <button type="button" class="secondary-button" id="labs-studio-test">Test in Chat</button>
                    <button type="submit" class="solid-button" id="labs-studio-save">Publish Custom Model</button>
                  </div>
                </div>
              </form>

              <div class="mlab-studio-card">
                <div class="mlab-studio-head">
                  <div>
                    <h3>Your custom models (${customModels.length})</h3>
                    <p>Available to every client through <code>/v1/models</code>.</p>
                  </div>
                </div>
                <div class="mlab-studio-list" id="labs-studio-list">
                  ${customModelItems}
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- The Sleek Composer Card -->
        <form id="labs-prompt-form" class="mlab-composer">
          <div class="mlab-composer-card">
            <div class="mlab-composer-row">
              <textarea id="labs-prompt-input" rows="1" placeholder="${labsSelectedModel ? `Message ${escapeHtml(labsSelectedModel)}…` : 'Pick a model, then ask anything…'}" required></textarea>
            </div>
            <div class="mlab-composer-footer">
              <div class="mlab-composer-meta">
                <span class="mlab-status-indicator" id="labs-status">
                  <span class="mlab-status-dot"></span>
                  <span class="mlab-status-text">Ready · stream through gateway</span>
                </span>
              </div>
              <div class="mlab-composer-actions">
                <span class="mlab-enter-hint"><kbd>↵</kbd> send · <kbd>Shift ↵</kbd> newline</span>
                <button type="submit" class="mlab-send-button" id="btn-labs-run" title="Send message" aria-label="Send message">
                  <span class="material-symbols-outlined mlab-send-icon">arrow_upward</span>
                </button>
              </div>
            </div>
          </div>
        </form>
      </section>

      <!-- Universal Model Selector Modal -->
      <div class="mlab-picker-overlay" id="labs-model-modal" hidden>
        <div class="mlab-picker-dialog" role="dialog" aria-modal="true" aria-label="Select model">
          <div class="mlab-picker-header">
            <div>
              <span class="kicker">Gateway catalog</span>
              <h3 id="labs-picker-title">Select Model</h3>
            </div>
            <button type="button" class="mlab-close-button" id="labs-close-picker" aria-label="Close model picker">
              <span class="material-symbols-outlined">close</span>
            </button>
          </div>

          <div class="mlab-search-wrap">
            <span class="material-symbols-outlined">search</span>
            <input id="labs-model-search" type="search" placeholder="Search models or providers (e.g. flash, gpt, deepseek)…" />
          </div>

          <div class="mlab-picker-chips" id="labs-provider-chips">
            <button type="button" class="mlab-chip active" data-chip-provider="all">All (${models.length})</button>
            ${Array.from(providerGroups.entries()).map(([prov, list]) => `<button type="button" class="mlab-chip" data-chip-provider="${escapeHtml(prov.toLowerCase())}">${escapeHtml(providerName(prov))} (${list.length})</button>`).join('')}
          </div>

          <!-- Provider step (kept for test compatibility) -->
          <div class="mlab-picker-step" id="labs-provider-step" hidden>
            <div class="mlab-step-caption">1 · Choose an upstream provider</div>
            <div class="mlab-provider-grid" id="labs-provider-results">${providerRows || '<div class="mlab-picker-empty">No providers with published models found.</div>'}</div>
          </div>

          <!-- Model step -->
          <div class="mlab-picker-step" id="labs-model-step">
            <div class="mlab-model-step-bar" style="display:none;">
              <button type="button" class="mlab-picker-back" id="labs-picker-back"><span class="material-symbols-outlined">arrow_back</span> Providers</button>
              <div class="mlab-step-caption" id="labs-selected-provider">Choose a model</div>
            </div>
            <div class="mlab-model-grid" id="labs-model-results">${models.length ? modelRows : '<div class="mlab-picker-empty">No published models found.</div>'}</div>
          </div>
        </div>
      </div>

      <!-- Comparison modal container (kept for test compatibility) -->
      <div class="mlab-picker-overlay" id="labs-compare-modal" hidden>
        <div class="mlab-compare-dialog" role="dialog" aria-modal="true" aria-label="Compare system prompts">
          <div class="mlab-picker-header">
            <div><span class="kicker">Prompt bench</span><h3>Compare system prompts</h3></div>
            <button type="button" class="mlab-close-button" id="labs-close-compare" aria-label="Close comparison"><span class="material-symbols-outlined">close</span></button>
          </div>
          <p class="mlab-compare-description">Run the same user prompt twice and compare how the system instruction changes the response.</p>
          <div class="mlab-compare-results" id="labs-compare-results" hidden></div>
          <div class="mlab-compare-actions">
            <button type="button" class="mlab-picker-back" id="labs-cancel-compare">Close</button>
          </div>
        </div>
      </div>
    </div>
  `;
}

function bindModelLabs(payload = {}) {
  const models = Array.isArray(payload.models) ? payload.models.filter((model) => model && model.id) : [];
  const aliases = Array.isArray(payload.aliases) ? payload.aliases : [];
  const aliasMap = new Map(aliases.filter((record) => record && record.alias).map((record) => [record.alias, record]));
  const transcript = document.querySelector('#labs-transcript');
  const form = document.querySelector('#labs-prompt-form');
  const input = document.querySelector('#labs-prompt-input');
  const runButton = document.querySelector('#btn-labs-run');
  const status = document.querySelector('#labs-status');
  // Remove stale portal copies in document.body before moving the freshly rendered modals out of backdrop-filter cards.
  Array.from(document.body.children).forEach((el) => {
    if (el.id === 'labs-model-modal' || el.id === 'labs-compare-modal') el.remove();
  });
  const modal = content.querySelector('#labs-model-modal') || document.querySelector('#labs-model-modal');
  const search = document.querySelector('#labs-model-search');
  const providerStep = document.querySelector('#labs-provider-step');
  const modelStep = document.querySelector('#labs-model-step');
  const pickerTitle = document.querySelector('#labs-picker-title');
  const selectedProviderLabel = document.querySelector('#labs-selected-provider');
  const systemPromptInput = document.querySelector('#labs-system-prompt');
  const tunePanel = document.querySelector('#labs-tune-panel');
  const tuneIndicator = document.querySelector('#labs-tune-indicator');
  const tuneChars = document.querySelector('#labs-tune-chars');
  const compareModal = content.querySelector('#labs-compare-modal') || document.querySelector('#labs-compare-modal');
  if (modal) document.body.appendChild(modal);
  if (compareModal) document.body.appendChild(compareModal);
  const compareInput = document.querySelector('#labs-compare-input');
  const compareA = document.querySelector('#labs-compare-a');
  const compareB = document.querySelector('#labs-compare-b');
  const compareModelSelect = document.querySelector('#labs-compare-model');
  const compareResults = document.querySelector('#labs-compare-results');
  const viewChat = document.querySelector('#labs-view-chat');
  const viewCompare = document.querySelector('#labs-view-compare');
  const viewStudio = document.querySelector('#labs-view-studio');
  const labsTopbar = document.querySelector('#labs-topbar');
  const tabChat = document.querySelector('#labs-tab-chat');
  const tabCompare = document.querySelector('#labs-tab-compare');
  const tabStudio = document.querySelector('#labs-tab-studio');

  let activeFilterProvider = 'all';
  let conversation = [];
  let activeAbortController = null;

  // Helper to update status text cleanly
  const updateStatus = (text, type = 'ready') => {
    if (!status) return;
    const textEl = status.querySelector('.mlab-status-text') || status;
    const dotEl = status.querySelector('.mlab-status-dot');
    textEl.textContent = text;
    if (dotEl) {
      dotEl.style.background = type === 'error' ? 'var(--danger)' : type === 'streaming' ? 'var(--accent)' : 'var(--emerald)';
      dotEl.style.boxShadow = 'none';
    }
  };

  const setStreamingState = (isStreaming) => {
    if (!runButton) return;
    if (isStreaming) {
      runButton.classList.add('is-streaming');
      runButton.setAttribute('title', 'Stop generating');
      const icon = runButton.querySelector('.material-symbols-outlined') || runButton;
      icon.textContent = 'stop';
    } else {
      runButton.classList.remove('is-streaming');
      runButton.disabled = false;
      runButton.setAttribute('title', 'Send message');
      const icon = runButton.querySelector('.material-symbols-outlined') || runButton;
      icon.textContent = 'arrow_upward';
    }
  };

  // Tabs switching
  const switchMode = (mode) => {
    const isCompare = mode === 'compare';
    const isStudio = mode === 'studio';
    const activeMode = isCompare ? 'compare' : isStudio ? 'studio' : 'chat';
    if (labsTopbar) labsTopbar.dataset.activeMode = activeMode;
    if ((isCompare || isStudio) && tunePanel) tunePanel.hidden = true;
    if (viewChat) viewChat.hidden = isCompare || isStudio;
    if (viewCompare) viewCompare.hidden = !isCompare;
    if (viewStudio) viewStudio.hidden = !isStudio;
    if (form) form.hidden = isCompare || isStudio;
    tabChat?.classList.toggle('active', !isCompare && !isStudio);
    tabCompare?.classList.toggle('active', isCompare);
    tabStudio?.classList.toggle('active', isStudio);
    if (isCompare) {
      selectBenchBase(labsSelectedModel);
      if (compareInput && input?.value) compareInput.value = input.value;
      if (compareB && systemPromptInput?.value && !compareB.value) compareB.value = systemPromptInput.value;
      updateDraftTokens();
      refreshBenchLabels();
      compareInput?.focus();
    } else if (isStudio) {
      document.querySelector('#labs-studio-alias')?.focus();
    } else {
      input?.focus();
    }
  };
  tabChat?.addEventListener('click', () => switchMode('chat'));
  tabCompare?.addEventListener('click', () => switchMode('compare'));
  tabStudio?.addEventListener('click', () => switchMode('studio'));

  // Custom Models Studio wiring
  const studioForm = document.querySelector('#labs-studio-form');
  const studioAliasInput = document.querySelector('#labs-studio-alias');
  const studioBaseSelect = document.querySelector('#labs-studio-base');
  const studioModeSelect = document.querySelector('#labs-studio-mode');
  const studioPromptInput = document.querySelector('#labs-studio-prompt');
  const studioTokenEst = document.querySelector('#labs-studio-token-est');
  const studioOverrideWarn = document.querySelector('#labs-studio-override-warn');
  const studioLengthWarn = document.querySelector('#labs-studio-length-warn');
  const studioStatus = document.querySelector('#labs-studio-status');
  const studioFormTitle = document.querySelector('#labs-studio-form-title');
  const studioSaveBtn = document.querySelector('#labs-studio-save');
  let studioEditingAlias = '';

  const updateStudioHelpers = () => {
    const txt = String(studioPromptInput?.value || '');
    const estTokens = txt.trim() ? Math.max(1, Math.ceil(txt.trim().length / 4)) : 0;
    if (studioTokenEst) studioTokenEst.textContent = `${txt.length} chars · ~${estTokens.toLocaleString()} tokens`;
    if (studioLengthWarn) studioLengthWarn.hidden = estTokens <= 2000;
    if (studioOverrideWarn) studioOverrideWarn.hidden = String(studioModeSelect?.value || 'append') !== 'override';
  };
  const resetStudioForm = () => {
    studioEditingAlias = '';
    if (studioAliasInput) { studioAliasInput.value = ''; studioAliasInput.readOnly = false; }
    if (studioBaseSelect && labsSelectedModel) studioBaseSelect.value = labsSelectedModel;
    if (studioModeSelect) studioModeSelect.value = 'append';
    if (studioPromptInput) studioPromptInput.value = '';
    if (studioFormTitle) studioFormTitle.textContent = 'Create Custom Model';
    if (studioSaveBtn) studioSaveBtn.textContent = 'Publish Custom Model';
    if (studioStatus) studioStatus.textContent = 'Ready · opt-in alias';
    updateStudioHelpers();
  };
  studioPromptInput?.addEventListener('input', updateStudioHelpers);
  studioModeSelect?.addEventListener('change', updateStudioHelpers);
  document.querySelector('#labs-studio-reset')?.addEventListener('click', resetStudioForm);

  document.querySelector('#labs-publish-from-tune')?.addEventListener('click', () => {
    if (tunePanel) tunePanel.hidden = true;
    resetStudioForm();
    if (studioBaseSelect && labsSelectedModel) studioBaseSelect.value = labsSelectedModel;
    if (studioPromptInput && systemPromptInput?.value) studioPromptInput.value = systemPromptInput.value;
    updateStudioHelpers();
    switchMode('studio');
  });

  document.querySelector('#labs-studio-test')?.addEventListener('click', () => {
    const base = String(studioBaseSelect?.value || labsSelectedModel || '').trim();
    const promptVal = String(studioPromptInput?.value || '').trim();
    if (base) selectModel(base);
    if (systemPromptInput) {
      systemPromptInput.value = promptVal;
      updateSystemPromptState();
    }
    switchMode('chat');
    showToast('Loaded custom prompt into Labs Chat for testing', 'info');
  });

  studioForm?.addEventListener('submit', async (e) => {
    e.preventDefault();
    const alias = String(studioAliasInput?.value || '').trim();
    const baseAlias = String(studioBaseSelect?.value || '').trim();
    const mode = String(studioModeSelect?.value || 'append').trim();
    const promptVal = String(studioPromptInput?.value || '').trim();
    if (!alias || /[\s/]/.test(alias)) {
      if (studioStatus) studioStatus.textContent = 'Alias tidak boleh kosong atau mengandung spasi / garis miring (/).';
      return;
    }
    if (!baseAlias || !aliasMap.has(baseAlias)) {
      if (studioStatus) studioStatus.textContent = 'Pilih Base Model / Combo terlebih dahulu.';
      return;
    }
    if (!promptVal) {
      if (studioStatus) studioStatus.textContent = 'System prompt wajib diisi.';
      return;
    }
    const baseRec = aliasMap.get(baseAlias);
    const isUpdate = Boolean(studioEditingAlias && studioEditingAlias === alias);
    const payloadBody = {
      alias,
      provider: baseRec.provider,
      upstreamModel: baseRec.upstreamModel,
      connectionId: baseRec.connectionId || null,
      capabilities: Array.isArray(baseRec.capabilities) ? baseRec.capabilities : [],
      isActive: 1,
      systemPrompt: promptVal,
      systemPromptMode: mode,
    };
    if (studioSaveBtn) studioSaveBtn.disabled = true;
    if (studioStatus) studioStatus.textContent = isUpdate ? 'Updating custom model…' : 'Publishing custom model…';
    try {
      const endpoint = isUpdate ? `/api/model-aliases/${encodeURIComponent(alias)}` : '/api/model-aliases';
      await request(endpoint, { method: isUpdate ? 'PUT' : 'POST', body: JSON.stringify(payloadBody) });
      showToast(isUpdate ? `Custom model "${alias}" updated` : `Custom model "${alias}" published to /v1/models`, 'success');
      labsSelectedModel = alias;
      await renderView('labs');
      document.querySelector('#labs-tab-studio')?.click();
    } catch (err) {
      if (studioStatus) studioStatus.textContent = err?.message || 'Failed to save custom model';
    } finally {
      if (studioSaveBtn) studioSaveBtn.disabled = false;
    }
  });

  document.querySelector('#labs-studio-list')?.addEventListener('click', async (e) => {
    const chatBtn = e.target.closest('[data-studio-chat]');
    if (chatBtn) {
      const targetAlias = chatBtn.dataset.studioChat;
      if (targetAlias) {
        selectModel(targetAlias);
        if (systemPromptInput) { systemPromptInput.value = ''; updateSystemPromptState(); }
        switchMode('chat');
      }
      return;
    }
    const editBtn = e.target.closest('[data-studio-edit]');
    if (editBtn) {
      const targetAlias = editBtn.dataset.studioEdit;
      const rec = aliasMap.get(targetAlias);
      if (!rec) return;
      studioEditingAlias = rec.alias;
      if (studioAliasInput) { studioAliasInput.value = rec.alias; studioAliasInput.readOnly = true; }
      if (studioBaseSelect) {
        const matchBase = aliases.find((a) => a.alias !== rec.alias && a.provider === rec.provider && a.upstreamModel === rec.upstreamModel);
        studioBaseSelect.value = matchBase ? matchBase.alias : rec.alias;
      }
      if (studioModeSelect) studioModeSelect.value = rec.systemPromptMode || 'append';
      if (studioPromptInput) studioPromptInput.value = rec.systemPrompt || '';
      if (studioFormTitle) studioFormTitle.textContent = `Edit Custom Model · ${rec.alias}`;
      if (studioSaveBtn) studioSaveBtn.textContent = 'Save Changes';
      if (studioStatus) studioStatus.textContent = `Editing "${rec.alias}"`;
      updateStudioHelpers();
      studioPromptInput?.focus();
      return;
    }
    const delBtn = e.target.closest('[data-studio-delete]');
    if (delBtn) {
      const targetAlias = delBtn.dataset.studioDelete;
      if (!targetAlias || !confirm(`Hapus custom model "${targetAlias}" dari /v1/models?`)) return;
      try {
        await request(`/api/model-aliases/${encodeURIComponent(targetAlias)}`, { method: 'DELETE' });
        showToast(`Custom model "${targetAlias}" deleted`, 'info');
        await renderView('labs');
        document.querySelector('#labs-tab-studio')?.click();
      } catch (err) {
        showToast(err?.message || 'Failed to delete custom model', 'error');
      }
    }
  });

  // Universal Model Search & Filter
  const filterModels = () => {
    const query = String(search?.value || '').trim().toLowerCase();
    const rows = document.querySelectorAll('[data-labs-model]');
    let visibleCount = 0;
    rows.forEach((row) => {
      const prov = String(row.dataset.labsProvider || '').toLowerCase();
      const searchData = String(row.dataset.labsSearch || '').toLowerCase();
      const matchesProvider = activeFilterProvider === 'all' || prov === activeFilterProvider;
      const matchesQuery = !query || searchData.includes(query);
      const isVisible = matchesProvider && matchesQuery;
      row.hidden = !isVisible;
      if (isVisible) visibleCount++;
    });
    const emptyEl = document.querySelector('#labs-model-results .mlab-picker-empty');
    if (emptyEl) emptyEl.hidden = visibleCount > 0;
  };

  document.querySelectorAll('[data-chip-provider]').forEach((chip) => {
    chip.addEventListener('click', () => {
      document.querySelectorAll('[data-chip-provider]').forEach((c) => c.classList.remove('active'));
      chip.classList.add('active');
      activeFilterProvider = chip.dataset.chipProvider || 'all';
      filterModels();
    });
  });

  search?.addEventListener('input', filterModels);

  const openPicker = () => {
    if (!modal) return;
    modal.hidden = false;
    if (search) {
      search.value = '';
      activeFilterProvider = 'all';
      document.querySelectorAll('[data-chip-provider]').forEach((c) => c.classList.toggle('active', c.dataset.chipProvider === 'all'));
      filterModels();
      setTimeout(() => search.focus(), 50);
    }
  };
  const closePicker = () => { if (modal) modal.hidden = true; };

  const selectModel = (modelID) => {
    if (!models.some((model) => model.id === modelID)) return;
    labsSelectedModel = modelID;
    const rec = aliasMap.get(modelID) || {};
    const provName = String(rec.provider || (modelID.includes('/') ? modelID.split('/')[0] : 'gateway'));

    document.querySelectorAll('[data-labs-model]').forEach((button) => {
      const selected = button.dataset.labsModel === modelID;
      button.classList.toggle('selected', selected);
      const check = button.querySelector('.mlab-model-check');
      if (check) check.textContent = selected ? 'check_circle' : 'radio_button_unchecked';
    });

    const modelLabel = document.querySelector('#labs-selected-model');
    if (modelLabel) modelLabel.textContent = modelID;
    const providerPill = document.querySelector('#labs-selected-provider-pill');
    if (providerPill) providerPill.textContent = providerName(provName);
    const inline = document.querySelector('#labs-open-picker-inline');
    if (inline) inline.textContent = modelID;
    if (input) input.placeholder = `Message ${modelID}…`;
    selectBenchBase(modelID);
    refreshBenchLabels();
    updateStatus('Ready · stream through gateway', 'ready');
    closePicker();
    input?.focus();
  };

  document.querySelectorAll('[data-labs-model]').forEach((btn) => {
    btn.addEventListener('click', () => selectModel(btn.dataset.labsModel));
  });

  document.querySelector('#labs-open-picker')?.addEventListener('click', openPicker);
  document.querySelector('#labs-open-picker-inline')?.addEventListener('click', openPicker);
  transcript?.addEventListener('click', (event) => {
    if (event.target.closest('#labs-open-picker-inline')) openPicker();
  });
  document.querySelector('#labs-close-picker')?.addEventListener('click', closePicker);
  modal?.addEventListener('click', (event) => { if (event.target === modal) closePicker(); });
  if (window.__zyLabsEscHandler) {
    document.removeEventListener('keydown', window.__zyLabsEscHandler);
  }
  window.__zyLabsEscHandler = (event) => {
    if (event.key === 'Escape') {
      closePicker();
      if (compareModal) compareModal.hidden = true;
      if (viewCompare && !viewCompare.hidden) switchMode('chat');
      if (tunePanel) tunePanel.hidden = true;
    }
  };
  document.addEventListener('keydown', window.__zyLabsEscHandler);

  // System Prompt drawer & counter
  const updateSystemPromptState = () => {
    const val = String(systemPromptInput?.value || '').trim();
    if (tuneIndicator) tuneIndicator.hidden = val.length === 0;
    if (tuneChars) tuneChars.textContent = `${systemPromptInput?.value?.length || 0} chars`;
  };
  systemPromptInput?.addEventListener('input', updateSystemPromptState);

  document.querySelector('#labs-open-tune')?.addEventListener('click', () => {
    if (tunePanel) {
      tunePanel.hidden = !tunePanel.hidden;
      if (!tunePanel.hidden) systemPromptInput?.focus();
    }
  });
  document.querySelector('#labs-close-tune')?.addEventListener('click', () => {
    if (tunePanel) tunePanel.hidden = true;
  });
  document.querySelector('#labs-reset-system-prompt')?.addEventListener('click', () => {
    if (systemPromptInput) {
      systemPromptInput.value = '';
      updateSystemPromptState();
    }
  });

  // Plain-text paste helper
  const bindPlainTextPaste = (field) => field?.addEventListener('paste', (event) => {
    const text = event.clipboardData?.getData('text/plain');
    if (typeof text !== 'string' || text.length === 0) return;
    event.preventDefault();
    const start = field.selectionStart ?? field.value.length;
    const end = field.selectionEnd ?? start;
    field.setRangeText(text, start, end, 'end');
    field.dispatchEvent(new Event('input', { bubbles: true }));
  });
  [systemPromptInput, compareInput, compareA, compareB].forEach(bindPlainTextPaste);

  attachPromptTools(systemPromptInput, document.querySelector('#labs-tune-panel .mlab-tune-actions'));
  attachPromptTools(studioPromptInput);
  attachPromptTools(compareB);
  document.querySelectorAll('[data-labs-paste]').forEach((button) => button.addEventListener('click', () => {
    pasteIntoField(document.querySelector(button.dataset.labsPaste));
  }));

  // Auto-resize textarea
  input?.addEventListener('input', () => {
    input.style.height = 'auto';
    input.style.height = Math.min(input.scrollHeight, 180) + 'px';
  });

  // Add message bubble
  const addBubble = (role, text = '') => {
    document.querySelector('#labs-welcome')?.remove();
    const bubble = document.createElement('div');
    bubble.className = `mlab-message ${role}`;
    if (role === 'user') {
      bubble.innerHTML = `
        <div class="mlab-message-header">
          <span class="mlab-message-meta">You</span>
        </div>
        <div class="mlab-user-bubble"></div>
      `;
    } else {
      bubble.innerHTML = `
        <div class="mlab-message-header">
          <span class="mlab-message-meta">
            <span class="material-symbols-outlined" style="font-size:16px; color:var(--lime);">neurology</span>
            ${escapeHtml(labsSelectedModel || 'assistant')}
          </span>
          <button type="button" class="mlab-msg-copy-btn" title="Copy response">
            <span class="material-symbols-outlined">content_copy</span>
          </button>
        </div>
        <div class="mlab-assistant-body"></div>
      `;
      const copyBtn = bubble.querySelector('.mlab-msg-copy-btn');
      copyBtn?.addEventListener('click', async () => {
        const bodyText = (bubble.querySelector('.mlab-answer') || bubble.querySelector('.mlab-assistant-body'))?.textContent || '';
        try {
          await copyText(bodyText);
          const icon = copyBtn.querySelector('span');
          if (icon) icon.textContent = 'check';
          setTimeout(() => { if (icon) icon.textContent = 'content_copy'; }, 1500);
        } catch {}
      });
    }
    const body = bubble.querySelector(role === 'user' ? '.mlab-user-bubble' : '.mlab-assistant-body');
    body.textContent = text;
    transcript?.appendChild(bubble);
    if (transcript) transcript.scrollTop = transcript.scrollHeight;
    return body;
  };

  const streamCompletion = async (messages, onDelta, signal, modelID = labsSelectedModel) => {
    const response = await fetchAI('/v1/chat/completions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
      signal,
      body: JSON.stringify({ model: modelID, messages, stream: true })
    });
    if (!response.ok) {
      const text = await response.text();
      let message = text;
      try { message = JSON.parse(text)?.error?.message || text; } catch {}
      throw new Error(message || `Gateway returned HTTP ${response.status}`);
    }
    const reader = response.body?.getReader();
    if (!reader) throw new Error('Streaming is unavailable in this browser');
    const decoder = new TextDecoder();
    const result = { text: '', reasoning: '', finishReason: '' };
    let buffer = '';
    let raw = '';
    let sawChunk = false;
    const readChunk = (chunk) => {
      const part = readCompletionChunk(chunk);
      if (part.error) throw new Error(part.error);
      sawChunk = true;
      if (part.finishReason) result.finishReason = part.finishReason;
      if (!part.text && !part.reasoning) return;
      result.text += part.text;
      result.reasoning += part.reasoning;
      onDelta(result);
    };
    const consume = (eventText) => eventText.split(/\r?\n/).filter((line) => line.startsWith('data:')).forEach((line) => {
      const data = line.slice(5).trim();
      if (!data || data === '[DONE]') return;
      let chunk;
      try { chunk = JSON.parse(data); } catch { return; }
      readChunk(chunk);
    });
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      const piece = decoder.decode(value, { stream: true });
      if (!sawChunk) raw += piece;
      buffer += piece;
      const events = buffer.split(/\r?\n\r?\n/);
      buffer = events.pop() || '';
      events.forEach(consume);
    }
    if (buffer) consume(buffer);
    // Some upstreams ignore stream: true and answer with one JSON document.
    if (!sawChunk && raw.trim().startsWith('{')) {
      let whole = null;
      try { whole = JSON.parse(raw); } catch {}
      if (whole) readChunk(whole);
    }
    return result;
  };

  // Reset Session
  document.querySelector('#btn-labs-clear')?.addEventListener('click', () => {
    activeAbortController?.abort();
    activeAbortController = null;
    setStreamingState(false);
    conversation = [];
    if (transcript) transcript.innerHTML = modelLabsWelcomeMarkup();
    if (compareResults) { compareResults.hidden = true; compareResults.innerHTML = ''; }
    resetBenchOutputs();
    if (tunePanel) tunePanel.hidden = true;
    updateStatus('Ready · stream through gateway', 'ready');
    input?.focus();
  });

  const buildMessages = (history, prompt, systemPrompt = '') => [
    ...(String(systemPrompt || '').trim() ? [{ role: 'system', content: String(systemPrompt).trim() }] : []),
    ...history,
    { role: 'user', content: prompt },
  ];

  // Run Prompt
  const runPrompt = async (rawPrompt) => {
    // If currently streaming, clicking send/stop cancels the stream!
    if (activeAbortController) {
      activeAbortController.abort();
      activeAbortController = null;
      setStreamingState(false);
      updateStatus('Generation stopped', 'ready');
      return;
    }

    const prompt = String(rawPrompt || '').trim();
    if (!prompt) return;

    if (!labsSelectedModel) {
      if (models.length > 0) {
        selectModel(models[0].id);
      } else {
        openPicker();
        return;
      }
    }

    const messages = buildMessages(conversation, prompt, systemPromptInput?.value);
    addBubble('user', prompt);
    if (input) {
      input.value = '';
      input.style.height = 'auto';
    }

    const responseBody = addBubble('assistant', '');
    responseBody.innerHTML = '<span class="mlab-thinking" role="status">Thinking<span class="mlab-thinking-dots"><i></i><i></i><i></i></span></span>';

    setStreamingState(true);
    updateStatus(`Streaming ${labsSelectedModel}…`, 'streaming');

    try {
      activeAbortController = new AbortController();
      const result = await streamCompletion(messages, (partial) => {
        renderCompletion(responseBody, partial);
        if (transcript) transcript.scrollTop = transcript.scrollHeight;
      }, activeAbortController.signal);
      renderCompletion(responseBody, result, true);
      if (transcript) transcript.scrollTop = transcript.scrollHeight;
      if (result.text.trim()) {
        conversation = [...conversation, { role: 'user', content: prompt }, { role: 'assistant', content: result.text }];
        updateStatus('Complete · recorded in Usage Ledger', 'ready');
      } else {
        updateStatus('No answer from the model', 'error');
      }
    } catch (error) {
      if (error?.name !== 'AbortError') {
        responseBody.textContent = `Gateway error: ${error.message}`;
        responseBody.parentElement.classList.add('error');
        updateStatus('Request failed · check Console Stream', 'error');
      }
    } finally {
      activeAbortController = null;
      setStreamingState(false);
      input?.focus();
    }
  };

  // ---------------------------------------------------------------------
  // Injection Bench: same user prompt + same model, before vs after the
  // system prompt is injected. "Published" mode targets the real custom
  // alias so the gateway performs the injection exactly as clients see it.
  // ---------------------------------------------------------------------
  let benchSource = 'draft';
  let benchDraftMode = 'append';
  const benchPublishedSelect = document.querySelector('#ib-published-model');
  const benchDraftTokens = document.querySelector('#ib-draft-tokens');
  const benchPublishBtn = document.querySelector('#ib-publish');
  const estimateTokens = (text) => {
    const t = String(text || '').trim();
    return t ? Math.max(1, Math.ceil(t.length / 4)) : 0;
  };
  const formatBenchMs = (ms) => (!Number.isFinite(ms) || ms <= 0) ? '—' : ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(2)} s`;
  // Mirrors backend mergeSystemPromptText (handlers/chat/alias_prompt.go).
  const mergeInjectedPrompt = (existing, injected, mode) => {
    const base = String(existing || '').trim();
    const add = String(injected || '').trim();
    if (!add) return base;
    if (!base || mode === 'override') return add;
    if (base.includes(add)) return base;
    return mode === 'prepend' ? `${add}\n\n${base}` : `${base}\n\n${add}`;
  };
  // A custom alias wraps a base target; the baseline must hit an alias with
  // the same target but no stored prompt, otherwise the gateway injects twice.
  const findBaseAliasFor = (rec) => {
    if (!rec) return null;
    const conn = rec.connectionId || '';
    return aliases.find((a) => a.alias !== rec.alias && Number(a.isActive ?? 1) === 1 &&
      !String(a.systemPrompt || '').trim() && a.provider === rec.provider &&
      a.upstreamModel === rec.upstreamModel && (a.connectionId || '') === conn) ||
      aliases.find((a) => a.alias !== rec.alias && Number(a.isActive ?? 1) === 1 &&
      !String(a.systemPrompt || '').trim() && a.provider === rec.provider && a.upstreamModel === rec.upstreamModel) || null;
  };

  // Aliases with a stored prompt are not in the base list; use their plain alias.
  const selectBenchBase = (alias) => {
    if (!compareModelSelect || !alias) return;
    const options = Array.from(compareModelSelect.options).map((option) => option.value);
    const match = options.includes(alias) ? alias : findBaseAliasFor(aliasMap.get(alias))?.alias;
    if (match && options.includes(match)) compareModelSelect.value = match;
  };

  const resetBenchOutputs = () => {
    const bodyA = document.querySelector('#labs-compare-body-a');
    const bodyB = document.querySelector('#labs-compare-body-b');
    if (bodyA) bodyA.innerHTML = '<div class="mlab-bench-empty">Baseline response appears here</div>';
    if (bodyB) bodyB.innerHTML = '<div class="mlab-bench-empty">Injected response appears here</div>';
    ['#ib-metrics-a', '#ib-metrics-b', '#ib-delta'].forEach((sel) => { const el = document.querySelector(sel); if (el) el.innerHTML = ''; });
    document.querySelector('#labs-copy-a')?.setAttribute('hidden', '');
    document.querySelector('#labs-copy-b')?.setAttribute('hidden', '');
  };

  const renderBenchMetrics = (selector, stats) => {
    const el = document.querySelector(selector);
    if (!el) return;
    if (!stats) { el.innerHTML = ''; return; }
    const chip = (label, value) => `<span class="ib-chip"><span>${escapeHtml(label)}</span><strong>${escapeHtml(value)}</strong></span>`;
    el.innerHTML = [
      chip('First token', formatBenchMs(stats.ttftMs)),
      chip('Total', formatBenchMs(stats.totalMs)),
      chip('Output', `~${stats.tokens.toLocaleString()} tok`),
    ].join('');
  };

  const renderBenchDelta = (a, b) => {
    const el = document.querySelector('#ib-delta');
    if (!el) return;
    if (!a || !b) { el.textContent = ''; return; }
    const parts = [];
    if (a.tokens > 0) {
      const pct = Math.round(((b.tokens - a.tokens) / a.tokens) * 100);
      parts.push(pct === 0 ? 'Same length' : `${Math.abs(pct)}% ${pct < 0 ? 'shorter' : 'longer'}`);
    }
    if (Number.isFinite(a.ttftMs) && Number.isFinite(b.ttftMs) && a.ttftMs > 0 && b.ttftMs > 0) {
      const diff = Math.round(b.ttftMs - a.ttftMs);
      parts.push(`first token ${diff >= 0 ? '+' : '−'}${formatBenchMs(Math.abs(diff)) === '—' ? '0 ms' : formatBenchMs(Math.abs(diff))}`);
    }
    el.textContent = parts.length ? `After vs before: ${parts.join(' · ')}` : '';
  };

  const refreshBenchLabels = () => {
    const beforeLabel = document.querySelector('#ib-before-label');
    const afterLabel = document.querySelector('#ib-after-label');
    if (benchSource === 'published') {
      const rec = aliasMap.get(String(benchPublishedSelect?.value || ''));
      const base = findBaseAliasFor(rec);
      if (beforeLabel) beforeLabel.textContent = base ? base.alias : 'No base alias published';
      if (afterLabel) afterLabel.textContent = rec ? rec.alias : '—';
      const promptEl = document.querySelector('#ib-published-prompt');
      const metaEl = document.querySelector('#ib-published-meta');
      if (promptEl) promptEl.textContent = rec ? String(rec.systemPrompt || '') : '';
      if (metaEl) metaEl.textContent = rec ? `${String(rec.systemPromptMode || 'append')} · ~${estimateTokens(rec.systemPrompt)} tokens` : '';
    } else {
      const model = String(compareModelSelect?.value || '') || 'Base model';
      const baseRec = aliasMap.get(model);
      const targetEl = document.querySelector('#ib-base-target');
      if (targetEl) targetEl.textContent = !baseRec ? '' : baseRec.provider === '__combo__' ? `Combo ${baseRec.upstreamModel}` : `Routes to ${providerName(baseRec.provider)}/${baseRec.upstreamModel}`;
      if (beforeLabel) beforeLabel.textContent = model;
      if (afterLabel) afterLabel.textContent = `${model} + ${benchDraftMode}`;
    }
    if (benchPublishBtn) benchPublishBtn.hidden = benchSource !== 'draft';
  };

  const updateDraftTokens = () => {
    if (benchDraftTokens) benchDraftTokens.textContent = `~${estimateTokens(compareB?.value).toLocaleString()} tokens`;
  };
  compareB?.addEventListener('input', updateDraftTokens);
  compareModelSelect?.addEventListener('change', refreshBenchLabels);
  benchPublishedSelect?.addEventListener('change', refreshBenchLabels);

  document.querySelectorAll('[data-ib-source]').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (btn.disabled) return;
      benchSource = btn.dataset.ibSource === 'published' ? 'published' : 'draft';
      document.querySelectorAll('[data-ib-source]').forEach((b) => {
        const on = b.dataset.ibSource === benchSource;
        b.classList.toggle('is-active', on);
        b.setAttribute('aria-selected', String(on));
      });
      document.querySelectorAll('[data-ib-pane]').forEach((pane) => { pane.hidden = pane.dataset.ibPane !== benchSource; });
      resetBenchOutputs();
      refreshBenchLabels();
    });
  });
  document.querySelectorAll('[data-ib-mode]').forEach((btn) => {
    btn.addEventListener('click', () => {
      benchDraftMode = btn.dataset.ibMode || 'append';
      document.querySelectorAll('[data-ib-mode]').forEach((b) => {
        const on = b.dataset.ibMode === benchDraftMode;
        b.classList.toggle('is-active', on);
        b.setAttribute('aria-checked', String(on));
      });
      refreshBenchLabels();
    });
  });

  const setBenchRunning = (running) => {
    const btn = document.querySelector('#labs-run-compare');
    if (!btn) return;
    btn.classList.toggle('is-running', running);
    const icon = btn.querySelector('.material-symbols-outlined');
    const label = btn.querySelector('.ib-run-label');
    if (icon) icon.textContent = running ? 'stop' : 'play_arrow';
    if (label) label.textContent = running ? 'Stop' : 'Run both';
  };

  const runCompare = async () => {
    const benchStatus = document.querySelector('#labs-bench-status');
    if (activeAbortController) {
      activeAbortController.abort();
      activeAbortController = null;
      setBenchRunning(false);
      updateStatus('Comparison cancelled', 'ready');
      if (benchStatus) benchStatus.textContent = 'Cancelled';
      return;
    }

    const prompt = String(compareInput?.value || '').trim();
    if (!prompt) {
      showToast('Type a question to run through both sides', 'error');
      compareInput?.focus();
      return;
    }
    const clientSystem = String(compareA?.value || '').trim();

    let beforeModel = '';
    let afterModel = '';
    let beforeSystem = clientSystem;
    let afterSystem = clientSystem;
    if (benchSource === 'published') {
      const rec = aliasMap.get(String(benchPublishedSelect?.value || ''));
      if (!rec) { showToast('Pick a published custom model first', 'error'); return; }
      const base = findBaseAliasFor(rec);
      if (!base) {
        showToast(`No plain alias targets ${providerName(rec.provider)}/${rec.upstreamModel}; publish one to get a clean baseline`, 'error');
        return;
      }
      beforeModel = base.alias;
      afterModel = rec.alias; // gateway injects the stored prompt server-side
    } else {
      const injected = String(compareB?.value || '').trim();
      beforeModel = afterModel = String(compareModelSelect?.value || '').trim();
      if (!beforeModel) { showToast('Pick a base model first', 'error'); return; }
      if (!injected) { showToast('Write the system prompt you want to inject', 'error'); compareB?.focus(); return; }
      afterSystem = mergeInjectedPrompt(clientSystem, injected, benchDraftMode);
    }

    resetBenchOutputs();
    refreshBenchLabels();
    const bodyA = document.querySelector('#labs-compare-body-a');
    const bodyB = document.querySelector('#labs-compare-body-b');
    const thinking = '<span class="mlab-thinking">Streaming<span class="mlab-thinking-dots"><i></i><i></i><i></i></span></span>';
    if (bodyA) bodyA.innerHTML = thinking;
    if (bodyB) bodyB.innerHTML = thinking;
    if (benchStatus) benchStatus.textContent = 'Streaming both sides…';
    updateStatus('Running Injection Bench…', 'streaming');
    setBenchRunning(true);

    const controller = new AbortController();
    activeAbortController = controller;
    const runSide = async (model, system, bodyEl, metricsSel) => {
      const t0 = performance.now();
      let ttftMs = NaN;
      try {
        const result = await streamCompletion(buildMessages([], prompt, system), (partial) => {
          if (!Number.isFinite(ttftMs)) ttftMs = performance.now() - t0;
          renderCompletion(bodyEl, partial);
        }, controller.signal, model);
        const stats = { ttftMs, totalMs: performance.now() - t0, tokens: estimateTokens(result.text) };
        renderCompletion(bodyEl, result, true);
        renderBenchMetrics(metricsSel, stats);
        return stats;
      } catch (error) {
        if (error?.name === 'AbortError') throw error;
        if (bodyEl) bodyEl.innerHTML = `<div class="ib-error">${escapeHtml(error?.message || 'Request failed')}</div>`;
        return null;
      }
    };

    try {
      const [statsA, statsB] = await Promise.all([
        runSide(beforeModel, beforeSystem, bodyA, '#ib-metrics-a'),
        runSide(afterModel, afterSystem, bodyB, '#ib-metrics-b'),
      ]);
      if (statsA) document.querySelector('#labs-copy-a')?.removeAttribute('hidden');
      if (statsB) document.querySelector('#labs-copy-b')?.removeAttribute('hidden');
      renderBenchDelta(statsA, statsB);
      const ok = statsA && statsB;
      if (benchStatus) benchStatus.textContent = ok ? 'Done · both requests logged in Usage' : 'Finished with errors';
      updateStatus(ok ? 'Comparison complete' : 'Comparison finished with errors', ok ? 'ready' : 'error');
    } catch (error) {
      if (error?.name !== 'AbortError' && benchStatus) benchStatus.textContent = `Failed: ${error.message}`;
    } finally {
      if (activeAbortController === controller) activeAbortController = null;
      setBenchRunning(false);
    }
  };

  compareInput?.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      runCompare();
    }
  });

  document.querySelector('#ib-use-chat')?.addEventListener('click', () => {
    if (benchSource === 'published') {
      const target = String(benchPublishedSelect?.value || '');
      if (target) selectModel(target);
      if (systemPromptInput) systemPromptInput.value = String(compareA?.value || '');
    } else {
      const base = String(compareModelSelect?.value || '');
      if (base) selectModel(base);
      if (systemPromptInput) systemPromptInput.value = mergeInjectedPrompt(compareA?.value, compareB?.value, benchDraftMode);
    }
    updateSystemPromptState();
    if (input && compareInput?.value) input.value = compareInput.value;
    switchMode('chat');
  });

  benchPublishBtn?.addEventListener('click', () => {
    const injected = String(compareB?.value || '').trim();
    if (!injected) { showToast('Write a system prompt before publishing', 'error'); compareB?.focus(); return; }
    resetStudioForm();
    if (studioBaseSelect && compareModelSelect?.value) studioBaseSelect.value = compareModelSelect.value;
    if (studioModeSelect) studioModeSelect.value = benchDraftMode;
    if (studioPromptInput) studioPromptInput.value = injected;
    updateStudioHelpers();
    switchMode('studio');
  });

  updateDraftTokens();
  selectBenchBase(labsSelectedModel);
  refreshBenchLabels();

  // Wire bench copy buttons
  document.querySelector('#labs-copy-a')?.addEventListener('click', async () => {
    const text = document.querySelector('#labs-compare-body-a .mlab-answer')?.textContent || '';
    if (text) {
      await copyText(text);
      showToast('Copied baseline response', 'info');
    }
  });
  document.querySelector('#labs-copy-b')?.addEventListener('click', async () => {
    const text = document.querySelector('#labs-compare-body-b .mlab-answer')?.textContent || '';
    if (text) {
      await copyText(text);
      showToast('Copied injected response', 'info');
    }
  });

  // Suggestion chips
  document.querySelectorAll('[data-labs-suggestion]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const prompt = btn.dataset.labsSuggestion;
      if (!labsSelectedModel && models.length > 0) {
        selectModel(models[0].id);
      }
      runPrompt(prompt);
    });
  });

  document.querySelector('#labs-run-compare')?.addEventListener('click', runCompare);
  input?.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      form?.requestSubmit();
    }
  });
  form?.addEventListener('submit', (event) => {
    event.preventDefault();
    runPrompt(input?.value);
  });
}

function renderUsage(payload) {
  if (payload) {
    cachedUsagePayload = payload;
  }
  const p = cachedUsagePayload || {};
  const active = Array.isArray(p.activeRequests) ? p.activeRequests : [];
  // The backend can merge live tracker rows and SQLite rows that use
  // different RFC3339 timezone offsets. Sort by parsed instants here as a
  // final UI-side guard instead of trusting raw timestamp string order.
  const recent = sortRecentRequests(Array.isArray(p.recentRequests) ? p.recentRequests : []);
  const history = p.usageHistory || null;
  const cursorHistory = Boolean(history);
  // Extract prompt & completion tokens from either Go engine or Next.js engine
  const promptTokens = Number(p.promptTokens ?? p.totalPromptTokens ?? 0);
  const completionTokens = Number(p.completionTokens ?? p.totalCompletionTokens ?? 0);
  const totalTokens = Number(p.totalTokens ?? (promptTokens + completionTokens) ?? 0);
  const totalCost = Number(p.totalCost || 0);

  let totalRequests = Number(p.totalRequests || 0);
  if (totalRequests === 0 && p.byProvider && typeof p.byProvider === 'object') {
    totalRequests = Object.values(p.byProvider).reduce((acc, x) => acc + (Number(x?.requests) || 0), 0);
  }
  if (p.totalRequests == null && recent.length > 0) {
    totalRequests = recent.length;
  }

  // Extract daily breakdown array from either p.daily or p.byModel
  let daily = Array.isArray(p.daily) ? p.daily : [];
  if (daily.length === 0 && p.byModel && typeof p.byModel === 'object') {
    const dayMap = new Map();
    Object.values(p.byModel).forEach((m) => {
      const d = m.lastUsed || '';
      if (d) {
        if (!dayMap.has(d)) dayMap.set(d, { date: d, requests: 0, tokens: 0, cost: 0 });
        const entry = dayMap.get(d);
        entry.requests += Number(m.requests) || 0;
        entry.tokens += (Number(m.promptTokens) || 0) + (Number(m.completionTokens) || 0);
        entry.cost += Number(m.cost) || 0;
      }
    });
    daily = Array.from(dayMap.values()).sort((a, b) => b.date.localeCompare(a.date));
  }

  // Generate sparkline trend data points
  const requestPoints = daily.map(d => Number(d.requests) || 0).reverse();
  const tokenPoints = daily.map(d => Number(d.tokens || (Number(d.promptTokens || 0) + Number(d.completionTokens || 0))) || 0).reverse();
  const costPoints = daily.map(d => Number(d.cost) || 0).reverse();

  // Paginate Recent Request History
  const recentList = cursorHistory ? recent : (recent.length ? recent : active);
  const totalRecentPages = cursorHistory ? 1 : (Math.ceil(recentList.length / usageRecentPageSize) || 1);
  if (usageRecentPage > totalRecentPages) usageRecentPage = totalRecentPages;
  if (usageRecentPage < 1) usageRecentPage = 1;

  const startRecentIdx = cursorHistory ? usageHistoryStack.length * usageRecentPageSize : (usageRecentPage - 1) * usageRecentPageSize;
  const endRecentIdx = cursorHistory ? startRecentIdx + recentList.length : Math.min(startRecentIdx + usageRecentPageSize, recentList.length);
  const pageRecentItems = cursorHistory ? recentList : recentList.slice(startRecentIdx, endRecentIdx);

  return `
    <form class="filter-bar" id="usage-filters">
      <div class="usage-window-field">
        <label for="usage-window-select">Window</label>
        <select id="usage-window-select" name="days">
          <option value="all" selected>All time</option>
          <option value="90">Last 90 days</option>
          <option value="30">Last 30 days</option>
          <option value="7">Last 7 days</option>
          <option value="1">Last 24 hours</option>
        </select>
      </div>
      <label>Provider<input name="provider" placeholder="Any provider" /></label>
      <label>Model<input name="model" placeholder="Any model" /></label>
      <span id="usage-filter-status" class="usage-filter-status" role="status"></span>
    </form>

    <div class="usage-summary">
      <!-- 1. TOTAL REQUESTS CARD -->
      <div class="usage-metric-card requests">
        <div class="usage-metric-header">
          <span class="usage-metric-kicker">Total requests</span>
        </div>
        <div class="usage-metric-body">
          <div class="usage-metric-val" id="usage-total-requests">${totalRequests.toLocaleString()}</div>
          <div class="usage-metric-spark" id="usage-spark-requests">${renderSparkline(requestPoints, 'var(--accent)')}</div>
        </div>
        <div class="usage-metric-footer">
          <span>In selected window</span>
          <span class="ui-text-accent">${recentList.length} stream traces</span>
        </div>
      </div>

      <!-- 2. TOKEN USAGE CARD -->
      <div class="usage-metric-card tokens">
        <div class="usage-metric-header">
          <span class="usage-metric-kicker">Token usage</span>
        </div>
        <div class="usage-metric-body">
          <div class="usage-metric-val" id="usage-total-tokens" title="${totalTokens.toLocaleString('en-US')} tokens">${formatTokenCount(totalTokens)}</div>
          <div class="usage-metric-spark" id="usage-spark-tokens">${renderSparkline(tokenPoints, 'var(--emerald)')}</div>
        </div>
        <div class="usage-metric-footer">
          <span>Input and output</span>
          <span class="ui-text-success" title="${promptTokens.toLocaleString('en-US')} in / ${completionTokens.toLocaleString('en-US')} out">${(promptTokens > 0 || completionTokens > 0) ? `${formatTokenCount(promptTokens)} in / ${formatTokenCount(completionTokens)} out` : 'Zero alloc'}</span>
        </div>
      </div>

      <!-- 3. ESTIMATED COST CARD -->
      <div class="usage-metric-card cost">
        <div class="usage-metric-header">
          <span class="usage-metric-kicker">Estimated cost</span>
        </div>
        <div class="usage-metric-body">
          <div class="usage-metric-val" id="usage-total-cost">${totalCost > 0 ? `$${totalCost.toFixed(4)}` : '$0.00'}</div>
          <div class="usage-metric-spark" id="usage-spark-cost">${renderSparkline(costPoints, 'var(--purple)')}</div>
        </div>
        <div class="usage-metric-footer">
          <span>From provider prices</span>
        </div>
      </div>
    </div>


    <!-- Recent Requests Activity Table Card with Pagination -->
    <div class="card usage-recent-card" style="padding:14px;">
      <div class="card-top" style="margin-bottom:10px;">
        <div>
          <h3 style="font-size:14px; margin:2px 0 0;">Recent requests</h3>
        </div>
        <span style="font-size:12px; font-family:var(--mono); color:var(--dim);" id="usage-recent-count-badge">${recentList.length} requests</span>
      </div>
      <div class="data-table-container">
        <table class="data-table">
          <thead>
            <tr>
              <th style="width:75px;">Time</th>
              <th>Model</th>
              <th>Provider and account</th>
              <th>Proxy</th>
              <th>Key and source</th>
              <th style="width:80px;">Tokens</th>
              <th style="text-align: right; width:70px;">Status</th>
            </tr>
          </thead>
          <tbody id="usage-recent-tbody">
              ${pageRecentItems.length ? pageRecentItems.map((item, rowIndex) => {
                const timeStr = formatWIBTime(item.timestamp);
                const dateStr = formatWIBDate(item.timestamp);
                const toks = Number((item.promptTokens || 0) + (item.completionTokens || 0));
                const isErr = item.status === 'error' || String(item.status).startsWith('4') || String(item.status).startsWith('5');
                const displayStatus = (item.status === 'ok' || item.status === 'success') ? '200' : String(item.status || item.count || '200');
                const pName = item.provider || item.rawProvider || 'Gateway';
                const accName = withProviderNames(item.account || item.connectionId || '--');
                const proxyName = item.proxy || 'Direct';
                const isRelay = proxyName !== 'Direct' && proxyName !== '--';
                const displayModel = (item.publicModel && item.publicModel !== 'unknown') ? item.publicModel : (item.model || '--');
                const clientIdentity = item.clientIdentity || 'Unknown Client';
                const clientUser = item.clientUser || '';
                const clientTitle = [clientIdentity, clientUser].filter(Boolean).join(' · ');
                const clientIP = item.clientIp || '';
                const clientSource = item.clientSource || '';
                const clientMeta = [clientIP, clientSource].filter(Boolean).join(' · ') || '--';
                return `
                  <tr class="usage-row-enter" style="--row-i:${Math.min(rowIndex, 24)}" data-request-key="${escapeHtml(item.id || `${item.timestamp}|${item.provider}|${displayModel}|${item.account || ''}`)}">
                    <td>
                      <div style="font-family:var(--mono); line-height:1.2;">
                        <span style="font-size:12px; color:var(--text-bright); font-weight:500;">${escapeHtml(timeStr)}</span>
                        <small style="display:block; font-size:12px; color:var(--muted);">${escapeHtml(dateStr)}</small>
                      </div>
                    </td>
                    <td><code class="model-id-code" style="font-size:12px;">${escapeHtml(displayModel)}</code></td>
                    <td>
                      <div style="line-height:1.25;">
                        <strong style="color:var(--text-bright); font-size:12px;">${escapeHtml(pName)}</strong>
                        <small style="display:block; font-size:12px; font-family:var(--mono); color:var(--muted); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; max-width:180px;">${escapeHtml(accName)}</small>
                      </div>
                    </td>
                    <td>
                      <div style="line-height:1.25;">
                        <span class="table-badge ${isRelay ? 'purple' : ''}">${escapeHtml(proxyName)}</span>
                        ${item.strategy ? `<small class="ui-mono-muted" style="display:block; font-size:12px;  margin-top:2px;">${escapeHtml(item.strategy)}</small>` : ''}
                      </div>
                    </td>
                    <td>
                      <div style="line-height:1.3; max-width:230px;">
                        <strong style="display:block; color:var(--text-bright); font-size:12px; white-space:nowrap; overflow:hidden; text-overflow:ellipsis;" title="${escapeHtml(clientTitle)}">${escapeHtml(clientIdentity)}${clientUser ? ` <span style="font-weight:500; color:var(--muted);">(${escapeHtml(clientUser)})</span>` : ''}</strong>
                        <small style="display:block; font-size:12px; font-family:var(--mono); color:var(--muted); white-space:nowrap; overflow:hidden; text-overflow:ellipsis;" title="${escapeHtml(clientMeta)}">${escapeHtml(clientMeta)}</small>
                      </div>
                    </td>
                    <td><span class="table-cell-mono" style="font-size:12px; color:var(--text);">${toks > 0 ? toks.toLocaleString() : '--'}</span></td>
                    <td style="text-align: right;"><span class="table-badge ${isErr ? 'inactive' : 'active'}">${escapeHtml(displayStatus)}</span></td>
                  </tr>
                `;
              }).join('') : '<tr><td colspan="7" style="text-align:center; color:var(--dim); padding:20px;">No requests recorded yet.</td></tr>'}
            </tbody>
          </table>
        </div>
        <!-- Recent Requests Pagination Footer -->
        <div class="aliases-pagination-bar" style="padding:6px 12px; margin-top:8px;">
          <span style="font-size:12px;">${cursorHistory ? `Page <strong>${usageHistoryStack.length + 1}</strong> · <strong>${recentList.length}</strong> records` : `Showing <strong>${recentList.length > 0 ? startRecentIdx + 1 : 0}&ndash;${endRecentIdx}</strong> of <strong>${recentList.length}</strong>`}</span>
          <div class="aliases-pagination-controls">
            <button type="button" class="alias-page-btn" id="btn-usage-recent-prev" ${cursorHistory ? (usageHistoryStack.length === 0 ? 'disabled' : '') : (usageRecentPage <= 1 ? 'disabled' : '')}>&larr; Prev</button>
            <span style="font-size:12px; padding:0 3px;">${cursorHistory ? `Cursor page ${usageHistoryStack.length + 1}` : `Page ${usageRecentPage} / ${totalRecentPages}`}</span>
            <button type="button" class="alias-page-btn" id="btn-usage-recent-next" ${cursorHistory ? (!usageHistoryNextCursor ? 'disabled' : '') : (usageRecentPage >= totalRecentPages ? 'disabled' : '')} style="padding:2px 6px; font-size:12px;">Next &rarr;</button>
          </div>
        </div>
      </div>
    </div>
  `;
}

function renderUsageSkeleton() {
  const widths = [[62, 48], [70], [58, 40], [44], [72, 52], [46], [38]];
  const row = (i) => `
    <tr class="usage-skeleton-row" style="--row-i:${i}" aria-hidden="true">
      ${widths.map((w) => `<td>${w.map((pct, j) => `<span class="usage-skel${j ? ' small' : ''}" style="width:${pct - ((i * 7) % 18)}%"></span>`).join('')}</td>`).join('')}
    </tr>`;
  return `
    <div class="usage-summary" aria-hidden="true">
      ${[0, 1, 2].map((i) => `<div class="usage-metric-card usage-skeleton-card" style="--row-i:${i}"><span class="usage-skel small" style="width:36%"></span><span class="usage-skel big" style="width:48%"></span><span class="usage-skel small" style="width:64%"></span></div>`).join('')}
    </div>
    <div class="card usage-recent-card is-loading" style="padding:14px;" role="status" aria-label="Loading usage ledger">
      <div class="data-table-container">
        <table class="data-table"><tbody>${Array.from({ length: usageRecentPageSize }, (_, i) => row(i)).join('')}</tbody></table>
      </div>
    </div>
  `;
}

function sortRecentRequests(items) {
  if (!Array.isArray(items)) return [];
  return [...items].sort((a, b) => {
    const left = Date.parse(a?.timestamp || '') || 0;
    const right = Date.parse(b?.timestamp || '') || 0;
    if (right !== left) return right - left;
    return String(b?.id || '').localeCompare(String(a?.id || ''));
  });
}

function renderLogs(payload = {}) {
  const recent = sortRecentRequests(payload.recentRequests);
  window.__owLogStreamSeed = recent;

  return `
    <div class="console-view-container">
      <div class="ow-ls-plate">
        <div class="ow-ls-head">
          <div class="ow-ls-title">
            <span class="material-symbols-outlined" style="color:#2cc4ea; font-size:20px;">manage_search</span>
            <span>Log stream</span>
            <span class="table-badge" id="console-inflight-badge">0 In-flight</span>
          </div>
          <div class="ow-ls-live">
            <span class="ow-ls-dot" id="console-stream-pulse-dot"></span>
            <span id="console-stream-status-text">Live</span>
          </div>
        </div>

        <div class="ow-ls-controls">
          <label class="ow-ls-search-box" for="console-search-input">
            <span class="material-symbols-outlined" style="font-size:16px;">search</span>
            <input class="ow-ls-search-input" id="console-search-input" placeholder="Filter lines (source, model, status...)" spellcheck="false" />
          </label>
          <select class="console-prov-select" id="console-provider-filter">
            <option value="all" selected>All Providers</option>
            <option value="codex">Codex</option>
            <option value="antigravity">Antigravity</option>
            <option value="gemini">Google Gemini</option>
            <option value="openai">OpenAI</option>
            <option value="mistral">Mistral</option>
            <option value="freepi">FreePi</option>
            <option value="custom">Custom Nodes</option>
          </select>
          <button class="secondary-button" id="btn-console-pause" type="button">Pause</button>
          <button class="danger-button" id="btn-console-clear" type="button">Clear</button>
        </div>

        <div class="ow-ls-levels" id="console-level-filters" role="group" aria-label="Levels">
          <button type="button" class="ow-ls-level-btn" data-lv="debug" aria-pressed="false">
            <span class="ow-ls-level-bar"></span> Debug <span class="ow-ls-level-count" id="lv-count-debug">0</span>
          </button>
          <button type="button" class="ow-ls-level-btn active" data-lv="info" aria-pressed="true">
            <span class="ow-ls-level-bar"></span> Info <span class="ow-ls-level-count" id="lv-count-info">0</span>
          </button>
          <button type="button" class="ow-ls-level-btn active" data-lv="warn" aria-pressed="true">
            <span class="ow-ls-level-bar"></span> Warn <span class="ow-ls-level-count" id="lv-count-warn">0</span>
          </button>
          <button type="button" class="ow-ls-level-btn active" data-lv="error" aria-pressed="true">
            <span class="ow-ls-level-bar"></span> Error <span class="ow-ls-level-count" id="lv-count-error">0</span>
          </button>
        </div>

        <div class="ow-ls-viewport">
          <div class="ow-ls-scroll" id="console-scroll-container">
            <div id="console-terminal-body"></div>
          </div>
          <button type="button" class="ow-ls-jump-btn" id="btn-ls-jump" style="display:none;"></button>
        </div>

        <div class="ow-ls-footer">
          <span id="console-footer-count">0 of 0 lines</span>
          <span id="console-footer-errors">0 errors</span>
        </div>
      </div>
    </div>
  `;
}

let poolSearchQuery = '';
let poolTypeFilter = 'all';
let poolStatusFilter = 'all';
let poolCurrentPage = 1;
let poolPageSize = 15;
let cachedPoolsPayload = { proxyPools: [] };
const selectedPools = new Set();

let authLogsCurrentPage = 1;
const authLogsPageSize = 10;
let authLogCursor = '';
let authLogNextCursor = '';
let authLogCursorStack = [];

function renderAuthLogs(payload = {}) {
  const p = payload || {};
  const logs = Array.isArray(p.logs) ? p.logs : [];
  const total = Number(p.total || logs.length);
  const hasMore = p.hasMore === true || (!Object.prototype.hasOwnProperty.call(p, 'hasMore') && logs.length >= authLogsPageSize);
  const page = authLogCursorStack.length + 1;
  const security = p.securitySummary || {};
  const securityCardMarkup = security && security.status ? `
      <div style="display:grid; grid-template-columns:repeat(auto-fit,minmax(130px,1fr)); gap:6px; margin-bottom:12px;">
        <div class="stat-card-v2" style="padding:10px;"><span class="stat-card-kicker">Migration</span><strong style="display:block; margin-top:4px; color:var(--text-bright); font-size:13px;">${escapeHtml(security.status || 'ACTIVE')}</strong><small style="color:var(--muted); font-size:12px;">Security posture</small></div>
        <div class="stat-card-v2" style="padding:10px;"><span class="stat-card-kicker">Plaintext legacy</span><strong style="display:block; margin-top:4px; font-size:13px;" class="${Number(security.plaintextKeys || 0) > 0 ? 'ui-text-danger' : 'ui-text-success'}">${escapeHtml(String(security.plaintextKeys ?? '--'))}</strong><small style="color:var(--muted); font-size:12px;">Unsafe keys</small></div>
        <div class="stat-card-v2" style="padding:10px;"><span class="stat-card-kicker">Hashed keys</span><strong style="display:block; margin-top:4px; color:var(--lime); font-size:13px;">${escapeHtml(String(security.hashedKeys ?? '--'))}</strong><small style="color:var(--muted); font-size:12px;">Protected keys</small></div>
        <div class="stat-card-v2" style="padding:10px;"><span class="stat-card-kicker">Inactive</span><strong style="display:block; margin-top:4px; color:var(--text-bright); font-size:13px;">${escapeHtml(String(security.inactiveKeys ?? '--'))}</strong><small style="color:var(--muted); font-size:12px;">Revoked keys</small></div>
      </div>` : '';
  const rows = logs.length ? logs.map((entry, rowIndex) => `
    <tr class="usage-row-enter" style="--row-i:${Math.min(rowIndex, 24)}">
      <td>${escapeHtml(formatWIBTimestamp(entry.timestamp || Date.now()))}</td>
      <td><span class="table-badge ${Number(entry.status) >= 400 ? 'danger' : 'active'}">${escapeHtml(entry.event || '--')}</span></td>
      <td><code>${escapeHtml(entry.ip || '--')}</code></td>
      <td>${escapeHtml(`${entry.method || ''} ${entry.path || ''}`.trim() || '--')}</td>
      <td>${escapeHtml(String(entry.status || '--'))}</td>
      <td title="${escapeHtml(entry.userAgent || '--')}"><code style="max-width:140px; display:inline-block; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;">${escapeHtml(entry.userAgent || '--')}</code></td>
      <td>${escapeHtml(entry.detail || '--')}</td>
    </tr>`).join('') : `
    <tr><td colspan="7" style="text-align:center; padding:28px; color:var(--muted);">Belum ada auth event.</td></tr>`;
  return `
    <div class="card paginated-surface" style="padding:16px;">
      ${securityCardMarkup}
      <div class="data-table-container">
        <table class="data-table"><thead><tr><th>Time</th><th>Event</th><th>IP Address</th><th>Request</th><th>Status</th><th>User Agent</th><th>Detail</th></tr></thead><tbody>${rows}</tbody></table>
      </div>
      <div class="authlogs-pagination-bar" style="display:flex; justify-content:space-between; align-items:center; margin-top:12px; font:12px var(--mono); color:var(--muted);">
          <div>Showing <strong>${logs.length}</strong>${p.total != null ? ` of <strong>${total.toLocaleString()}</strong> events` : ' events'} · Credentials are never stored</div>
          <div style="display:flex; gap:8px; align-items:center;">
          <button type="button" class="secondary-button" id="btn-authlogs-prev" ${authLogCursorStack.length === 0 ? 'disabled' : ''}>Prev</button>
          <span>Page ${page}</span>
          <button type="button" class="secondary-button" id="btn-authlogs-next" ${!hasMore || !authLogNextCursor ? 'disabled' : ''}>Next</button>
        </div>
      </div>
    </div>`;
}

function bindAuthLogs() {
  const loadAuthLogsPage = async (direction, btn) => {
    if (direction === 'prev' && authLogCursorStack.length === 0) return;
    if (direction === 'next' && !authLogNextCursor) return;
    const restoreScroll = captureScrollAnchor(btn);
    const surface = content.querySelector('.paginated-surface');
    surface?.classList.add('is-loading');
    const prevCursor = authLogCursor;
    if (direction === 'prev') {
      authLogCursor = authLogCursorStack.pop() || '';
    } else {
      authLogCursorStack.push(authLogCursor);
      authLogCursor = authLogNextCursor;
    }
    try {
      const [logs, securitySummary] = await Promise.all([
        request(`/api/auth-logs?limit=${authLogsPageSize}&cursor=${encodeURIComponent(authLogCursor)}`),
        request('/api/admin/security/summary').catch(() => ({}))
      ]);
      authLogNextCursor = logs.nextCursor || '';
      content.innerHTML = renderAuthLogs({ ...logs, securitySummary });
      bindAuthLogs();
      restoreScroll('.authlogs-pagination-bar');
    } catch {
      if (direction === 'prev') authLogCursorStack.push(authLogCursor);
      else authLogCursorStack.pop();
      authLogCursor = prevCursor;
      surface?.classList.remove('is-loading');
    }
  };
  const prevBtn = document.querySelector('#btn-authlogs-prev');
  const nextBtn = document.querySelector('#btn-authlogs-next');
  prevBtn?.addEventListener('click', () => loadAuthLogsPage('prev', prevBtn));
  nextBtn?.addEventListener('click', () => loadAuthLogsPage('next', nextBtn));
}

function getFilteredProxyPools(allRows = []) {
  const q = poolSearchQuery.trim().toLowerCase();
  return allRows.filter((item) => {
    let d = {};
    try { d = typeof item.data === 'string' ? JSON.parse(item.data) : (item.data || {}); } catch {}
    const name = (item.name || d.name || item.id || '').toLowerCase();
    const url = (item.proxyUrl || d.proxyUrl || item.url || d.url || item.data || '').toLowerCase();
    const pType = (item.type || d.type || 'http').toLowerCase();
    const isActive = item.isActive === 1 || item.isActive === true || item.isActive === '1';
    const testStatus = (item.testStatus || d.testStatus || (isActive ? 'active' : 'untested')).toLowerCase();
    const isErr = testStatus === 'error' || testStatus === 'failed' || Boolean(d.lastError);
    const isPass = testStatus === 'active' || testStatus === 'pass' || testStatus === 'passed';

    if (q && !name.includes(q) && !url.includes(q) && !String(item.id || '').toLowerCase().includes(q)) return false;
    if (poolTypeFilter !== 'all' && pType !== poolTypeFilter) return false;
    if (poolStatusFilter === 'active' && !isActive) return false;
    if (poolStatusFilter === 'disabled' && isActive) return false;
    if (poolStatusFilter === 'passed' && !isPass) return false;
    if (poolStatusFilter === 'error' && !isErr) return false;
    return true;
  });
}

// Also clears the stored error, which would keep the proxy in "Delete failed".
function markPoolPassed(pool) {
  pool.testStatus = 'active';
  pool.isActive = true;
  try {
    const data = typeof pool.data === 'string' ? JSON.parse(pool.data) : { ...pool.data };
    delete data.lastError;
    delete data.testStatus;
    pool.data = typeof pool.data === 'string' ? JSON.stringify(data) : data;
  } catch {}
}

function renderPools(payload) {
  if (payload) cachedPoolsPayload = payload;
  const allRows = cachedPoolsPayload.proxyPools || [];
  const validPoolIds = new Set(allRows.map((item) => String(item.id)));
  for (const id of Array.from(selectedPools)) {
    if (!validPoolIds.has(id)) selectedPools.delete(id);
  }
  const errorPools = allRows.filter((item) => {
    let d = {};
    try { d = typeof item.data === 'string' ? JSON.parse(item.data) : (item.data || {}); } catch {}
    const status = String(item.testStatus || d.testStatus || '').toLowerCase();
    return status === 'error' || status === 'failed' || Boolean(d.lastError);
  });

  // Type counts
  const typeCounts = { all: allRows.length, vercel: 0, cloudflare: 0, deno: 0, http: 0 };
  allRows.forEach((item) => {
    let d = {};
    try { d = typeof item.data === 'string' ? JSON.parse(item.data) : (item.data || {}); } catch {}
    const t = (item.type || d.type || 'http').toLowerCase();
    if (typeCounts[t] !== undefined) typeCounts[t]++;
    else typeCounts[t] = 1;
  });

  // Status counts
  const statusCounts = { all: allRows.length, passed: 0, error: 0, active: 0, disabled: 0 };
  allRows.forEach((item) => {
    let d = {};
    try { d = typeof item.data === 'string' ? JSON.parse(item.data) : (item.data || {}); } catch {}
    const isActive = item.isActive === 1 || item.isActive === true || item.isActive === '1';
    const ts = String(item.testStatus || d.testStatus || (isActive ? 'active' : 'untested')).toLowerCase();
    if (isActive) statusCounts.active++;
    else statusCounts.disabled++;
    if (ts === 'active' || ts === 'pass' || ts === 'passed') statusCounts.passed++;
    if (ts === 'error' || ts === 'failed' || Boolean(d.lastError)) statusCounts.error++;
  });

  // Filter by search, type, and status
  const filtered = getFilteredProxyPools(allRows);

  const totalPages = Math.ceil(filtered.length / poolPageSize) || 1;
  if (poolCurrentPage > totalPages) poolCurrentPage = totalPages;
  if (poolCurrentPage < 1) poolCurrentPage = 1;

  const startIdx = (poolCurrentPage - 1) * poolPageSize;
  const endIdx = Math.min(startIdx + poolPageSize, filtered.length);
  const pageRows = filtered.slice(startIdx, endIdx);
  const pagePoolIds = pageRows.map((item) => String(item.id));
  const pageSelectedCount = pagePoolIds.filter((id) => selectedPools.has(id)).length;
  const allOnPageSelected = pagePoolIds.length > 0 && pageSelectedCount === pagePoolIds.length;

  const table = filtered.length ? `
    <div class="data-table-container card paginated-surface" style="padding:0; overflow-x:auto; -webkit-overflow-scrolling:touch; margin-top:10px;">
      <table class="data-table" style="min-width:720px; width:100%;">
        <thead>
          <tr>
            <th style="width:36px; text-align:center;">
              <input type="checkbox" id="pool-select-all" title="Select all pools on this page" ${allOnPageSelected ? 'checked' : ''} />
            </th>
            <th style="width:90px;">Status</th>
            <th>Pool Name</th>
            <th style="width:90px;">Type</th>
            <th>Proxy / Relay URL</th>
            <th style="width:110px;">Test Status</th>
            <th class="table-cell-actions" style="width:140px; min-width:140px; text-align:right;">Action</th>
          </tr>
        </thead>
        <tbody>
          ${pageRows.map((item, rowIndex) => {
            let d = {};
            try { d = typeof item.data === 'string' ? JSON.parse(item.data) : (item.data || {}); } catch {}
            const poolName = item.name || d.name || item.id;
            const proxyType = (item.type || d.type || 'http').toUpperCase();
            const url = item.proxyUrl || d.proxyUrl || item.url || d.url || item.data || '--';
            const isActive = item.isActive === 1 || item.isActive === true || item.isActive === '1';
            const testStatus = item.testStatus || d.testStatus || (isActive ? 'active' : 'untested');
            const isTestOk = testStatus === 'active' || testStatus === 'pass' || testStatus === 'passed';
            const isTestErr = testStatus === 'error' || testStatus === 'failed';
            const isChecked = selectedPools.has(String(item.id));
            return `
              <tr class="usage-row-enter" style="--row-i:${Math.min(rowIndex, 24)}" id="row-pool-${escapeHtml(item.id)}" data-pool-id="${escapeHtml(item.id)}">
                <td style="text-align:center;">
                  <input type="checkbox" class="pool-row-checkbox" data-select-pool="${escapeHtml(item.id)}" ${isChecked ? 'checked' : ''} />
                </td>
                <td>
                  <span class="table-badge ${isActive ? 'active' : 'inactive'}" id="badge-active-${escapeHtml(item.id)}">
                    ${isActive ? 'Active' : 'Disabled'}
                  </span>
                </td>
                <td><strong style="color:var(--text-bright);">${escapeHtml(poolName)}</strong></td>
                <td><span class="table-badge purple">${escapeHtml(proxyType)}</span></td>
                <td><code class="model-id-code" style="font-size:12px;">${escapeHtml(url)}</code></td>
                <td>
                  <span class="table-badge ${isTestOk ? 'active' : (isTestErr ? 'error' : 'inactive')}" id="badge-status-${escapeHtml(item.id)}">
                    ${isTestOk ? 'Passed' : (isTestErr ? 'Error' : escapeHtml(sentenceCase(testStatus)))}
                  </span>
                </td>
                <td class="table-cell-actions" style="text-align:right; white-space:nowrap; min-width:140px;">
                  <button class="secondary-button" data-test-pool="${escapeHtml(item.id)}" id="btn-test-pool-${escapeHtml(item.id)}" style="margin-right:4px;">Test</button>
                  <button class="danger-button" data-delete="pools" data-id="${escapeHtml(item.id)}">Delete</button>
                </td>
              </tr>
            `;
          }).join('')}
        </tbody>
      </table>

      <!-- Pagination Footer -->
      <div class="aliases-pagination-bar">
        <div class="card-subtitle">
          Showing <strong>${filtered.length > 0 ? startIdx + 1 : 0}&ndash;${endIdx}</strong> of <strong>${filtered.length}</strong> pools ${filtered.length !== allRows.length ? `(filtered from ${allRows.length})` : ''}
        </div>

        <div class="aliases-pagination-controls">
          <label class="ui-row card-subtitle" style="margin-right:6px;">
            Per page:
            <select id="pool-page-size-select" class="console-prov-select" style="padding:3px 6px;">
              <option value="15" ${poolPageSize === 15 ? 'selected' : ''}>15</option>
              <option value="25" ${poolPageSize === 25 ? 'selected' : ''}>25</option>
              <option value="50" ${poolPageSize === 50 ? 'selected' : ''}>50</option>
              <option value="100" ${poolPageSize === 100 ? 'selected' : ''}>100</option>
            </select>
          </label>

          <button type="button" class="alias-page-btn" id="btn-pool-prev" ${poolCurrentPage <= 1 ? 'disabled' : ''}>&larr; Prev</button>
          <span class="ui-mono-muted">Page <strong>${poolCurrentPage}</strong> / ${totalPages}</span>
          <button type="button" class="alias-page-btn" id="btn-pool-next" ${poolCurrentPage >= totalPages ? 'disabled' : ''}>Next &rarr;</button>
        </div>
      </div>
    </div>
  ` : emptySurface('No proxy pools found matching your filter criteria.');

  return `
    <div class="card" style="margin-bottom:12px; padding:16px 20px;">
      <div class="ui-row-between">
        <div class="ui-row">
          <span class="table-badge active">Rotation ready</span>
          <span class="card-subtitle" style="margin:0;">Deploy serverless relays or add HTTP/SOCKS5 proxies to bypass IP throttling.</span>
        </div>

        <div class="ui-row">
          ${allRows.length > 0 ? `
            <button class="solid-button" id="btn-test-all-pools">
              <span class="material-symbols-outlined">health_and_safety</span>
              Health Check All (${allRows.length})
            </button>
          ` : ''}
          ${errorPools.length > 0 ? `
            <button class="danger-button" id="btn-delete-error-pools">
              <span class="material-symbols-outlined" style="font-size:16px;">delete_sweep</span>
              Delete Errors (${errorPools.length})
            </button>
          ` : ''}
          <div class="deploy-actions ui-row">
            <button data-deploy="custom" class="secondary-button">+ Custom</button>
            <button data-deploy="cloudflare" class="secondary-button">Cloudflare</button>
            <button data-deploy="deno" class="secondary-button">Deno</button>
            <button data-deploy="vercel" class="secondary-button">Vercel</button>
          </div>
        </div>
      </div>
      <div id="deploy-form-slot" style="width:100%; margin-top:8px;"></div>
    </div>

    <!-- Search, Filter & Live Progress Card -->
    <div class="aliases-toolbar-card" style="margin-bottom:12px;">
      <div class="aliases-toolbar-top">
        <div class="aliases-search-box">
          <span class="material-symbols-outlined search-icon">search</span>
          <input type="text" id="pool-search-input" value="${escapeHtml(poolSearchQuery)}" placeholder="Search proxy name, URL host, or ID..." />
        </div>

        <div class="ui-row">
          ${filtered.length > pageRows.length ? `
            <button type="button" class="secondary-button" id="btn-select-filtered-pools" title="Select all ${filtered.length} pools matching current filters">
              Select All Filtered (${filtered.length})
            </button>
          ` : ''}
          <button type="button" class="secondary-button" id="btn-test-selected-pools" style="display:${selectedPools.size > 0 ? 'inline-flex' : 'none'};">
            <span class="material-symbols-outlined">health_and_safety</span> Test Selected (<span id="selected-pool-test-count">${selectedPools.size}</span>)
          </button>
          <button type="button" class="danger-button" id="btn-delete-selected-pools" style="display:${selectedPools.size > 0 ? 'inline-flex' : 'none'};">
            <span class="material-symbols-outlined" style="font-size:16px;">delete</span> Delete Selected (<span id="selected-pool-count">${selectedPools.size}</span>)
          </button>
          <button type="button" class="secondary-button" id="btn-clear-selected-pools" style="display:${selectedPools.size > 0 ? 'inline-flex' : 'none'};" title="Clear selected pools">
            Clear
          </button>
          <span class="table-badge purple">
            ${filtered.length} / ${allRows.length} pools
          </span>
        </div>
      </div>

      <!-- Type Filter Tabs -->
      <div class="aliases-filter-tabs">
        <span class="ui-mono-muted">Type:</span>
        <button type="button" class="alias-filter-chip ${poolTypeFilter === 'all' ? 'active' : ''}" data-filter-pool-type="all">
          All Types (${allRows.length})
        </button>
        ${['vercel', 'cloudflare', 'deno', 'http'].map((t) => typeCounts[t] > 0 ? `
          <button type="button" class="alias-filter-chip ${poolTypeFilter === t ? 'active' : ''}" data-filter-pool-type="${t}">
            ${t.toUpperCase()} (${typeCounts[t]})
          </button>
        ` : '').join('')}
      </div>

      <!-- Status Filter Tabs -->
      <div class="aliases-filter-tabs">
        <span class="ui-mono-muted">Status:</span>
        <button type="button" class="alias-filter-chip ${poolStatusFilter === 'all' ? 'active' : ''}" data-filter-pool-status="all">
          All (${allRows.length})
        </button>
        <button type="button" class="alias-filter-chip ${poolStatusFilter === 'passed' ? 'active' : ''}" data-filter-pool-status="passed" style="color:var(--emerald);">
          Passed (${statusCounts.passed})
        </button>
        <button type="button" class="alias-filter-chip ${poolStatusFilter === 'error' ? 'active' : ''}" data-filter-pool-status="error" style="color:var(--danger-text); ${statusCounts.error > 0 ? 'border-color:rgba(255,69,58,0.45);' : ''}">
          Errors (${statusCounts.error})
        </button>
        <button type="button" class="alias-filter-chip ${poolStatusFilter === 'active' ? 'active' : ''}" data-filter-pool-status="active">
          Active (${statusCounts.active})
        </button>
        <button type="button" class="alias-filter-chip ${poolStatusFilter === 'disabled' ? 'active' : ''}" data-filter-pool-status="disabled">
          Disabled (${statusCounts.disabled})
        </button>
      </div>

      <!-- Live Health Check Progress Bar (Hidden when idle) -->
      <div id="pool-health-progress-wrap" class="deploy-progress-box builder-section" style="display:none;">
        <div class="deploy-progress-head">
          <span id="pool-health-progress-label" class="ui-text-accent" style="font-weight:600;">Checking Proxy Pool Health...</span>
          <span id="pool-health-progress-stats" class="ui-mono-muted">0 / ${allRows.length}</span>
        </div>
        <div class="deploy-progress-track">
          <div id="pool-health-progress-fill" class="deploy-progress-fill" style="width:0%;"></div>
        </div>
      </div>
    </div>

    ${table}
  `;
}

let latestTopologyMapPayload = null;
let topologyModelFilter = 'all';
let topologyAutoOrbit = false;
let topologyRefreshTimer = null;

function computeTopologyViewData(payload = {}) {
  const events = Array.isArray(payload.events) ? payload.events : [];
  const providers = Array.isArray(payload.providers) ? payload.providers : [];
  const stats = payload.stats || {};
  const sat = payload.satellite || {};

  const models = Array.from(new Set(events.map((e) => String(e.model || '').trim()).filter(Boolean)));
  const filteredEvents = topologyModelFilter !== 'all'
    ? events.filter((e) => String(e.model || '').toLowerCase() === topologyModelFilter.toLowerCase())
    : events;

  const rowsHtml = filteredEvents.length === 0
    ? `<tr><td colspan="4" style="text-align:center; padding:24px; color:var(--muted);">No routed model telemetry recorded yet. Send a request to watch orbital beams ignite.</td></tr>`
    : filteredEvents.slice(0, 25).map((ev) => {
        const eventIdx = events.indexOf(ev);
        const status = topologyStatus(ev);
        const locLabel = topologyGeography(ev).originLabel;
        const ipDisplay = ev.clientIp || 'Not recorded';
        return `
          <tr class="topo3d-route-row ${status.tone === 'error' ? 'is-err' : ''}" data-topo-idx="${eventIdx >= 0 ? eventIdx : 0}" tabindex="0" style="cursor:pointer;">
            <td>
              <div class="topo3d-cell-stack">
                <code class="model-id-code topo3d-model-chip" title="${escapeHtml(ev.model || '--')}">${escapeHtml(ev.model || '--')}</code>
                <small class="topo3d-time-sub">${escapeHtml(formatWIBTime(ev.timestamp))}</small>
              </div>
            </td>
            <td>
              <div class="topo3d-cell-stack">
                <span class="topo3d-ip-main" title="${escapeHtml(ipDisplay)}">${escapeHtml(ipDisplay)}</span>
                <span class="topo3d-loc-pill ${ev.geo?.isPrivate ? 'is-local' : ''}" title="${escapeHtml(locLabel)}">${escapeHtml(locLabel)}</span>
              </div>
            </td>
            <td><span class="topo3d-region-sub">${escapeHtml(topologyGeography(ev).destinationLabel)}</span></td>
            <td style="text-align:right;"><span class="table-badge ${status.tone === 'ok' ? 'active' : 'inactive'}">${escapeHtml(status.label)}</span></td>
          </tr>
        `;
      }).join('');

  return { events, providers, stats, sat, models, filteredEvents, rowsHtml };
}


let topologyExplorerMode = (() => {
  const param = new URLSearchParams(window.location.search).get('view');
  return param === 'geo' ? 'geo' : 'timeline';
})();
let cachedTopologyCombos = [];
let cachedTopologyProviders = { connections: [], providerStats: {}, enabledBuiltInProviders: [] };
let cachedTopologyNodes = [];
let cachedTopologyKeys = [];
let cachedTopologyKeysTotal = 0;
let lastTopologyCatalogFetchAt = 0;
let topologyTimelineFilter = 'all';
let topologySelectedKey = '';
let topologyRouteStatusFilter = 'all';

function topologyEventKey(ev) {
  return ev?.id ? String(ev.id) : [ev?.timestamp, ev?.model, ev?.provider, ev?.clientIp,
    ev?.status, ev?.promptTokens, ev?.completionTokens, ev?.durationMs].join('|');
}
function topologyStatus(ev) {
  const raw = String(ev?.status ?? '').trim();
  const code = /^\d{3}$/.test(raw) ? Number(raw) : null;
  if (code !== null) return { label: raw, tone: code >= 400 ? 'error' : code >= 200 && code < 300 ? 'ok' : 'unknown' };
  if (/^(ok|success)$/i.test(raw)) return { label: 'Success', tone: 'ok' };
  if (/^(error|failed|timeout|aborted)$/i.test(raw)) return { label: raw, tone: 'error' };
  return { label: raw || 'Unknown', tone: 'unknown' };
}
function topologyCoordinates(loc) {
  if (loc?.lat == null || loc?.lon == null || loc.lat === '' || loc.lon === '') return null;
  const lat = Number(loc.lat), lon = Number(loc.lon);
  return Number.isFinite(lat) && Math.abs(lat) <= 90 && Number.isFinite(lon) && Math.abs(lon) <= 180 ? { lat, lon } : null;
}
function topologyGeography(ev) {
  const local = Boolean(ev?.geo?.isPrivate);
  const origin = !local && ev?.geo?.resolved === true ? topologyCoordinates(ev.geo) : null;
  const region = String(ev?.providerGeo?.region || '').trim();
  const placeholder = !region || /^(global relay|custom endpoint|local edge|us east \(cloud edge\))$/i.test(region);
  const destination = placeholder ? null : topologyCoordinates(ev.providerGeo);
  const place = [ev?.geo?.city, ev?.geo?.countryCode].filter(Boolean).join(', ');
  return {
    origin, destination,
    originLabel: local ? (ev?.clientIp ? 'Local / private' : 'Local / not recorded') : origin ? (place ? place + ' · GeoIP estimate' : 'GeoIP estimate') : 'Location unknown',
    destinationLabel: destination ? region + ' · Estimate' : 'Region unknown',
  };
}
let topologyActivityTimer;
let topologyRefreshGeneration = 0;
function showTopologyRequestEffect(ev, replay = false) {
  if (!ev || topologyExplorerMode !== 'geo') return false;
  if (!replay && (topologyModelFilter !== 'all' && String(ev.model || '').toLowerCase() !== topologyModelFilter.toLowerCase())) return false;
  const panel = document.querySelector('#route-explorer-geo-panel:not([hidden])');
  const activity = panel?.querySelector('#topo3d-request-effect');
  if (!activity) return false;
  const geography = topologyGeography(ev);
  const status = topologyStatus(ev);
  const animated = window.zyTopologyMap?.showEstimatedRequestPulse?.(geography, status.tone) ?? false;
  const label = replay ? 'Selected request' : 'New request';
  const hasRoute = Boolean(geography.origin && geography.destination);
  activity.textContent = `${label} · ${status.label} · ${animated ? 'Estimated route' : hasRoute ? 'No route animation' : 'Location incomplete'}`;
  activity.dataset.tone = status.tone;
  activity.hidden = false;
  clearTimeout(topologyActivityTimer);
  topologyActivityTimer = setTimeout(() => { activity.hidden = true; activity.textContent = ''; }, 5200);
  return animated;
}

function lookupTopologyStreamEvent(payload, requestEvent) {
  const events = Array.isArray(payload?.events) ? payload.events : [];
  if (requestEvent.id) {
    const exact = events.find((x) => x.id != null && String(x.id) === String(requestEvent.id));
    if (exact) return exact;
  }
  const timestamp = Date.parse(requestEvent.timestamp);
  return Number.isFinite(timestamp) ? events.find((x) => x.provider === requestEvent.provider &&
    x.model === requestEvent.model && Date.parse(x.timestamp) === timestamp) : null;
}

function topologyFilteredRoutes(payload = latestTopologyMapPayload) {
  const events = Array.isArray(payload?.events) ? payload.events : [];
  return events.map((ev) => ({ ev, key: topologyEventKey(ev) })).filter(({ ev }) =>
    (topologyModelFilter === 'all' || String(ev.model || '').toLowerCase() === topologyModelFilter.toLowerCase()) &&
    (topologyRouteStatusFilter === 'all' || topologyStatus(ev).tone === topologyRouteStatusFilter));
}
function topologySelectedRoute(payload = latestTopologyMapPayload) {
  const rows = topologyFilteredRoutes(payload);
  let selected = rows.find(({ key }) => key === topologySelectedKey);
  if (!selected) selected = rows[0] || null;
  topologySelectedKey = selected?.key || '';
  return selected?.ev || null;
}
function topologyLatency(ev) {
  const n = Number(ev?.durationMs);
  return n > 0 && Number.isFinite(n) ? (n < 1000 ? n.toLocaleString() + ' ms' : (n / 1000).toFixed(2) + ' s') : String(ev?.latency || '').trim() || 'Not recorded';
}
function topologyBadge(ev) {
  const { tone, label } = topologyStatus(ev);
  return `<span class="route-explorer-badge is-${tone}">${escapeHtml(label)}</span>`;
}
function routeExplorerDetail(ev) {
  if (!ev) return `<div class="route-explorer-empty"><span class="material-symbols-outlined" aria-hidden="true">alt_route</span><h3>No request selected</h3><p>Send a request through Zyrouter, or adjust your filters.</p></div>`;
  const geo = topologyGeography(ev);
  const client = [ev.clientIdentity || ev.clientIp || 'Client not recorded', ev.clientUser].filter(Boolean).join(' · ');
  const clientSub = [ev.clientIp, ev.clientSource, geo.originLabel].filter(Boolean).join(' · ');
  const upstream = ev.provider || ev.providerRaw || 'Provider not recorded';
  const time = ev.timestamp ? formatWIBTime(ev.timestamp) : 'Time not recorded';
  const count = (n) => n != null && Number.isFinite(Number(n)) ? Number(n).toLocaleString() : '—';
  return `<div class="route-explorer-detail-head"><div><span class="kicker">Request detail</span><h3>${escapeHtml(ev.model || 'Model not recorded')}</h3><p>${escapeHtml(time)}${ev.id ? ' · ' + escapeHtml(ev.id) : ''}</p></div>${topologyBadge(ev)}</div>
    <div class="route-explorer-metrics">
      <div><span>Latency</span><strong>${escapeHtml(topologyLatency(ev))}</strong></div>
      <div><span>Input tokens</span><strong>${count(ev.promptTokens)}</strong></div>
      <div><span>Output tokens</span><strong>${count(ev.completionTokens)}</strong></div>
    </div>
    <ol class="route-explorer-chain" aria-label="Recorded routing path">
      <li><span class="material-symbols-outlined" aria-hidden="true">devices</span><div><span>Client</span><strong>${escapeHtml(client)}</strong><small>${escapeHtml(clientSub || geo.originLabel)}</small></div></li>
      <li><span class="material-symbols-outlined" aria-hidden="true">hub</span><div><span>Gateway</span><strong>Zyrouter</strong><small>Request handled by this instance</small></div></li>
      <li><span class="material-symbols-outlined" aria-hidden="true">cloud</span><div><span>Upstream</span><strong>${escapeHtml(upstream)}</strong><small>${escapeHtml(geo.destinationLabel)}</small></div></li>
    </ol>
    <p class="route-explorer-note">Recorded request only. This view does not infer fallback attempts or network hops.</p>`;
}
function syncRouteExplorer(payload = latestTopologyMapPayload) {
  const entryList = document.querySelector('#route-explorer-list');
  const detail = document.querySelector('#route-explorer-detail');
  const count = document.querySelector('#route-explorer-count');
  const geoDetail = document.querySelector('#route-explorer-geo-detail');
  if (!entryList || !detail) return;
  const chosen = topologySelectedRoute(payload);
  const rows = topologyFilteredRoutes(payload);
  const focusKey = entryList.contains(document.activeElement) ? document.activeElement.dataset?.routeKey : null;
  const models = [...new Set((Array.isArray(payload?.events) ? payload.events : []).map((e) => String(e.model || '')).filter(Boolean))];
  const select = document.querySelector('#route-explorer-model');
  if (select) {
    const markup = '<option value="all">All models</option>' + models.map((m) => `<option value="${escapeHtml(m)}">${escapeHtml(m)}</option>`).join('');
    if (select.innerHTML !== markup) select.innerHTML = markup;
    select.value = topologyModelFilter;
  }
  if (count) count.textContent = ` ${rows.length} shown`.trim();
  const rowMarkup = rows.length ? rows.map(({ ev, key }) => `<button type="button" class="route-explorer-request" data-route-key="${escapeHtml(key)}" aria-pressed="${key === topologySelectedKey}">
      <span><strong>${escapeHtml(ev.model || 'Model not recorded')}</strong><small>${escapeHtml(ev.provider || 'Provider not recorded')} · ${escapeHtml(ev.timestamp ? formatWIBTime(ev.timestamp) : '—')}</small></span>
      <span class="route-explorer-row-metrics">${topologyBadge(ev)}<small>${escapeHtml(topologyLatency(ev))}</small></span>
    </button>`).join('') : '<div class="route-explorer-list-empty">No requests match these filters.</div>';
  if (entryList._routeMarkup !== rowMarkup) {
    entryList.innerHTML = rowMarkup;
    entryList._routeMarkup = rowMarkup;
    if (focusKey) Array.from(entryList.querySelectorAll('[data-route-key]')).find((o) => o.dataset.routeKey === focusKey)?.focus({preventScroll:true});
  }
  const detailMarkup = routeExplorerDetail(chosen);
  if (detail._routeMarkup !== detailMarkup) {
    detail.innerHTML = detailMarkup;
    detail._routeMarkup = detailMarkup;
  }
  const g = chosen ? topologyGeography(chosen) : null;
  if (geoDetail) {
    geoDetail.textContent = g ? `Selected: ${chosen.model || 'Unknown model'} · ${g.originLabel} → ${g.destinationLabel}` : 'Select a request to see its available locations.';
  }
  if (topologyExplorerMode === 'geo') window.zyTopologyMap?.setSelectedRoute?.(g, false);
}
function mountExplorerGlobe(payload = latestTopologyMapPayload) {
  const canvas = document.querySelector('#topology-map-canvas');
  const overlay = document.querySelector('#topology-map-overlay');
  const statusHudEl = document.querySelector('#topo3d-live-hud');
  if (!canvas) return;
  const onManualInput = () => setTopologyOrbit(false);
  const selected = topologySelectedRoute(payload);
  const route = selected ? topologyGeography(selected) : null;
  if (window.zyTopologyMap) {
    window.__pendingTopologyMount = null;
    window.zyTopologyMap.mount(canvas, overlay, payload, topologyModelFilter, { statusHudEl, onManualInput });
    window.zyTopologyMap.setAutoOrbit(topologyAutoOrbit);
    window.zyTopologyMap.setSelectedRoute(route, true);
  } else {
    window.__pendingTopologyMount = { canvas, overlay, payload, filterModel: topologyModelFilter,
      statusHudEl, onManualInput, autoOrbit: topologyAutoOrbit, route };
  }
}
function setTopologyOrbit(enabled) {
  topologyAutoOrbit = Boolean(enabled);
  window.zyTopologyMap?.setAutoOrbit(topologyAutoOrbit);
  const btn = document.querySelector('#btn-topo3d-orbit');
  if (!btn) return;
  btn.classList.toggle('active', topologyAutoOrbit);
  btn.setAttribute('aria-pressed', String(topologyAutoOrbit));
  const label = btn.querySelector('span:last-child');
  if (label) label.textContent = topologyAutoOrbit ? 'Orbit on' : 'Orbit off';
}
function routeExplorerStandbyDetail(branch) {
  if (!branch) return routeExplorerDetail(null);
  if (branch.isOverflow && Array.isArray(branch.overflowBranches)) {
    const items = branch.overflowBranches;
    const errCount = items.reduce((s, item) => s + (Number(item.errors) || 0), 0);
    const reqCount = items.reduce((s, item) => s + (Number(item.count) || 0), 0);
    const tone = errCount > 0 ? 'error' : reqCount > 0 ? 'ok' : 'unknown';
    const preview = items.slice(0, 30);
    const moreCount = Math.max(0, items.length - preview.length);
    return `<div class="route-explorer-detail-head">
        <div><span class="kicker">Aggregated routes</span><h3>${escapeHtml(branch.providerLabel || `+${items.length} more routes`)}</h3><p>Showing top ${Number(branch.visibleLimit || 14)} active routes in 3D to keep frame rate smooth</p></div>
        <span class="route-explorer-badge is-${tone}">${errCount > 0 ? `${errCount} err` : `${items.length} hidden`}</span>
      </div>
      <div class="route-explorer-metrics">
        <div><span>Rolled-up routes</span><strong>${items.length}</strong></div>
        <div><span>15m requests</span><strong>${reqCount}</strong></div>
        <div><span>15m errors</span><strong>${errCount}</strong></div>
      </div>
      <ol class="route-explorer-chain" aria-label="Rolled-up routes" style="max-height:220px;overflow-y:auto;">
        ${preview.map((item) => {
          const itemStatus = item.errors > 0 ? `${item.errors} err` : (item.count > 0 ? `${item.count} req` : (item.lastStatus || 'Idle'));
          return `<li><span class="material-symbols-outlined" aria-hidden="true">${item.entityType === 'combo' ? 'call_split' : 'cloud'}</span><div><span>${escapeHtml(item.entityType || 'provider')}</span><strong>${escapeHtml(item.providerLabel || item.providerKey || 'Route')}</strong><small>${escapeHtml(itemStatus)}${item.totalAccounts ? ` · ${item.activeAccounts || 0}/${item.totalAccounts} active` : ''}</small></div></li>`;
        }).join('')}
        ${moreCount > 0 ? `<li><span class="material-symbols-outlined" aria-hidden="true">more_horiz</span><div><span>Additional routes</span><strong>+${moreCount} more in catalog</strong><small>Inspect Providers or Combos to search all entries</small></div></li>` : ''}
      </ol>
      <div style="display:flex;justify-content:flex-end;gap:8px;">
        <button type="button" class="secondary-button" data-open-standby-provider="providers">Open Providers</button>
      </div>`;
  }
  if (branch.isIngressOverflow) {
    const total = Number(branch.totalKeys || 0);
    const hidden = Number(branch.overflowCount || 0);
    const shown = Math.max(0, total - hidden);
    return `<div class="route-explorer-detail-head">
        <div><span class="kicker">Aggregated ingress keys</span><h3>${escapeHtml(branch.label || `+${hidden} more keys`)}</h3><p>Top ${shown} most active API keys are drawn individually; remaining ${hidden.toLocaleString()} keys converge here</p></div>
        <span class="route-explorer-badge is-ok">${total.toLocaleString()} total</span>
      </div>
      <div class="route-explorer-metrics">
        <div><span>Active keys shown</span><strong>${shown}</strong></div>
        <div><span>Grouped keys</span><strong>${hidden.toLocaleString()}</strong></div>
        <div><span>Overflow requests</span><strong>${Number(branch.count || 0)}</strong></div>
      </div>
      <div style="display:flex;justify-content:flex-end;">
        <button type="button" class="secondary-button" data-open-standby-provider="keys">Open API Keys</button>
      </div>`;
  }
  const label = branch.providerLabel || branch.providerKey || 'Configured provider';
  const isCombo = branch.entityType === 'combo';
  const isAccount = branch.entityType === 'account';
  const accountsText = isCombo
    ? `${branch.comboModels?.length || 0} models`
    : branch.totalAccounts > 0
      ? `${branch.activeAccounts}/${branch.totalAccounts} active`
      : withProviderNames(branch.account || 'Ready');
  const tone = branch.kind === 'pruned' ? 'error' : (branch.activeAccounts > 0 || branch.lastStatus === 'Ready' || branch.lastStatus === 'Active' || isCombo) ? 'ok' : 'unknown';
  const provTarget = isCombo
    ? 'orchestrator'
    : (branch.shortProvider || branch.providerKey)
      ? `provider/${encodeURIComponent(branch.shortProvider || branch.providerKey)}`
      : 'providers';
  const kicker = isCombo ? 'Orchestrated combo' : isAccount ? 'Account pool branch' : 'Configured upstream';
  const btnLabel = isCombo ? 'Inspect combos' : 'Inspect provider';
  return `<div class="route-explorer-detail-head">
      <div><span class="kicker">${kicker}</span><h3>${escapeHtml(label)}</h3><p>${escapeHtml(branch.strategyLabel || 'Configured upstream')} · Ready for live requests</p></div>
      <span class="route-explorer-badge is-${tone}">${escapeHtml(branch.lastStatus || 'Ready')}</span>
    </div>
    <div class="route-explorer-metrics">
      <div><span>${isCombo ? 'Targets' : 'Accounts'}</span><strong>${escapeHtml(accountsText)}</strong></div>
      <div><span>Recorded requests</span><strong>${Number(branch.count || 0)}</strong></div>
      <div><span>${isCombo ? 'Strategy' : 'Endpoint'}</span><strong>${escapeHtml(isCombo ? (branch.strategy || 'fallback') : (branch.model || 'Configured provider'))}</strong></div>
    </div>
    <ol class="route-explorer-chain" aria-label="Configured routing path">
      <li><span class="material-symbols-outlined" aria-hidden="true">hub</span><div><span>Gateway</span><strong>Zyrouter Core → Nexus</strong><small>Static topology synced from real gateway config</small></div></li>
      <li><span class="material-symbols-outlined" aria-hidden="true">cloud</span><div><span>${isCombo ? 'Combo targets' : 'Upstream'}</span><strong>${escapeHtml(isCombo && branch.comboModels?.length ? branch.comboModels.join(' → ') : label)}</strong><small>Live SSE requests will fire photons along this branch</small></div></li>
    </ol>
    <div style="display:flex;justify-content:flex-end;">
      <button type="button" class="secondary-button" data-open-standby-provider="${escapeHtml(provTarget)}">${btnLabel}</button>
    </div>`;
}
function buildTopologyTimelineSources(payload = latestTopologyMapPayload) {
  return {
    events: topologyFilteredRoutes(payload).map(({ ev }) => ev),
    providers: Array.isArray(payload?.providers) ? payload.providers : [],
    connections: Array.isArray(cachedTopologyProviders?.connections) ? cachedTopologyProviders.connections : [],
    providerStats: cachedTopologyProviders?.providerStats || {},
    enabledBuiltInProviders: Array.isArray(cachedTopologyProviders?.enabledBuiltInProviders) ? cachedTopologyProviders.enabledBuiltInProviders : [],
    customNodes: Array.isArray(cachedTopologyNodes) ? cachedTopologyNodes : [],
    combos: Array.isArray(cachedTopologyCombos) ? cachedTopologyCombos : [],
    apiKeys: Array.isArray(cachedTopologyKeys) ? cachedTopologyKeys : [],
    totalApiKeys: cachedTopologyKeysTotal || cachedTopologyKeys.length,
    ingressSummary: payload?.ingressSummary || null,
    providerActivity: payload?.providerActivity || null,
  };
}
async function fetchTopologyCatalogs(force = false) {
  const now = Date.now();
  if (!force && lastTopologyCatalogFetchAt && (now - lastTopologyCatalogFetchAt) < 15000) {
    return false;
  }
  lastTopologyCatalogFetchAt = now;
  const hasServerIngressSummary = Boolean(latestTopologyMapPayload?.ingressSummary?.topKeys);
  const [provRes, nodesRes, combosRes, keysRes] = await Promise.all([
    request('/api/providers?summary=1&limit=60&offset=0').catch(() => null),
    fetchProviderNodes().catch(() => null),
    request('/api/combos').catch(() => null),
    hasServerIngressSummary
      ? Promise.resolve(null)
      : request('/api/keys?page=1&pageSize=12&scope=all').catch(() => null),
  ]);
  if (provRes) {
    cachedTopologyProviders = {
      connections: Array.isArray(provRes.connections) ? provRes.connections : [],
      providerStats: provRes.providerStats || {},
      enabledBuiltInProviders: Array.isArray(provRes.enabledBuiltInProviders) ? provRes.enabledBuiltInProviders : [],
    };
  }
  if (nodesRes) {
    cachedTopologyNodes = Array.isArray(nodesRes.nodes) ? nodesRes.nodes : (Array.isArray(nodesRes) ? nodesRes : []);
  }
  if (combosRes) {
    cachedTopologyCombos = Array.isArray(combosRes.combos) ? combosRes.combos : (Array.isArray(combosRes) ? combosRes : []);
  }
  if (keysRes) {
    cachedTopologyKeys = Array.isArray(keysRes.keys) ? keysRes.keys : (Array.isArray(keysRes) ? keysRes : []);
    cachedTopologyKeysTotal = Number(keysRes.total) || cachedTopologyKeys.length;
  }
  return Boolean(provRes || nodesRes || combosRes || keysRes);
}
function mountExplorerTimeline(payload = latestTopologyMapPayload) {
  const canvas = document.querySelector('#multiverse-timeline-canvas');
  const overlay = document.querySelector('#multiverse-timeline-overlay');
  const hudRateEl = document.querySelector('#mv-live-rate-hud');
  if (!canvas || !window.zyMultiverseTimeline) return;

  const showDetailCard = (branch) => {
    const detail = document.querySelector('#route-explorer-detail');
    if (!detail) return;
    const html = routeExplorerStandbyDetail(branch);
    detail.innerHTML = html;
    detail._routeMarkup = html;
    detail.querySelectorAll('[data-open-standby-provider]').forEach((btn) => {
      btn.onclick = () => {
        const targetView = btn.dataset.openStandbyProvider;
        if (targetView) setView(targetView);
      };
    });
  };

  const selected = topologySelectedRoute(payload);
  window.zyMultiverseTimeline.mount(canvas, overlay, buildTopologyTimelineSources(payload), {
    hudRateEl,
    selectedEvent: selected,
    onSelectIngress: (node) => {
      if (node?.isOverflow) {
        showDetailCard({
          isIngressOverflow: true,
          label: node.label,
          overflowCount: node.overflowCount,
          totalKeys: node.totalKeys,
          count: node.count,
        });
      }
    },
    onSelectBranch: (branch) => {
      if (branch?.isOverflow) {
        showDetailCard(branch);
      } else if (branch?.latestEvent) {
        topologySelectedKey = topologyEventKey(branch.latestEvent);
        syncRouteExplorer();
      } else if (branch) {
        showDetailCard(branch);
      }
    }
  });
  window.zyMultiverseTimeline.setFilter(topologyTimelineFilter);

  fetchTopologyCatalogs(true).then((updated) => {
    if (updated && topologyExplorerMode === 'timeline' && window.location.hash.slice(1) === 'topology') {
      const curPayload = latestTopologyMapPayload || payload;
      window.zyMultiverseTimeline?.update?.(buildTopologyTimelineSources(curPayload), topologySelectedRoute(curPayload));
    }
  }).catch(() => {});
}

function setTopologyExplorerMode(mode, payload = latestTopologyMapPayload) {
  const next = mode === 'geo' ? 'geo' : 'timeline';
  topologyExplorerMode = next;
  const page = document.querySelector('#route-explorer');
  if (!page) return;

  page.querySelectorAll('[data-topology-mode]').forEach((btn) => {
    btn.setAttribute('aria-pressed', String(btn.dataset.topologyMode === next));
  });

  const timelineViewport = page.querySelector('#multiverse-timeline-viewport');
  const geoViewport = page.querySelector('#topo3d-globe-viewport');
  const timelineControls = page.querySelector('#mv-timeline-controls');
  const geoControls = page.querySelector('#topo3d-globe-controls');

  if (timelineViewport) timelineViewport.hidden = next !== 'timeline';
  if (geoViewport) geoViewport.hidden = next !== 'geo';
  if (timelineControls) timelineControls.hidden = next !== 'timeline';
  if (geoControls) geoControls.hidden = next !== 'geo';

  if (next === 'timeline') {
    delete page.dataset.geoMounted;
    window.__pendingTopologyMount = null;
    window.zyTopologyMap?.destroy?.();
    mountExplorerTimeline(payload);
  } else {
    window.zyMultiverseTimeline?.destroy?.();
    if (!page.dataset.geoMounted) {
      page.dataset.geoMounted = 'yes';
      mountExplorerGlobe(payload);
    }
  }
  syncRouteExplorer(payload);
}

function renderTopologyMap(payload = {}) {
  latestTopologyMapPayload = payload;
  const { events, providers, stats, models } = computeTopologyViewData(payload);
  const isTimeline = topologyExplorerMode !== 'geo';
  return `<div class="route-explorer" id="route-explorer">
    <div id="route-explorer-geo-panel" class="route-explorer-panel">
      <div class="topo3d-stats-strip">
        <article class="card topo3d-stat-card">
          <span class="stat-kicker">Recent requests</span>
          <strong class="topo3d-stat-val" id="topo3d-stat-requests">${events.length}</strong>
        </article>
        <article class="card topo3d-stat-card">
          <span class="stat-kicker">Active requests</span>
          <strong class="topo3d-stat-val" id="topo3d-stat-active">${Number(stats.activeCount || 0)}</strong>
          <small id="topo3d-sub-active">${providers.filter((p) => p.active > 0).length}/${providers.length} providers active</small>
        </article>
        <article class="card topo3d-stat-card">
          <span class="stat-kicker">Client IPs</span>
          <strong class="topo3d-stat-val" id="topo3d-stat-ips">${Number(stats.uniqueIPs || 0)}</strong>
          <small id="topo3d-sub-ips">${Number(stats.resolvedIPCount || 0)} public · ${Number(stats.privateIPCount || 0)} local</small>
        </article>
        <article class="card topo3d-stat-card">
          <span class="stat-kicker">Models</span>
          <strong class="topo3d-stat-val" id="topo3d-stat-models">${models.length}</strong>
          <small id="topo3d-sub-models">${events.length} recorded routes</small>
        </article>
      </div>

      <div class="topo-unified-grid">
        <section class="card topo3d-stage-card" aria-label="Interactive routing topology">
          <div class="topo3d-toolbar">
            <div class="topo-lens-tabs" aria-label="Topology visualization lens">
              <button type="button" class="topo-lens-btn" data-topology-mode="timeline" aria-pressed="${isTimeline}">
                <span class="material-symbols-outlined" aria-hidden="true">hub</span>
                <span>Sacred Timeline</span>
              </button>
              <button type="button" class="topo-lens-btn" data-topology-mode="geo" aria-pressed="${!isTimeline}">
                <span class="material-symbols-outlined" aria-hidden="true">public</span>
                <span>3D Globe</span>
              </button>
            </div>

            <div class="topo3d-controls">
              <select id="route-explorer-model" aria-label="Filter routes by model">
                <option value="all">All models (${models.length})</option>
                ${models.map((m) => `<option value="${escapeHtml(m)}" ${topologyModelFilter === m ? 'selected' : ''}>${escapeHtml(m)}</option>`).join('')}
              </select>
              <select id="route-explorer-status" aria-label="Filter routes by status">
                <option value="all">All statuses</option>
                <option value="ok">Successful</option>
                <option value="error">Errors</option>
                <option value="unknown">Other</option>
              </select>
            </div>

            <div class="topo3d-controls" id="mv-timeline-controls" ${isTimeline ? '' : 'hidden'}>
              <button type="button" class="secondary-button ${topologyTimelineFilter === 'all' ? 'active' : ''}" data-mv-filter="all">All</button>
              <button type="button" class="secondary-button ${topologyTimelineFilter === 'failover' ? 'active' : ''}" data-mv-filter="failover">Splits</button>
              <button type="button" class="secondary-button ${topologyTimelineFilter === 'pruned' ? 'active' : ''}" data-mv-filter="pruned">Pruned</button>
              <button type="button" class="secondary-button" id="btn-mv-burst">
                <span class="material-symbols-outlined">bolt</span>
                <span>Pulse</span>
              </button>
              <button type="button" class="secondary-button" id="btn-mv-reset">
                <span class="material-symbols-outlined">center_focus_strong</span>
                <span>Reset</span>
              </button>
            </div>

            <div class="topo3d-controls" id="topo3d-globe-controls" ${isTimeline ? 'hidden' : ''}>
              <button type="button" class="secondary-button ${topologyAutoOrbit ? 'active' : ''}" id="btn-topo3d-orbit" aria-pressed="${topologyAutoOrbit}">
                <span class="material-symbols-outlined">360</span>
                <span>${topologyAutoOrbit ? 'Orbit on' : 'Orbit off'}</span>
              </button>
              <button type="button" class="secondary-button" id="btn-topo3d-replay">
                <span class="material-symbols-outlined">bolt</span>
                <span>Replay</span>
              </button>
              <button type="button" class="secondary-button" id="btn-topo3d-reset">
                <span class="material-symbols-outlined">center_focus_strong</span>
                <span>Reset</span>
              </button>
            </div>
          </div>

          <div class="mv-stage-viewport" id="multiverse-timeline-viewport" ${isTimeline ? '' : 'hidden'}>
            <canvas id="multiverse-timeline-canvas" aria-label="Sacred Timeline 3D multiverse routing topology"></canvas>
            <div class="mv-hud-top">
              <span class="mv-hud-pill"><span class="mv-tag-dot" style="background:#5eead4"></span> Sacred Timeline 3D · Dynamic Live</span>
              <span class="mv-hud-pill" id="mv-live-rate-hud">${events.length} routes</span>
            </div>
            <div id="multiverse-timeline-overlay" class="mv-stage-overlay"></div>
            <div class="mv-space-hud" aria-hidden="true">Drag to orbit · Shift+drag to pan · Scroll to zoom · Click branch to focus</div>
          </div>

          <div class="topo3d-viewport" id="topo3d-globe-viewport" ${isTimeline ? 'hidden' : ''}>
            <canvas id="topology-map-canvas" aria-label="Approximate locations of routed requests"></canvas>
            <div id="topology-map-overlay" class="topo3d-overlay" aria-hidden="true"></div>
            <div id="topo3d-live-hud" class="topo3d-live-hud"></div>
            <div id="topo3d-request-effect" class="topo3d-request-effect" role="status" hidden></div>
            <div class="topo3d-space-hud" aria-hidden="true">Drag to rotate · Scroll to zoom · Provider regions approximate</div>
          </div>
        </section>

        <div class="topo-inspector-col">
          <section class="card route-explorer-feed" aria-label="Recent requests">
            <header>
              <h2>Recent requests</h2>
              <small id="route-explorer-count"></small>
            </header>
            <div id="route-explorer-list" class="route-explorer-list"></div>
          </section>
          <section class="card route-explorer-detail" id="route-explorer-detail" aria-label="Selected request trace"></section>
        </div>
      </div>
    </div>
  </div>`;
}


function syncTopologyMapInPlace(payload = {}) {
  latestTopologyMapPayload = payload;
  const { events, providers, stats, models } = computeTopologyViewData(payload);

  const setTxt = (sel, val) => {
    const el = document.querySelector(sel);
    if (el) el.textContent = val;
  };
  setTxt('#topo3d-stat-requests', String(events.length));
  setTxt('#topo3d-stat-active', String(Number(stats.activeCount || 0)));
  setTxt('#topo3d-sub-active', `${providers.filter((p) => p.active > 0).length}/${providers.length} providers active`);
  setTxt('#topo3d-stat-ips', String(Number(stats.uniqueIPs || 0)));
  setTxt('#topo3d-sub-ips', `${Number(stats.resolvedIPCount || 0)} public · ${Number(stats.privateIPCount || 0)} local origin`);
  setTxt('#topo3d-stat-models', String(models.length));
  setTxt('#topo3d-sub-models', `${events.length} recent requests`);

  window.zyTopologyMap?.update?.(payload, topologyModelFilter);
  window.zyMultiverseTimeline?.update?.(
    buildTopologyTimelineSources(payload),
    topologySelectedRoute(payload)
  );
  syncRouteExplorer(payload);
}

async function refreshTopologyMapInPlace() {
  const [fresh] = await Promise.all([
    request('/api/topology/map').catch(() => null),
    fetchTopologyCatalogs(false).catch(() => false),
  ]);
  if (fresh && window.location.hash.slice(1) === 'topology' && document.querySelector('#route-explorer')) {
    syncTopologyMapInPlace(fresh);
  }
  return fresh;
}

function bindTopologyMap(payload = {}) {
  document.querySelectorAll('#route-explorer [data-topology-mode]').forEach((button) => {
    button.onclick = () => setTopologyExplorerMode(button.dataset.topologyMode);
  });
  document.querySelectorAll('#route-explorer [data-mv-filter]').forEach((button) => {
    button.onclick = () => {
      topologyTimelineFilter = button.dataset.mvFilter || 'all';
      document.querySelectorAll('#route-explorer [data-mv-filter]').forEach((b) => {
        b.classList.toggle('active', b.dataset.mvFilter === topologyTimelineFilter);
      });
      window.zyMultiverseTimeline?.setFilter?.(topologyTimelineFilter);
    };
  });
  const burstBtn = document.querySelector('#btn-mv-burst');
  if (burstBtn) burstBtn.onclick = () => window.zyMultiverseTimeline?.burstTraffic?.();
  const mvResetBtn = document.querySelector('#btn-mv-reset');
  if (mvResetBtn) mvResetBtn.onclick = () => window.zyMultiverseTimeline?.resetCamera?.();

  const list = document.querySelector('#route-explorer-list');
  if (list) list.onclick = (e) => {
    const button = e.target.closest('[data-route-key]');
    if (!button) return;
    topologySelectedKey = button.dataset.routeKey;
    setTopologyOrbit(false);
    syncRouteExplorer();
    const chosen = topologySelectedRoute();
    if (chosen) {
      if (topologyExplorerMode === 'timeline') {
        window.zyMultiverseTimeline?.selectByEvent?.(chosen);
        window.zyMultiverseTimeline?.pulseRequest?.(chosen);
      } else {
        window.zyTopologyMap?.setSelectedRoute?.(topologyGeography(chosen), true);
        showTopologyRequestEffect(chosen, true);
      }
    }
  };
  for (const filter of document.querySelectorAll('#route-explorer-model, #topo3d-model-filter')) {
    filter.onchange = () => {
      topologyModelFilter = filter.value || 'all';
      syncTopologyMapInPlace(latestTopologyMapPayload || payload);
    };
  }
  const status = document.querySelector('#route-explorer-status');
  if (status) {
    status.value = topologyRouteStatusFilter;
    status.onchange = () => {
      topologyRouteStatusFilter = status.value;
      syncRouteExplorer();
      const curPayload = latestTopologyMapPayload || payload;
      window.zyMultiverseTimeline?.update?.(
        buildTopologyTimelineSources(curPayload),
        topologySelectedRoute(curPayload)
      );
    };
  }
  const orbit = document.querySelector('#btn-topo3d-orbit');
  if (orbit) orbit.onclick = () => setTopologyOrbit(!topologyAutoOrbit);
  const reset = document.querySelector('#btn-topo3d-reset');
  if (reset) reset.onclick = () => window.zyTopologyMap?.resetCamera();
  const focus = document.querySelector('#btn-topo3d-replay');
  if (focus) focus.onclick = () => {
    setTopologyOrbit(false);
    const selected = topologySelectedRoute();
    if (selected) {
      window.zyTopologyMap?.setSelectedRoute?.(topologyGeography(selected), true);
      showTopologyRequestEffect(selected, true);
    }
  };
  setTopologyExplorerMode(topologyExplorerMode, payload);
}

// ─────────────────────────────────────────────────────────────
// 6. ROUTER & VIEW RENDERER
// ─────────────────────────────────────────────────────────────
let activeRenderSeq = 0;

function captureScrollAnchor(anchorEl) {
  const scrollY = window.scrollY;
  const bar = anchorEl?.closest?.('.aliases-pagination-bar, .authlogs-pagination-bar') || anchorEl || null;
  const oldTop = bar ? bar.getBoundingClientRect().top : null;
  const active = document.activeElement;
  const focusedId = active?.id ? active.id : '';
  const focusedBarBtnIdx = (!focusedId && bar && active && bar.contains(active))
    ? Array.from(bar.querySelectorAll('button')).indexOf(active)
    : -1;
  return (newAnchorSelector) => {
    const newBar = newAnchorSelector ? document.querySelector(newAnchorSelector) : null;
    if (oldTop != null && newBar) {
      const delta = newBar.getBoundingClientRect().top - oldTop;
      if (Math.abs(delta) > 0.5) window.scrollBy({ top: delta, behavior: 'instant' });
    } else {
      window.scrollTo({ top: scrollY, behavior: 'instant' });
    }
    const targetBtn = focusedId
      ? document.getElementById(focusedId)
      : (focusedBarBtnIdx >= 0 && newBar ? newBar.querySelectorAll('button')[focusedBarBtnIdx] : null);
    if (targetBtn && !targetBtn.disabled) targetBtn.focus({ preventScroll: true });
  };
}

// Every page that reads the custom providers goes through here, so their names
// stay current after one is added or renamed.
async function fetchProviderNodes() {
  const payload = await request('/api/provider-nodes');
  cachedProviderNodes = payload.nodes || [];
  return payload;
}
let providerNodesLoaded = null;
function loadProviderNodes() {
  providerNodesLoaded ||= fetchProviderNodes().catch(() => { providerNodesLoaded = null; });
  return providerNodesLoaded;
}
// The Routing badge counts providers that have accounts, plus custom providers.
// A failed request carries no stats and leaves the last known count in place.
function updateProvidersBadge(payload) {
  const badge = document.querySelector('#nav-badge-providers');
  if (!badge || !payload?.providerStats) return;
  const ids = new Set([...Object.keys(payload.providerStats), ...(payload.nodes || []).map((node) => String(node.id || ''))]
    .map((id) => id.trim().toLowerCase()).filter(Boolean));
  if (KNOWN_PROVIDER_CATALOG.some((provider) => provider.id === 'opencode' && provider.authType === 'free')) ids.add('opencode');
  badge.textContent = ids.size;
  badge.title = `${ids.size} provider${ids.size === 1 ? '' : 's'} set up`;
  badge.hidden = false;
}

// Overview and Providers fill the badge from their own data; other pages need this.
async function loadProvidersBadge() {
  if (document.querySelector('#nav-badge-providers')?.hidden === false) return;
  updateProvidersBadge(await request('/api/providers?summary=1&includeConnections=0').catch(() => null));
}
window.zyProviderName = (provId) => providerName(provId);

async function renderView(name, options = {}) {
  if (name === 'overview') {
    loadProviderNodes();
    return;
  }
  if (name !== 'providers') loadProvidersBadge();
  await loadProviderNodes();
  if (name.startsWith('provider/')) {
    const provId = name.split('/')[1];
    await renderProviderDetail(provId, options);
    return;
  }

  const renderSeq = ++activeRenderSeq;
  let restoreScroll = null;
  if (options.keepContent) {
    restoreScroll = captureScrollAnchor(options.anchorEl || (options.anchorSelector ? document.querySelector(options.anchorSelector) : null));
    content.querySelector('.paginated-surface, .usage-recent-card')?.classList.add('is-loading');
  } else {
    content.innerHTML = name === 'usage'
      ? renderUsageSkeleton()
      : '<div class="card generic-empty"><span class="loading-line"></span><p>Reading backend state...</p></div>';
  }
  try {
    let payload;
    payload = await ({
        providers: async () => {
          const [connsRes, nodesRes] = await Promise.all([
            request(`/api/providers?summary=1&limit=${providerPageSize}&offset=${(providerCurrentPage - 1) * providerPageSize}`).catch(() => ({ connections: [] })),
            fetchProviderNodes().catch(() => ({ nodes: [] }))
          ]);
          updateProvidersBadge(connsRes);
          return {
            connections: connsRes.connections || [],
            nodes: nodesRes.nodes || [],
            providerStats: connsRes.providerStats || {},
            page: connsRes.page || providerCurrentPage,
            pageSize: connsRes.pageSize || providerPageSize,
            total: connsRes.total || 0,
            totalPages: connsRes.totalPages || 1
          };
        },
        orchestrator: async () => {
          const [combos, aliases] = await Promise.all([request('/api/combos'), request('/api/model-aliases').catch(() => ({ aliases: {} }))]);
          return { ...combos, modelAliases: aliases.aliases || {}, modelAliasRecords: aliases.records || [] };
        },
        keys: () => request(getKeysRequestPath()),
        'account-types': async () => {
          const [typesRes, aliasesRes] = await Promise.all([
            request('/api/admin/account-types').catch(() => ({ accountTypes: [] })),
            request('/api/model-aliases').catch(() => ({ aliases: {} }))
          ]);
          return {
            accountTypes: typesRes.accountTypes || [],
            modelAliases: Object.keys(aliasesRes.aliases || (aliasesRes.records ? aliasesRes.records.reduce((acc, r) => { if (r.alias) acc[r.alias] = true; return acc; }, {}) : {}))
          };
        },
        bansos: () => request('/api/admin/bansos'),
        topology: () => request('/api/topology/map'),
        usage: async () => {
          usageRecentPage = 1;
          usageHistoryCursor = '';
          usageHistoryStack = [];
          const [stats, history] = await Promise.all([
            request('/api/usage/stats?days=all&includeRecent=0&strict=1'),
            request(`/api/usage/history?limit=${usageRecentPageSize}`).catch(() => ({ items: [], hasMore: false, nextCursor: '' }))
          ]);
          usageHistoryNextCursor = history.nextCursor || '';
          return { ...stats, recentRequests: history.items || [], usageHistory: history };
        },
        labs: async () => {
          const [models, aliases] = await Promise.all([
            fetchAIModels(),
            request('/api/model-aliases').catch(() => ({ records: [], aliases: {} }))
          ]);
          return { models: models.data || [], aliases: aliases.records || [] };
        },
        logs: () => request('/api/usage/history?limit=50').then((h) => ({ recentRequests: Array.isArray(h?.items) ? h.items : [] })).catch(() => request('/translator/console-logs')).catch(() => ({ recentRequests: [] })),
        authlogs: async () => {
          const [logs, securitySummary] = await Promise.all([
            request(`/api/auth-logs?limit=${authLogsPageSize}&cursor=${encodeURIComponent(authLogCursor)}`),
            request('/api/admin/security/summary').catch(() => ({}))
          ]);
          authLogNextCursor = logs.nextCursor || '';
          return { ...logs, securitySummary };
        },
        pools: () => request('/api/proxy-pools'),
        aliases: async () => {
          let [aliasRes, nodesRes] = await Promise.all([
            request(`/api/model-aliases?${new URLSearchParams({ page: aliasCurrentPage, pageSize: aliasPageSize, q: aliasSearchQuery, provider: aliasProviderFilter })}`),
            fetchProviderNodes().catch(() => ({ nodes: [] }))
          ]);
          if (aliasRes.page > 1 && (!aliasRes.records || aliasRes.records.length === 0) && Number(aliasRes.total || 0) > 0) {
            aliasCurrentPage = Math.max(1, Number(aliasRes.totalPages) || 1);
            aliasRes = await request(`/api/model-aliases?${new URLSearchParams({ page: aliasCurrentPage, pageSize: aliasPageSize, q: aliasSearchQuery, provider: aliasProviderFilter })}`);
          }
          cachedProviderNodes = nodesRes.nodes || [];
          return { ...aliasRes, nodes: nodesRes.nodes || [] };
        },
        settings: () => request('/api/settings')
      }[name] || (() => Promise.resolve(null)))();
    if (renderSeq !== activeRenderSeq) return;
    content.innerHTML = name === 'providers' ? renderProviders(payload) : name === 'orchestrator' ? renderCombos(payload) : name === 'keys' ? renderKeys(payload) : name === 'account-types' ? renderAccountTypes(payload) : name === 'bansos' ? renderBansos(payload) : name === 'topology' ? renderTopologyMap(payload) : name === 'labs' ? renderModelLabs(payload) : name === 'usage' ? renderUsage(payload) : name === 'logs' ? renderLogs(payload) : name === 'authlogs' ? renderAuthLogs(payload) : name === 'pools' ? renderPools(payload) : name === 'aliases' ? renderAliases(payload) : renderSettings(payload);
    
    if (name === 'settings') { bindSettings(); bindMcpCard(); }
    if (name === 'pools') bindDeployButtons();
    if (name === 'usage') bindUsageFilters();
    if (name === 'labs') bindModelLabs(payload);
    if (name === 'topology') bindTopologyMap(payload);
    bindCreateForm(name);
    bindDeleteButtons(name);
    if (name === 'providers') {
      bindProviderGroupActions();
    }
    if (name === 'orchestrator') {
      bindComboEditors();
    }
    if (name === 'keys') {
      bindKeyManagementFilters();
      bindKeyPolicyEditors(payload);
    }
    if (name === 'account-types') {
      bindAccountTypeActions(payload);
    }
    if (name === 'bansos') bindBansos(payload);
    if (name === 'logs') bindLogStream();
    if (name === 'authlogs') bindAuthLogs();
    if (name === 'aliases') bindAliasDeckActions();
    if (restoreScroll) restoreScroll(options.anchorSelector);
  } catch (error) {
    if (renderSeq !== activeRenderSeq) return;
    const isAuthErr = error.status === 401 ||
      (error.message && (error.message.includes('401') || error.message.toLowerCase().includes('unauthorized') || error.message.toLowerCase().includes('token') || error.message.toLowerCase().includes('expired'))) ||
      !hasDashboardAccess();
    if (isAuthErr) {
      renderFullLoginGate();
    } else {
      const displayMsg = error.message || (typeof error === 'object' ? JSON.stringify(error) : String(error));
      content.innerHTML = emptySurface(`Backend error: ${escapeHtml(displayMsg)}`);
    }
  }
}

function bindUsageFilters(activeDays = 'all', activeProv = '', activeModel = '', activeSince = '') {
  const form = document.querySelector('#usage-filters');
  if (!form) return;
  const days = form.elements.namedItem('days');
  const providerInput = form.elements.namedItem('provider');
  const modelInput = form.elements.namedItem('model');
  const status = form.querySelector('#usage-filter-status');
  days.value = activeDays;
  providerInput.value = activeProv;
  modelInput.value = activeModel;

  let timer;
  let sequence = 0;
  let loading = false;
  const isCurrent = (id) => form.isConnected && location.hash === '#usage' && id === sequence;
  const setStatus = (text) => { if (status) status.textContent = text; };
  const setLoading = (on) => document.querySelector('.usage-recent-card')?.classList.toggle('is-loading', on);
  const renderResults = (payload, windowDays, provider, model, since) => {
    const scrollY = window.scrollY;
    const template = document.createElement('template');
    template.innerHTML = renderUsage(payload);
    template.content.querySelector('#usage-filters').remove();
    while (form.nextSibling) form.nextSibling.remove();
    form.after(template.content);
    bindUsageFilters(windowDays, provider, model, since);
    window.scrollTo({ top: scrollY, behavior: 'instant' });
  };
  const renderPageInPlace = (payload, focusedId = '') => {
    const curCard = document.querySelector('.usage-recent-card');
    const oldBar = curCard?.querySelector('.aliases-pagination-bar');
    const oldBarTop = oldBar ? oldBar.getBoundingClientRect().top : null;
    const scrollY = window.scrollY;
    const template = document.createElement('template');
    template.innerHTML = renderUsage(payload);
    const newCard = template.content.querySelector('.usage-recent-card');
    if (!curCard || !newCard) {
      renderResults(payload, activeDays, activeProv, activeModel, activeSince);
      return;
    }
    const curTbody = curCard.querySelector('#usage-recent-tbody');
    const newTbody = newCard.querySelector('#usage-recent-tbody');
    if (curTbody && newTbody) curTbody.replaceWith(newTbody);
    const curBadge = curCard.querySelector('#usage-recent-count-badge');
    const newBadge = newCard.querySelector('#usage-recent-count-badge');
    if (curBadge && newBadge) curBadge.textContent = newBadge.textContent;
    const newBar = newCard.querySelector('.aliases-pagination-bar');
    if (oldBar && newBar) oldBar.replaceWith(newBar);
    curCard.classList.remove('is-loading');
    bindPagination();
    if (oldBarTop != null && newBar) {
      const delta = newBar.getBoundingClientRect().top - oldBarTop;
      if (Math.abs(delta) > 0.5) window.scrollBy({ top: delta, behavior: 'instant' });
    } else {
      window.scrollTo({ top: scrollY, behavior: 'instant' });
    }
    if (focusedId) {
      const btn = curCard.querySelector(`#${focusedId}`);
      if (btn && !btn.disabled) btn.focus({ preventScroll: true });
    }
  };
  const filterParams = (provider, model, since) => {
    const params = new URLSearchParams();
    if (provider) params.set('provider', provider);
    if (model) params.set('model', model);
    if (since) params.set('since', since);
    return params;
  };
  const loadHistory = (cursor, provider, model, since) => {
    const params = filterParams(provider, model, since);
    params.set('limit', usageRecentPageSize);
    if (cursor) params.set('cursor', cursor);
    return request(`/api/usage/history?${params}`);
  };
  const loadPage = async (direction) => {
    if (loading || timer || !cachedUsagePayload?.usageHistory) return;
    const cursor = direction === 'next' ? usageHistoryNextCursor : usageHistoryStack.at(-1);
    if (cursor == null || (direction === 'next' && !cursor)) return;
    const activeId = document.activeElement?.id;
    const focusedId = (activeId === 'btn-usage-recent-prev' || activeId === 'btn-usage-recent-next') ? activeId : '';
    const id = ++sequence;
    loading = true;
    setStatus('Updating…');
    setLoading(true);
    try {
      const history = await loadHistory(cursor, activeProv, activeModel, activeSince);
      if (!isCurrent(id)) return;
      if (direction === 'next') usageHistoryStack.push(usageHistoryCursor);
      else usageHistoryStack.pop();
      usageHistoryCursor = cursor;
      usageHistoryNextCursor = history.nextCursor || '';
      renderPageInPlace({ ...cachedUsagePayload, recentRequests: history.items || [], usageHistory: history }, focusedId);
      setStatus('');
    } catch {
      if (isCurrent(id)) { setStatus('Could not load requests. Try again.'); setLoading(false); }
    } finally {
      if (isCurrent(id)) loading = false;
    }
  };
  const bindPagination = () => {
    const prev = document.querySelector('#btn-usage-recent-prev');
    const next = document.querySelector('#btn-usage-recent-next');
    if (prev) prev.onclick = () => loadPage('prev');
    if (next) next.onclick = () => loadPage('next');
  };
  bindPagination();

  const apply = async (id) => {
    if (!isCurrent(id)) return;
    const selectedDays = days.value || 'all';
    const provider = providerInput.value.trim();
    const model = modelInput.value.trim();
    const since = selectedDays === 'all' ? '' : new Date(Date.now() - Number(selectedDays) * 86400000).toISOString();
    const statsParams = filterParams(provider, model, since);
    statsParams.set('days', 'all');
    statsParams.set('strict', '1');
    statsParams.set('includeRecent', '0');
    loading = true;
    setStatus('Updating…');
    setLoading(true);
    try {
      const [stats, history] = await Promise.all([
        request(`/api/usage/stats?${statsParams}`),
        loadHistory('', provider, model, since)
      ]);
      if (!isCurrent(id)) return;
      usageRecentPage = 1;
      usageHistoryCursor = '';
      usageHistoryStack = [];
      usageHistoryNextCursor = history.nextCursor || '';
      renderResults({ ...stats, recentRequests: history.items || [], usageHistory: history },
        selectedDays, provider, model, since);
      setStatus('');
    } catch {
      if (isCurrent(id)) { setStatus('Could not update. Showing previous results.'); setLoading(false); }
    } finally {
      if (isCurrent(id)) loading = false;
    }
  };
  const schedule = (debounce = false) => {
    clearTimeout(timer);
    timer = undefined;
    const id = ++sequence;
    loading = false;
    if (debounce) {
      timer = setTimeout(() => {
        timer = undefined;
        apply(id);
      }, 300);
    } else apply(id);
  };
  days.onchange = () => schedule();
  providerInput.oninput = modelInput.oninput = () => schedule(true);
  form.onsubmit = (event) => {
    event.preventDefault();
    schedule();
  };
}

function bindDeleteButtons(name) {
  content.querySelectorAll('[data-delete]').forEach((button) => {
    button.onclick = async () => {
      const confirmed = await showConfirmModal({
        title: `Delete ${name}`,
        kicker: 'Delete record',
        message: `Are you sure you want to delete this ${name} item from SQLite? This action cannot be undone.`,
        confirmText: 'Delete',
        danger: true
      });
      if (!confirmed) return;
      const endpoint = name === 'providers' ? '/api/providers/' : name === 'orchestrator' ? '/api/combos/' : name === 'keys' ? '/api/keys/' : name === 'aliases' ? '/api/model-aliases/' : '/api/proxy-pools/';
      const origText = button.innerHTML;
      button.disabled = true;
      button.innerHTML = '<span class="spinner-icon"></span>';
      try {
        const response = await fetch(`${apiBase}${endpoint}${encodeURIComponent(button.dataset.id)}`, {
          method: 'DELETE',
          headers: getHeaders()
        });
        if (!response.ok) throw new Error(`${response.status} ${response.statusText}`);
        showToast(`${sentenceCase(name)} item deleted`, 'info');
        if (name === 'pools' && cachedPoolsPayload && Array.isArray(cachedPoolsPayload.proxyPools)) {
          selectedPools.delete(String(button.dataset.id));
          cachedPoolsPayload.proxyPools = cachedPoolsPayload.proxyPools.filter(p => String(p.id) !== String(button.dataset.id));
          content.innerHTML = renderPools();
          bindDeployButtons();
        } else {
          await renderView(name);
        }
      } catch (error) {
        button.disabled = false;
        button.innerHTML = origText;
        showToast(`Delete failed: ${error.message}`, 'error');
      }
    };
  });
}

function parseRestrictionsObject(raw) {
  if (!raw) return { allowedModels: [], allowedPrefixes: [], allowedProviders: [], blockedModels: [], rateLimit: { requestsPerMinute: 0, tokensPerDay: 0 }, expiresAt: '' };
  try {
    const obj = typeof raw === 'string' ? JSON.parse(raw) : raw;
    return {
      allowedModels: Array.isArray(obj.allowedModels) ? obj.allowedModels : [],
      allowedPrefixes: Array.isArray(obj.allowedPrefixes) ? obj.allowedPrefixes : [],
      allowedProviders: Array.isArray(obj.allowedProviders) ? obj.allowedProviders : [],
      blockedModels: Array.isArray(obj.blockedModels) ? obj.blockedModels : [],
      rateLimit: obj.rateLimit || { requestsPerMinute: 0, tokensPerDay: 0 },
      expiresAt: obj.expiresAt || ''
    };
  } catch {
    return { allowedModels: [], allowedPrefixes: [], allowedProviders: [], blockedModels: [], rateLimit: { requestsPerMinute: 0, tokensPerDay: 0 }, expiresAt: '' };
  }
}

function getActiveProviderModels(allConnections = [], allBackendModels = [], providerNodes = [], customModels = []) {
  const activeConns = (allConnections || []).filter(isItemActive);
  const activeProviderMap = new Map();
  const allActiveModels = [];
  const suggestedPrefixes = new Set();
  const nodeMap = new Map((providerNodes || []).map((node) => [String(node.id || '').toLowerCase(), node]));

  const ensureProviderGroup = (provId) => {
    if (!provId) return null;
    const cat = KNOWN_PROVIDER_CATALOG.find((p) => p.id === provId || (p.alias && p.alias === provId));
    const canonicalId = cat?.id || provId;
    if (activeProviderMap.has(canonicalId)) return activeProviderMap.get(canonicalId);
    const node = nodeMap.get(canonicalId) || nodeMap.get(provId);
    // Public/no-auth providers have no providerConnections row, but they are
    // still active routing targets and must appear in policy restrictions.
    if (!cat || (cat.category !== 'free' && cat.authType !== 'noauth')) return null;
    const defaultPrefix = cat?.alias || canonicalId;
    const entry = {
      provId: canonicalId,
      providerName: node?.name || cat?.name || canonicalId.toUpperCase(),
      conns: [],
      modelSet: new Set(cat?.defaultModels || []),
      routePrefix: node?.prefix || defaultPrefix
    };
    activeProviderMap.set(canonicalId, entry);
    return entry;
  };

  // 1. Group active connections by unique Provider Type
  activeConns.forEach((conn) => {
    const rawProv = (conn.provider || '').toLowerCase();
    if (!rawProv) return;
    const cat = KNOWN_PROVIDER_CATALOG.find((p) => p.id === rawProv || (p.alias && p.alias === rawProv));
    const provId = cat?.id || rawProv;

    if (!activeProviderMap.has(provId)) {
      const node = nodeMap.get(provId) || nodeMap.get(rawProv);
      const defaultPrefix = cat?.alias || provId;
      activeProviderMap.set(provId, {
        provId,
        providerName: node?.name || cat?.name || provId.toUpperCase(),
        conns: [],
        modelSet: new Set(cat?.defaultModels || []),
        routePrefix: node?.prefix || defaultPrefix
      });
    }

    const entry = activeProviderMap.get(provId);
    entry.conns.push(conn);

    // Add custom models from connection data
    try {
      const d = typeof conn.data === 'string' ? JSON.parse(conn.data) : (conn.data || {});
      const connectionPrefix = String(d.prefix || d.providerSpecificData?.prefix || '').trim().toLowerCase();
      if (connectionPrefix) entry.routePrefix = connectionPrefix;
      if (d.defaultModel) entry.modelSet.add(d.defaultModel);
      if (Array.isArray(d.customModels)) d.customModels.forEach((cm) => entry.modelSet.add(cm));
    } catch {}
  });

  // Include models manually registered in the provider detail view. These are
  // not guaranteed to be returned by the live /models endpoint.
  (customModels || []).forEach((model) => {
    const provider = String(model.provider || model.providerId || '').toLowerCase();
    const alias = String(model.providerAlias || '').toLowerCase();
    const entry = activeProviderMap.get(provider) || Array.from(activeProviderMap.values()).find((candidate) => {
      const node = nodeMap.get(candidate.provId);
      const candidateAliases = [
        candidate.provId,
        candidate.routePrefix,
        node?.prefix,
        node?.providerAlias,
        node?.name
      ].map((value) => String(value || '').toLowerCase()).filter(Boolean);
      return candidateAliases.includes(provider) || candidateAliases.includes(alias);
    });
    if (!entry || !model.id) return;
    entry.modelSet.add(String(model.id).trim());
  });

  // 2. Add backend /models matching active providers
  (allBackendModels || []).forEach((m) => {
    const mid = typeof m === 'string' ? m : m.id;
    const owner = typeof m === 'object' ? (m.owned_by || '').toLowerCase() : '';
    if (owner) {
      const cat = KNOWN_PROVIDER_CATALOG.find((p) => p.id === owner || (p.alias && p.alias === owner));
      const canonicalOwner = cat?.id || owner;
      const entry = activeProviderMap.get(canonicalOwner) || ensureProviderGroup(canonicalOwner);
      if (entry) entry.modelSet.add(mid);
    }
  });

  // 3. Build distinct provider groups and suggested prefixes
  const groups = [];
  activeProviderMap.forEach((entry, provId) => {
    const rawModels = Array.from(entry.modelSet)
      .map((model) => {
        const normalized = String(model || '').trim();
        if (!normalized) return '';
        const prefix = entry.routePrefix || provId;
        if (normalized.includes('/')) {
          const parts = normalized.split('/');
          const curPrefix = parts[0];
          const curModel = parts[1];
          const cat = KNOWN_PROVIDER_CATALOG.find((p) => p.id === provId || (p.alias && p.alias === provId));
          if (curPrefix.toLowerCase() === prefix.toLowerCase() ||
              (cat && (curPrefix.toLowerCase() === cat.id.toLowerCase() || (cat.alias && curPrefix.toLowerCase() === cat.alias.toLowerCase())))) {
            return `${prefix}/${curModel}`;
          }
          return normalized;
        }
        return `${prefix}/${normalized}`;
      })
      .filter(Boolean);
    rawModels.forEach((m) => allActiveModels.push(m));

    // Suggested wildcard prefixes for this active provider
    suggestedPrefixes.add(`${provId}/*`);
    if (provId.includes('openai')) {
      suggestedPrefixes.add('gpt-*');
      suggestedPrefixes.add('o1-*');
    }
    if (provId.includes('anthropic') || provId.includes('claude')) {
      suggestedPrefixes.add('claude-*');
    }
    if (provId.includes('gemini') || provId.includes('google')) {
      suggestedPrefixes.add('gemini-*');
    }
    if (provId.includes('deepseek')) {
      suggestedPrefixes.add('deepseek-*');
    }
    if (provId.includes('groq')) {
      suggestedPrefixes.add('llama-*');
    }
    if (provId.includes('mistral')) {
      suggestedPrefixes.add('mistral-*');
    }
    if (provId.includes('xai') || provId.includes('grok')) {
      suggestedPrefixes.add('grok-*');
    }

    groups.push({
      provider: provId,
      providerName: entry.providerName,
      accountCount: entry.conns.length,
      models: Array.from(new Set(rawModels))
    });
  });

  return {
    activeConnections: activeConns,
    groups,
    allActiveModels: Array.from(new Set(allActiveModels)),
    suggestedPrefixes: Array.from(suggestedPrefixes)
  };
}
function mountModalBackdrop(overlayId, html, canClose = () => true) {
  const existing = document.getElementById(overlayId);
  if (existing) {
    if (typeof existing.__modalClose === 'function') existing.__modalClose();
    else existing.remove();
  }
  const backdrop = document.createElement('div');
  backdrop.id = overlayId;
  backdrop.className = 'modal-backdrop';
  backdrop.innerHTML = html;
  document.body.appendChild(backdrop);

  const onEscKey = (e) => {
    if (e.key === 'Escape' && canClose()) close();
  };
  const close = () => {
    document.removeEventListener('keydown', onEscKey);
    backdrop.remove();
  };
  backdrop.__modalClose = close;
  document.addEventListener('keydown', onEscKey);
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop && canClose()) close();
  });
  return { backdrop, close };
}

function keyPolicyForm(item, isNew = false, accountTypes = []) {
  const current = parseRestrictionsObject(item.restrictions);
  // Model & provider routing restrictions are governed at the system & tier level.
  current.allowedModels = [];
  current.allowedPrefixes = [];
  current.allowedProviders = [];

  return `
    <form class="prov-modal-card policy-builder-form" id="key-policy-form" data-key-id="${escapeHtml(item.id || '')}" role="dialog" aria-modal="true" style="width:min(740px, 100%);">
      <div class="prov-modal-head">
        <div>
          <span class="kicker" style="color:var(--lime);">Access governance</span>
          <h2>${isNew ? 'Create New API Key' : `Edit Policy · ${escapeHtml(item.name || item.id)}`}</h2>
        </div>
        <button class="alias-modal-close" type="button" id="btn-close-policy-modal" aria-label="Close modal">&times;</button>
      </div>

      <div class="prov-modal-subbar">
        <div class="prov-mode-tabs">
          <button type="button" class="mode-tab active" data-mode="visual">Visual Builder</button>
          <button type="button" class="mode-tab" data-mode="raw">Raw JSON</button>
        </div>
        <span style="font-size:12px; color:var(--dim); font-family:var(--mono);">AES-256-GCM sealed key</span>
      </div>

      <div class="prov-modal-body">
        <div class="prov-modal-grid-3">
          <label>
            API Key Name
            <input name="name" id="policy-key-name" value="${escapeHtml(item.name || '')}" placeholder="e.g. Production Agent Key" required />
          </label>
          <label>
            Account Type Tier
            <select name="accountTypeId" id="policy-key-account-type">
              ${(accountTypes && accountTypes.length ? accountTypes : [{ id: 'administrator', name: 'Administrator' }, { id: 'user', name: 'User' }, { id: 'paid_user', name: 'Paid User' }]).map((t) => `<option value="${escapeHtml(t.id)}" ${(item.accountTypeId || 'administrator') === t.id ? 'selected' : ''}>${escapeHtml(t.name || t.id)}</option>`).join('')}
            </select>
          </label>
          <label>
            Active State
            <select name="isActive" id="policy-key-active">
              <option value="1" ${item.isActive !== 0 ? 'selected' : ''}>Active (Enabled)</option>
              <option value="0" ${item.isActive === 0 ? 'selected' : ''}>Disabled (Revoked)</option>
            </select>
          </label>
        </div>

        <div class="prov-hero-banner" id="tier-governance-info" style="--accent-color:var(--accent);">
          <strong>Tier-Based Model Governance Active</strong>
          <p>
            Model restrictions are strictly enforced at the <strong>Account Type Tier</strong> level. This API Key automatically inherits access only to the model aliases permitted for its assigned tier.
          </p>
          <div id="tier-model-summary" style="background:var(--surface-input); border:1px solid var(--line); border-radius:var(--radius-control); padding:8px 10px; font-size:12px; font-family:var(--mono); margin-top:4px;">
            Loading tier permissions...
          </div>
          <small style="display:block; margin-top:2px; color:var(--dim); font-size:12px;">
            Configure tier model permissions in <strong>Account Types &rarr; Manage Models</strong>.
          </small>
        </div>

        <!-- VISUAL BUILDER SURFACE -->
        <div id="visual-builder-surface" style="display:grid; gap:12px;">
          <div class="prov-flow-card">
            <h3>Key-Level Rate Limits &amp; Quotas (Optional)</h3>
            <p>Throttle usage specifically for this key (<code>0</code> = Unlimited).</p>
            <div class="prov-modal-grid-2">
              <label>
                RPM (Requests/Min)
                <input type="number" id="limit-rpm" min="0" value="${escapeHtml(current.rateLimit?.requestsPerMinute ?? 0)}" placeholder="0" />
              </label>
              <label>
                TPD (Tokens/Day)
                <input type="number" id="limit-tpd" min="0" value="${escapeHtml(current.rateLimit?.tokensPerDay ?? 0)}" placeholder="0" />
              </label>
              ${expiryField(current.expiresAt)}
              <label>
                Total token budget
                <input id="limit-budget" autocomplete="off" value="${tokenAmountInput(item.tokenBudget)}" />
                <small>${item.tokenBudget ? `${formatTokenAmount(item.tokensUsed)} used so far. ` : ''}Write 500M or 10B. The key stops when it is used up.</small>
              </label>
            </div>
          </div>

          <div class="prov-flow-card">
            <div style="display:flex; align-items:center; justify-content:space-between; gap:8px; flex-wrap:wrap;">
              <div>
                <h3>Authorization Preview</h3>
                <p>Simulate access under the selected Account Type and key policies.</p>
              </div>
              <button type="button" class="secondary-button" id="btn-preview-key-policy">Preview access</button>
            </div>
            <div id="key-policy-preview" style="display:grid; gap:4px;"></div>
          </div>
        </div>

        <!-- RAW JSON SURFACE (Hidden by default) -->
        <div id="raw-json-surface" class="hidden">
          <label>
            Restrictions JSON Blob
            <textarea id="policy-raw-json" rows="8">${escapeHtml(JSON.stringify({ rateLimit: current.rateLimit, expiresAt: current.expiresAt }, null, 2))}</textarea>
          </label>
        </div>
      </div>

      <div class="prov-modal-footer">
        <p class="form-error" role="alert" style="margin:0; flex:1;"></p>
        <div style="display:flex; gap:8px; flex-shrink:0;">
          <button class="cancel-button" type="button" id="btn-cancel-policy">Cancel</button>
          <button class="solid-button" type="submit">${isNew ? 'Create Key' : 'Save Policy'}</button>
        </div>
      </div>
    </form>
  `;
}

function bindKeyManagementFilters() {
  document.querySelectorAll('[data-key-scope]').forEach((button) => {
    button.onclick = async () => {
      keyScopeFilter = button.dataset.keyScope || 'all';
      keyCurrentPage = 1;
      await renderView('keys');
    };
  });
  document.querySelector('[data-key-filter-apply]')?.addEventListener('click', async () => {
    keyAccountTypeFilter = document.querySelector('[data-key-account-type]')?.value || 'all';
    keyCreatedFrom = document.querySelector('[data-key-created-from]')?.value || '';
    keyCreatedTo = document.querySelector('[data-key-created-to]')?.value || '';
    keyCurrentPage = 1;
    await renderView('keys');
  });
  document.querySelector('[data-key-filter-clear]')?.addEventListener('click', async () => {
    keyAccountTypeFilter = 'all'; keyCreatedFrom = ''; keyCreatedTo = ''; keyCurrentPage = 1;
    await renderView('keys');
  });
  document.querySelectorAll('[data-key-page]').forEach((button) => {
    button.onclick = async () => {
      keyCurrentPage = Math.max(1, Number(button.dataset.keyPage) || 1);
      await renderView('keys', { keepContent: true, anchorEl: button, anchorSelector: '.api-keys-pagination' });
    };
  });
}

function bindKeyPolicyEditors(currentPayload = {}) {
  const keysList = currentPayload.keys || [];
  const revealKeySecret = async (id) => {
    const res = await request(`/api/keys/${encodeURIComponent(id)}/reveal`, { method: 'POST' });
    if (!res || !res.key) throw new Error('Server returned empty key secret');
    return res.key;
  };

  document.querySelectorAll('[data-copy-key]').forEach((btn) => {
    btn.onclick = async () => {
      const id = btn.dataset.copyKey;
      const orig = btn.textContent;
      btn.disabled = true;
      btn.textContent = '...';
      try {
        const secret = await revealKeySecret(id);
        await copyText(secret);
        btn.textContent = 'Copied!';
        showToast('API key copied securely to clipboard.', 'success');
        setTimeout(() => { if (document.body.contains(btn)) btn.textContent = orig; }, 1400);
      } catch (err) {
        showToast(err.message || 'Failed to copy API key', 'error');
        btn.textContent = orig;
      } finally {
        btn.disabled = false;
      }
    };
  });

  document.querySelectorAll('[data-reveal-key]').forEach((btn) => {
    btn.onclick = async () => {
      const id = btn.dataset.revealKey;
      const item = keysList.find((k) => k.id === id);
      const orig = btn.textContent;
      btn.disabled = true;
      btn.textContent = '...';
      try {
        const secret = await revealKeySecret(id);
        showRevealKeyModal(item, secret);
      } catch (err) {
        showToast(err.message || 'Failed to reveal API key', 'error');
      } finally {
        btn.disabled = false;
        btn.textContent = orig;
      }
    };
  });

  document.querySelectorAll('[data-rotate-key]').forEach((btn) => {
    btn.onclick = async () => {
      const id = btn.dataset.rotateKey;
      const item = keysList.find((k) => k.id === id);
      const confirmed = await showConfirmModal({
        title: 'Rotate API Key Secret',
        kicker: 'Key rotation',
        message: `Rotating "${item?.name || id}" immediately invalidates the old secret and generates a new encrypted, copyable zy_ key. Continue?`,
        confirmText: 'Rotate Key',
        danger: true
      });
      if (!confirmed) return;
      btn.disabled = true;
      try {
        const res = await request(`/api/keys/${encodeURIComponent(id)}/rotate`, { method: 'POST' });
        if (res && res.key) {
          showRevealKeyModal(item || { name: res.name }, res.key);
          showToast('API key rotated & sealed. New secret ready to copy.', 'success');
        }
        await renderView('keys');
      } catch (err) {
        showToast(`Rotate failed: ${err.message}`, 'error');
        btn.disabled = false;
      }
    };
  });

  document.querySelectorAll('[data-open-bansos]').forEach((button) => { button.onclick = () => setView('bansos'); });

  document.querySelectorAll('[data-edit-key]').forEach((button) => {
    button.onclick = async () => {
      try {
        const typesPayload = await request('/api/admin/account-types').catch(() => ({ accountTypes: [] }));
        const item = (currentPayload.keys || []).find((k) => k.id === button.dataset.editKey);
        if (!item) throw new Error('API key not found');

        let isSaving = false;
        const { close } = mountModalBackdrop(
          'key-policy-modal-overlay',
          keyPolicyForm(item, false, typesPayload.accountTypes || []),
          () => !isSaving
        );
        setupPolicyBuilderInteractions(item, false, close, (busy) => { isSaving = busy; });
      } catch (err) {
        showToast(`Failed to open policy editor: ${err.message}`, 'error');
      }
    };
  });
}


function setupPolicyBuilderInteractions(item, isNew = false, closeModal = () => {}, setBusy = () => {}) {
  const form = document.querySelector('#key-policy-form');
  if (!form) return;

  const state = parseRestrictionsObject(item.restrictions);
  state.allowedModels = [];
  state.allowedPrefixes = [];
  state.allowedProviders = [];

  function syncToRawJson() {
    if (!state.rateLimit) state.rateLimit = {};
    state.rateLimit.requestsPerMinute = Number(form.querySelector('#limit-rpm')?.value) || 0;
    state.rateLimit.tokensPerDay = Number(form.querySelector('#limit-tpd')?.value) || 0;
    try { state.expiresAt = readExpiryField(form); } catch { /* reported when the form is saved */ }
    state.allowedProviders = [];
    state.allowedModels = [];
    state.allowedPrefixes = [];
    const rawEl = form.querySelector('#policy-raw-json');
    if (rawEl) {
      rawEl.value = JSON.stringify({ rateLimit: state.rateLimit, expiresAt: state.expiresAt }, null, 2);
    }
  }

  // Account Type selection change -> update dynamic tier model summary
  const accountTypeSelect = form.querySelector('#policy-key-account-type');
  const summaryEl = form.querySelector('#tier-model-summary');

  async function updateTierSummary() {
    if (!accountTypeSelect || !summaryEl) return;
    const selectedType = accountTypeSelect.value;
    if (selectedType === 'administrator') {
      summaryEl.innerHTML = `<span style="color:var(--lime); font-weight:600;">👑 Full Access:</span> All active published models permitted (Administrator tier).`;
      return;
    }
    summaryEl.innerHTML = `<span style="color:var(--muted);">Fetching allowed models for tier <code>${escapeHtml(selectedType)}</code>...</span>`;
    try {
      const res = await request(`/api/admin/account-types/${encodeURIComponent(selectedType)}/models`);
      const aliases = res.aliases || [];
      if (aliases.length === 0) {
        summaryEl.innerHTML = `<span style="color:var(--danger-text); font-weight:600;">⚠️ 0 Models Permitted:</span> No models assigned to this tier yet. Configure models in <strong>Account Types &rarr; Manage Models</strong>.`;
      } else {
        summaryEl.innerHTML = `
          <div style="margin-bottom:4px;"><span class="ui-text-accent" style="font-weight:600;">Inherited Models (${aliases.length}):</span></div>
          <div style="display:flex; flex-wrap:wrap; gap:4px;">
            ${aliases.map((a) => `<span class="table-badge active">${escapeHtml(a)}</span>`).join('')}
          </div>
        `;
      }
    } catch (err) {
      summaryEl.innerHTML = `<span style="color:var(--muted);">Tier: <code>${escapeHtml(selectedType)}</code> (Model permissions configured under Account Types)</span>`;
    }
  }

  if (accountTypeSelect) {
    accountTypeSelect.onchange = () => {
      updateTierSummary();
    };
    updateTierSummary();
  }

  bindExpiryField(form);

  // Limits
  const rpmInput = form.querySelector('#limit-rpm');
  if (rpmInput) rpmInput.oninput = syncToRawJson;
  const tpdInput = form.querySelector('#limit-tpd');
  if (tpdInput) tpdInput.oninput = syncToRawJson;

  const previewBtn = form.querySelector('#btn-preview-key-policy');
  if (previewBtn) {
    previewBtn.onclick = async () => {
      let policy = state;
      try {
        if (form.querySelector('.mode-tab.active')?.dataset.mode === 'raw') {
          policy = parseRestrictionsObject(JSON.parse(form.querySelector('#policy-raw-json').value));
        } else {
          syncToRawJson();
        }
      } catch (error) {
        form.querySelector('.form-error').textContent = `Invalid policy JSON: ${error.message}`;
        return;
      }
      const typeSelect = form.querySelector('#policy-key-account-type');
      const accountTypeId = typeSelect ? typeSelect.value : (item.accountTypeId || 'administrator');
      const slot = form.querySelector('#key-policy-preview');

      previewBtn.disabled = true;
      previewBtn.textContent = 'Checking...';
      try {
        const aliasesPayload = await request('/api/model-aliases').catch(() => ({ aliases: {} }));
        const allPublished = Array.isArray(aliasesPayload.records)
          ? aliasesPayload.records.map((r) => r.alias).filter(Boolean)
          : Object.keys(aliasesPayload.aliases || {}).filter(Boolean);
        if (!allPublished.length) {
          slot.innerHTML = '<small style="color:var(--muted);">No published aliases available in system.</small>';
          return;
        }

        const response = await fetch(`${apiBase}/api/admin/model-policy/preview`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ accountTypeId, models: allPublished, restrictions: policy })
        });
        const payload = await response.json().catch(() => ({}));
        if (!response.ok) throw new Error(payload.error || `${response.status} ${response.statusText}`);
        slot.innerHTML = (payload.results || []).map((result) => `<div style="font:12px var(--mono); color:${result.allowed ? 'var(--lime)' : 'var(--danger-text)'};">${result.allowed ? 'ALLOW' : 'DENY'} &nbsp;${escapeHtml(result.alias)} <span style="color:var(--muted);">${escapeHtml(result.reason || '')}</span></div>`).join('');
      } catch (error) {
        slot.innerHTML = `<small style="color:var(--danger-text);">Preview failed: ${escapeHtml(error.message)}</small>`;
      } finally {
        previewBtn.disabled = false;
        previewBtn.textContent = 'Preview access';
      }
    };
  }

  // Mode Switcher (Visual vs Raw JSON)
  form.querySelectorAll('.mode-tab').forEach((tab) => {
    tab.onclick = () => {
      form.querySelectorAll('.mode-tab').forEach((t) => t.classList.remove('active'));
      tab.classList.add('active');
      const isVisual = tab.dataset.mode === 'visual';
      form.querySelector('#visual-builder-surface').classList.toggle('hidden', !isVisual);
      form.querySelector('#raw-json-surface').classList.toggle('hidden', isVisual);
      if (isVisual) {
        try {
          const raw = JSON.parse(form.querySelector('#policy-raw-json').value);
          Object.assign(state, parseRestrictionsObject(raw));
          if (rpmInput) rpmInput.value = state.rateLimit?.requestsPerMinute ?? 0;
          if (tpdInput) tpdInput.value = state.rateLimit?.tokensPerDay ?? 0;
          form.querySelector('[data-expiry]').outerHTML = expiryField(state.expiresAt);
          bindExpiryField(form);
        } catch {}
      } else {
        syncToRawJson();
      }
    };
  });

  // Close / Cancel Buttons
  form.querySelector('#btn-close-policy-modal')?.addEventListener('click', () => {
    if (!isSavingKey) closeModal();
  });
  form.querySelector('#btn-cancel-policy').onclick = () => {
    if (!isSavingKey) closeModal();
  };

  // Form Submit
  const submitBtn = form.querySelector('button[type="submit"]');
  let isSavingKey = false;

  form.onsubmit = async (event) => {
    event.preventDefault();
    if (isSavingKey) return; // Anti-spam lock

    const activeTab = form.querySelector('.mode-tab.active').dataset.mode;
    let finalRestrictions;
    if (activeTab === 'raw') {
      try {
        finalRestrictions = JSON.parse(form.querySelector('#policy-raw-json').value);
      } catch (err) {
        form.querySelector('.form-error').textContent = `Invalid JSON: ${err.message}`;
        return;
      }
    } else {
      syncToRawJson();
      finalRestrictions = state;
    }
    let tokenBudget;
    try {
      if (activeTab !== 'raw') finalRestrictions.expiresAt = readExpiryField(form);
      tokenBudget = readTokenField(form.querySelector('#limit-budget'), 'Total token budget');
    } catch (err) {
      form.querySelector('.form-error').textContent = err.message;
      return;
    }
    // The server keeps the current expiry unless it is told to clear it.
    finalRestrictions.expiresAt ||= '';

    const keyName = form.querySelector('#policy-key-name').value.trim();
    const isActive = Number(form.querySelector('#policy-key-active').value);

    isSavingKey = true;
    setBusy(true);
    submitBtn.disabled = true;
    const originalBtnHtml = submitBtn.innerHTML;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving Key Policy...';
    form.querySelector('.form-error').textContent = '';

    try {
      const endpoint = isNew ? '/api/keys' : `/api/keys/${item.id}`;
      const method = isNew ? 'POST' : 'PUT';
      const typeSelect = form.querySelector('#policy-key-account-type');
      const accountTypeId = typeSelect ? typeSelect.value : (item.accountTypeId || 'administrator');
      finalRestrictions.allowedModels = [];
      finalRestrictions.allowedPrefixes = [];
      finalRestrictions.allowedProviders = [];
      const body = { name: keyName, isActive: isActive, accountTypeId: accountTypeId, restrictions: finalRestrictions, tokenBudget };
      const response = await fetch(`${apiBase}${endpoint}`, {
        method,
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      const payload = await response.json();
      if (!response.ok) throw new Error(payload.error || `${response.status} ${response.statusText}`);
      closeModal();
      if (isNew && payload.key) await showOneTimeKeyModal(payload.key);
      else showToast(`Policy for "${keyName}" saved!`, 'success');
      await renderView('keys');
    } catch (err) {
      form.querySelector('.form-error').textContent = err.message;
    } finally {
      isSavingKey = false;
      setBusy(false);
      if (document.body.contains(form)) {
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
      }
    }
  };
}

function createForm(name) {
  const fields = {
    providers: [['provider', 'Provider alias', 'text', true], ['name', 'Connection name', 'text', true], ['email', 'Account email', 'email', false], ['data', 'Connection data JSON', 'textarea', true]],
    orchestrator: [['name', 'Combo name', 'text', true], ['strategy', 'Strategy (fallback, round-robin, sticky, fusion)', 'text', true], ['models', 'Models JSON array (e.g. ["gpt-4o","claude-3-5-sonnet"])', 'textarea', true]],
    keys: [['name', 'Key name', 'text', true], ['restrictions', 'Restrictions JSON', 'textarea', false]],
    pools: [['data', 'Pool data JSON', 'textarea', true]],
    aliases: [['alias', 'Client model alias', 'text', true], ['target', 'Target model', 'text', true]]
  }[name];
  if (!fields) return '';
  return `
    <form class="prov-modal-card" data-create="${name}" role="dialog" aria-modal="true" style="width:min(540px, 100%);">
      <div class="prov-modal-head">
        <div>
          <span class="kicker" style="color:var(--lime);">Create record</span>
          <h2>Add ${escapeHtml(String(name))}</h2>
        </div>
        <button class="alias-modal-close" type="button" id="btn-close-generic-modal" aria-label="Close modal">&times;</button>
      </div>
      <div class="prov-modal-body">
        ${fields.map(([key, label, type, required]) => `<label>${escapeHtml(label)}${type === 'textarea' ? `<textarea name="${key}" ${required ? 'required' : ''} rows="4"></textarea>` : `<input name="${key}" type="${type}" ${required ? 'required' : ''} />`}</label>`).join('')}
      </div>
      <div class="prov-modal-footer">
        <p class="form-error" role="alert" style="margin:0; flex:1;"></p>
        <div style="display:flex; gap:8px; flex-shrink:0;">
          <button class="cancel-button" type="button">Cancel</button>
          <button class="solid-button" type="submit">Save to SQLite</button>
        </div>
      </div>
    </form>
  `;
}

async function submitCreate(form) {
  const name = form.dataset.create;
  const values = Object.fromEntries(new FormData(form).entries());
  let parsedRestrictions = undefined;
  if (values.restrictions) {
    try { parsedRestrictions = JSON.parse(values.restrictions); } catch {}
  }
  const body = name === 'providers' ? { provider: values.provider, name: values.name, email: values.email, authType: 'apikey', data: values.data } : name === 'orchestrator' ? { name: values.name, strategy: values.strategy, models: values.models } : name === 'keys' ? { name: values.name, restrictions: parsedRestrictions } : name === 'aliases' ? { alias: values.alias, target: values.target } : { data: values.data };
  const endpoint = name === 'providers' ? '/api/providers' : name === 'orchestrator' ? '/api/combos' : name === 'keys' ? '/api/keys' : name === 'aliases' ? '/api/model-aliases' : '/api/proxy-pools';
  const response = await fetch(`${apiBase}${endpoint}`, { method: 'POST', headers: { ...getHeaders(), 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const resText = await response.text();
  let payload = {};
  try { payload = resText ? JSON.parse(resText) : {}; } catch { payload = { error: resText }; }
  if (!response.ok) throw new Error(payload.error || payload.message || resText || `${response.status} ${response.statusText}`);
}

function bindCreateForm(name) {
  const actionBtn = document.querySelector('#generic-action-button') || document.querySelector('#generic-action');
  if (!actionBtn) return;
  actionBtn.onclick = () => {
    if (name === 'keys') {
      openCreateKeyModal();
      return;
    }
    if (name === 'aliases') {
      openCreateAliasModal();
      return;
    }
    if (name === 'orchestrator') {
      openCreateComboModal();
      return;
    }
    if (name === 'bansos') {
      openBansosModal(null);
      return;
    }
    if (name === 'account-types') {
      openTierModal(null);
      return;
    }
    if (name === 'topology') {
      refreshTopologyMapInPlace();
      return;
    }
    if (name === 'authlogs') {
      authLogsCurrentPage = 1;
      authLogCursor = '';
      authLogNextCursor = '';
      authLogCursorStack = [];
      renderView('authlogs');
      return;
    }
    if (name === 'pools') {
      const customDeployBtn = document.querySelector('[data-deploy="custom"]');
      if (customDeployBtn) {
        customDeployBtn.click();
        return;
      }
    }
    let isSaving = false;
    const html = createForm(name);
    if (!html) return;
    const { backdrop, close } = mountModalBackdrop('generic-create-modal-overlay', html, () => !isSaving);
    const form = backdrop.querySelector(`[data-create="${name}"]`);
    if (!form) return;
    const submitBtn = form.querySelector('button[type="submit"]');
    const cancelBtn = form.querySelector('.cancel-button');
    const closeBtn = form.querySelector('#btn-close-generic-modal');

    if (closeBtn) closeBtn.onclick = () => { if (!isSaving) close(); };
    cancelBtn.onclick = () => {
      if (isSaving) return;
      close();
    };

    form.onsubmit = async (event) => {
      event.preventDefault();
      if (isSaving) return; // Anti-spam lock

      isSaving = true;
      submitBtn.disabled = true;
      cancelBtn.disabled = true;
      const originalBtnHtml = submitBtn.innerHTML;
      submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving to SQLite...';
      form.querySelector('.form-error').textContent = '';

      try {
        await submitCreate(form);
        close();
        await renderView(name);
      } catch (error) {
        form.querySelector('.form-error').textContent = error.message;
      } finally {
        isSaving = false;
        if (document.body.contains(form)) {
          submitBtn.disabled = false;
          submitBtn.innerHTML = originalBtnHtml;
          cancelBtn.disabled = false;
        }
      }
    };
  };
}

function comboProviderGroupMarkup(label, providers) {
  if (!providers.length) return '';
  return `<optgroup label="${escapeHtml(label)}">${providers.map((provider) => `<option value="${escapeHtml(provider.id)}">${escapeHtml(provider.label)}</option>`).join('')}</optgroup>`;
}

function comboBuilderForm(combo = {}, isNew = false, allActiveModels = [], providerOptions = []) {
  const models = parseComboModels(combo.models);
  const strategy = combo.strategy || 'fallback';
  const name = combo.name || '';
  const publicAlias = combo.publicAlias || '';

  return `
    <form class="prov-modal-card policy-builder-form combo-builder-form" id="combo-builder-form" data-combo-id="${escapeHtml(combo.id || '')}" data-available-aliases="${escapeHtml(JSON.stringify(allActiveModels))}" role="dialog" aria-modal="true" style="width:min(780px, 100%);">
      <div class="prov-modal-head">
        <div>
          <span class="kicker" style="color:var(--lime);">Orchestration · routing pipeline</span>
          <h2>${isNew ? 'Create New Route Combo' : `Edit Flow · ${escapeHtml(name || combo.id)}`}</h2>
        </div>
        <button class="alias-modal-close" type="button" id="btn-close-combo-modal" aria-label="Close modal">&times;</button>
      </div>

      <div class="prov-modal-subbar">
        <div class="prov-mode-tabs">
          <button type="button" class="mode-tab active" data-combo-mode="visual">Visual Pipeline</button>
          <button type="button" class="mode-tab" data-combo-mode="raw">Raw JSON</button>
        </div>
        <span id="combo-step-count" class="table-badge active">${models.length} ${models.length === 1 ? 'model' : 'models'}</span>
      </div>

      <div class="prov-modal-body">
        <div class="prov-modal-grid-3">
          <label>
            Combo Route Name
            <input name="name" id="combo-name-input" value="${escapeHtml(name)}" placeholder="e.g. smart-fallback" required />
          </label>
          <label>
            Public Model Alias
            <input name="publicAlias" id="combo-public-alias-input" value="${escapeHtml(publicAlias)}" placeholder="e.g. smart-chat" pattern="[^/\\s]+" required />
          </label>
          <label>
            Routing Strategy
            <select name="strategy" id="combo-strategy-select">
              <option value="fallback" ${strategy === 'fallback' ? 'selected' : ''}>Fallback (Failover)</option>
              <option value="round-robin" ${strategy === 'round-robin' ? 'selected' : ''}>Round-Robin</option>
              <option value="sticky" ${strategy === 'sticky' ? 'selected' : ''}>Sticky (Session)</option>
              <option value="fusion" ${strategy === 'fusion' ? 'selected' : ''}>Fusion (Multi)</option>
            </select>
          </label>
        </div>

        <!-- VISUAL PIPELINE BUILDER -->
        <div id="combo-visual-surface" class="prov-flow-card">
          <div>
            <h3>Model Pipeline Sequence</h3>
            <p>Requests evaluate models in order from Step 1 downwards. Use ▲ / ▼ to adjust priority.</p>
          </div>

          <div id="combo-pipeline-steps" style="display:grid; gap:6px;"></div>

          <div class="builder-section">
            <div>
              <h3>Add models</h3>
              <p>Pick a published alias, or choose a provider to use any of its models without publishing an alias.</p>
            </div>
            <div class="combo-target-picker">
              <select id="combo-target-provider" aria-label="Where to pick models from">
                <option value="">Published aliases</option>
                ${comboProviderGroupMarkup('Your providers', providerOptions.filter((provider) => provider.connected))}
                ${comboProviderGroupMarkup('Other providers', providerOptions.filter((provider) => !provider.connected))}
              </select>
              <input type="text" id="combo-target-model" placeholder="Search aliases" aria-label="Search or type a model ID" autocomplete="off" spellcheck="false" />
              <button type="button" class="secondary-button" id="btn-add-combo-target">Add</button>
            </div>
            <div id="combo-target-suggestions" class="combo-model-list"></div>
            <div class="combo-list-foot">
              <span id="combo-target-status" role="status"></span>
              <button type="button" class="secondary-button" id="btn-fetch-combo-models" hidden>Refresh</button>
            </div>
          </div>
        </div>

        <div class="prov-flow-card">
          ${systemPromptFieldsMarkup(combo.aliasRecord, {
            canEdit: isNew || combo.aliasLoaded !== false,
            placeholder: 'Write, paste, or drop a .md / .txt file. Added to every request that uses this combo.',
            note: 'Applies to every model in the pipeline. Prompts saved on the member aliases are never used here.'
          })}
        </div>

        <!-- RAW JSON SURFACE -->
        <div id="combo-raw-surface" class="hidden">
          <label>
            Models Array JSON
            <textarea id="combo-raw-json" rows="8">${escapeHtml(JSON.stringify(models, null, 2))}</textarea>
          </label>
        </div>
      </div>

      <div class="prov-modal-footer">
        <p class="form-error" role="alert" style="margin:0; flex:1;"></p>
        <div style="display:flex; gap:8px; flex-shrink:0;">
          <button class="cancel-button" type="button" id="btn-cancel-combo">Cancel</button>
          <button class="solid-button" type="submit">${isNew ? 'Create Route Combo' : 'Save Route Combo'}</button>
        </div>
      </div>
    </form>
  `;
}

function setupComboBuilderInteractions(combo = {}, isNew = false, closeModal = () => {}, setBusy = () => {}) {
  const form = document.querySelector('#combo-builder-form');
  if (!form) return;
  let availableAliases = [];
  try { availableAliases = JSON.parse(form.dataset.availableAliases || '[]'); } catch {}

  let pipeline = parseComboModels(combo.models);
  const readSystemPrompt = bindSystemPromptFields(form);

  function syncToRawJson() {
    form.querySelector('#combo-raw-json').value = JSON.stringify(pipeline, null, 2);
    const countBadge = form.querySelector('#combo-step-count');
    if (countBadge) countBadge.textContent = `${pipeline.length} ${pipeline.length === 1 ? 'model' : 'models'}`;
  }

  function renderPipelineSteps() {
    const container = form.querySelector('#combo-pipeline-steps');
    if (!container) return;

    if (pipeline.length === 0) {
      container.innerHTML = `
        <div style="text-align:center; padding:16px; color:var(--muted); font-size:12px; border:1px dashed var(--line); border-radius:5px;">
          Pipeline is empty. Add the first model below.
        </div>
      `;
    } else {
      container.innerHTML = pipeline.map((model, idx) => `
        <div class="combo-step-row detail-model-row">
          <div class="ui-row" style="min-width:0; flex:1;">
            <span class="table-badge active">Step ${idx + 1}</span>
            <code class="model-id-code" title="${escapeHtml(model)}">${escapeHtml(withProviderNames(model))}</code>
          </div>
          <div class="ui-row">
            <button type="button" class="reorder-btn" data-step-up="${idx}" ${idx === 0 ? 'disabled' : ''} title="Move Up">▲</button>
            <button type="button" class="reorder-btn" data-step-down="${idx}" ${idx === pipeline.length - 1 ? 'disabled' : ''} title="Move Down">▼</button>
            <button type="button" class="remove-chip" data-step-remove="${idx}" title="Remove Step" style="margin-left:4px;">&times;</button>
          </div>
        </div>
      `).join('');
    }

    syncToRawJson();
    bindStepButtons();
  }

  function bindStepButtons() {
    form.querySelectorAll('[data-step-up]').forEach((btn) => {
      btn.onclick = () => {
        const i = Number(btn.dataset.stepUp);
        if (i > 0) {
          const temp = pipeline[i];
          pipeline[i] = pipeline[i - 1];
          pipeline[i - 1] = temp;
          renderPipelineSteps();
        }
      };
    });

    form.querySelectorAll('[data-step-down]').forEach((btn) => {
      btn.onclick = () => {
        const i = Number(btn.dataset.stepDown);
        if (i < pipeline.length - 1) {
          const temp = pipeline[i];
          pipeline[i] = pipeline[i + 1];
          pipeline[i + 1] = temp;
          renderPipelineSteps();
        }
      };
    });

    form.querySelectorAll('[data-step-remove]').forEach((btn) => {
      btn.onclick = () => {
        const i = Number(btn.dataset.stepRemove);
        pipeline.splice(i, 1);
        renderPipelineSteps();
      };
    });
  }

  const formError = form.querySelector('.form-error');
  const addMember = (raw) => {
    const v = String(raw || '').trim();
    const isInternalTarget = /^[^/\s]+\/\S+$/.test(v);
    if (!v || v.toLowerCase().startsWith('combo:') || (!availableAliases.includes(v) && !isInternalTarget)) {
      formError.textContent = 'Pick a published alias, or type a target as provider/model.';
      return false;
    }
    formError.textContent = '';
    pipeline.push(v);
    renderPipelineSteps();
    return true;
  };

  // Model picker: published aliases, or the live model list of any provider.
  const MAX_PICKER_ROWS = 200;
  const sourceSelect = form.querySelector('#combo-target-provider');
  const modelSearch = form.querySelector('#combo-target-model');
  const modelList = form.querySelector('#combo-target-suggestions');
  const listStatus = form.querySelector('#combo-target-status');
  const refreshBtn = form.querySelector('#btn-fetch-combo-models');
  const providerModels = new Map();
  const memberFor = (model) => {
    const prefix = sourceSelect.value ? `${sourceSelect.value}/` : '';
    return prefix && !model.startsWith(prefix) ? prefix + model : model;
  };
  const renderModelList = () => {
    const provider = sourceSelect.value;
    const entry = provider ? providerModels.get(provider) : { models: availableAliases };
    const query = modelSearch.value.trim().toLowerCase();
    const matches = (entry?.models || []).filter((model) => model.toLowerCase().includes(query));
    modelList.innerHTML = matches.slice(0, MAX_PICKER_ROWS).map((model) => `
      <button type="button" class="combo-model-option" data-add-combo-model="${escapeHtml(model)}">
        <span>${escapeHtml(model)}</span>
        <span class="material-symbols-outlined" aria-hidden="true">add</span>
      </button>
    `).join('');
    modelList.hidden = matches.length === 0;
    refreshBtn.hidden = !provider;
    refreshBtn.disabled = Boolean(entry?.loading);
    modelSearch.placeholder = provider ? 'Search models or type a model ID' : 'Search aliases';
    listStatus.textContent = entry?.loading ? 'Loading models…'
      : entry?.error ? `Could not load models: ${entry.error}. You can still type a model ID and press Add.`
      : matches.length > MAX_PICKER_ROWS ? `Showing ${MAX_PICKER_ROWS} of ${matches.length}. Keep typing to narrow the list.`
      : matches.length ? `${matches.length} model${matches.length === 1 ? '' : 's'}`
      : provider ? 'No match. Press Add to use the model ID you typed.'
      : availableAliases.length ? 'No alias matches. Choose a provider to add a model that has no alias.'
      : 'No published aliases yet. Choose a provider to add its models directly.';
  };
  const loadProviderModels = async (provider, force = false) => {
    const known = providerModels.get(provider);
    if (!provider || known?.loading || (known?.models && !force)) return;
    providerModels.set(provider, { models: known?.models, loading: true });
    renderModelList();
    try {
      const payload = await request(`/api/providers/${encodeURIComponent(provider)}/models`);
      const ids = (payload.models || payload.data || []).map((item) => typeof item === 'string' ? item : (item.id || item.name || '')).filter(Boolean);
      providerModels.set(provider, { models: Array.from(new Set(ids)).sort((a, b) => a.localeCompare(b)) });
    } catch (error) {
      providerModels.set(provider, { models: known?.models, error: error.message });
    }
    if (sourceSelect.value === provider) renderModelList();
  };
  sourceSelect.addEventListener('change', () => {
    modelSearch.value = '';
    formError.textContent = '';
    renderModelList();
    loadProviderModels(sourceSelect.value);
  });
  modelSearch.addEventListener('input', renderModelList);
  refreshBtn.onclick = () => loadProviderModels(sourceSelect.value, true);
  modelList.onclick = (event) => {
    const option = event.target.closest('[data-add-combo-model]');
    if (option) addMember(memberFor(option.dataset.addComboModel));
  };
  const addTyped = () => {
    const typed = modelSearch.value.trim();
    if (!typed) {
      formError.textContent = 'Pick a model from the list or type a model ID first.';
      return;
    }
    if (addMember(memberFor(typed))) {
      modelSearch.value = '';
      renderModelList();
    }
  };
  form.querySelector('#btn-add-combo-target').onclick = addTyped;
  modelSearch.onkeydown = (event) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      addTyped();
    }
  };
  renderModelList();

  // Mode Switcher (Visual vs Raw JSON)
  form.querySelectorAll('.mode-tab').forEach((tab) => {
    tab.onclick = () => {
      form.querySelectorAll('.mode-tab').forEach((t) => t.classList.remove('active'));
      tab.classList.add('active');
      const isVisual = tab.dataset.comboMode === 'visual';
      form.querySelector('#combo-visual-surface').classList.toggle('hidden', !isVisual);
      form.querySelector('#combo-raw-surface').classList.toggle('hidden', isVisual);
      if (isVisual) {
        try {
          const raw = JSON.parse(form.querySelector('#combo-raw-json').value);
          pipeline = Array.isArray(raw) ? raw : [String(raw)];
          renderPipelineSteps();
        } catch {}
      } else {
        syncToRawJson();
      }
    };
  });

  form.querySelector('#btn-close-combo-modal')?.addEventListener('click', () => {
    if (!isSavingCombo) closeModal();
  });
  form.querySelector('#btn-cancel-combo').onclick = () => {
    if (!isSavingCombo) closeModal();
  };

  // Form Submit
  const submitBtn = form.querySelector('button[type="submit"]');
  let isSavingCombo = false;

  form.onsubmit = async (event) => {
    event.preventDefault();
    if (isSavingCombo) return; // Anti-spam lock

    const activeTab = form.querySelector('.mode-tab.active').dataset.comboMode;
    let finalModels;
    if (activeTab === 'raw') {
      try {
        finalModels = JSON.parse(form.querySelector('#combo-raw-json').value);
      } catch (err) {
        form.querySelector('.form-error').textContent = `Invalid JSON: ${err.message}`;
        return;
      }
    } else {
      finalModels = pipeline;
    }

    if (!Array.isArray(finalModels) || finalModels.length === 0) {
      form.querySelector('.form-error').textContent = 'Pipeline must contain at least 1 model step.';
      return;
    }

    const publishedAliases = new Set(availableAliases.map((alias) => String(alias).trim()));
    const invalidMember = finalModels.find((member) => {
      const value = String(member || '').trim();
      if (!value || value.toLowerCase().startsWith('combo:') || /\s/.test(value)) return true;
      if (value.includes('/')) {
        const parts = value.split('/');
        return !parts[0] || !parts.slice(1).join('/');
      }
      return !publishedAliases.has(value);
    });
    if (invalidMember !== undefined) {
      form.querySelector('.form-error').textContent = `Combo members must be published aliases or valid provider/model targets. Invalid member: ${String(invalidMember || '(empty)')}`;
      return;
    }

    const comboName = form.querySelector('#combo-name-input').value.trim();
    const strategy = form.querySelector('#combo-strategy-select').value;
    const publicAlias = form.querySelector('#combo-public-alias-input').value.trim();
    const body = { name: comboName, strategy, models: JSON.stringify(finalModels) };
    let promptFields;
    try {
      promptFields = readSystemPrompt();
    } catch (err) {
      form.querySelector('.form-error').textContent = err.message;
      return;
    }

    isSavingCombo = true;
    setBusy(true);
    submitBtn.disabled = true;
    const originalBtnHtml = submitBtn.innerHTML;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving Route Combo...';
    form.querySelector('.form-error').textContent = '';

    try {
      if (isNew) {
        const response = await fetch(`${apiBase}/api/model-aliases`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({
            alias: publicAlias,
            kind: 'composite',
            comboName,
            strategy,
            members: finalModels,
            isActive: 1,
            ...promptFields
          })
        });
        const resData = await response.json().catch(() => ({}));
        if (!response.ok) throw new Error(resData.error || `${response.status} ${response.statusText}`);
      } else {
        const endpoint = `/api/combos/${combo.id}`;
        const response = await fetch(`${apiBase}${endpoint}`, {
          method: 'PUT',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify(body)
        });
        const resData = await response.json();
        if (!response.ok) throw new Error(resData.error || `${response.status} ${response.statusText}`);
        const aliasResponse = await fetch(`${apiBase}/api/model-aliases/${encodeURIComponent(publicAlias)}`, {
          method: 'PUT',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ alias: publicAlias, target: `combo:${comboName}`, ...promptFields })
        });
        const aliasData = await aliasResponse.json().catch(() => ({}));
        if (!aliasResponse.ok) throw new Error(aliasData.error || `${aliasResponse.status} ${aliasResponse.statusText}`);
      }
      closeModal();
      showToast(`Combo "${comboName}" saved!`, 'success');
      await renderView('orchestrator');
    } catch (err) {
      form.querySelector('.form-error').textContent = err.message;
    } finally {
      isSavingCombo = false;
      setBusy(false);
      if (document.body.contains(form)) {
        submitBtn.disabled = false;
        submitBtn.innerHTML = originalBtnHtml;
      }
    }
  };

  renderPipelineSteps();
}

function openCreateComboModal(comboId = null) {
  Promise.all([
    request('/api/combos').catch(() => ({ combos: [] })),
    request('/api/providers?summary=1&includeConnections=0').catch(() => ({ providerStats: {} })),
    fetchAIModels().catch(() => ({ data: [] })),
    request('/api/model-aliases').catch(() => ({ aliases: {} })),
    fetchProviderNodes().catch(() => ({ nodes: [] }))
  ]).then(([comboPayload, provPayload, modelPayload, aliasPayload, nodesPayload]) => {
    // Combos cannot contain other combos, so their aliases are not offered.
    const allActiveModels = (modelPayload.data || []).map((model) => typeof model === 'string' ? model : model.id)
      .filter((alias) => alias && !String(aliasPayload.aliases?.[alias] || '').startsWith('combo:')).sort();
    const connectedIds = new Set(Object.keys(provPayload.providerStats || {}));
    const providerMap = new Map();
    (typeof KNOWN_PROVIDER_CATALOG !== 'undefined' ? KNOWN_PROVIDER_CATALOG : []).forEach((provider) => {
      providerMap.set(provider.id, { id: provider.id, label: `${provider.name || provider.id} (${provider.id})` });
    });
    (nodesPayload.nodes || []).forEach((node) => {
      if (!node || !node.id) return;
      const friendly = node.name || node.prefix || 'Custom Provider Node';
      providerMap.set(node.id, { id: node.id, label: `${friendly} (custom node)` });
    });
    connectedIds.forEach((id) => {
      if (!providerMap.has(id)) providerMap.set(id, { id, label: `${id} (configured provider)` });
    });
    const providerOptions = Array.from(providerMap.values()).map((provider) => ({ ...provider, connected: connectedIds.has(provider.id) })).sort((a, b) => a.label.localeCompare(b.label));
    const comboAliases = Object.fromEntries(Object.entries(aliasPayload.aliases || {}).filter(([, target]) => String(target).startsWith('combo:')));
    let combo = { name: '', strategy: 'fallback', models: '[]' };
    let isNew = true;

    if (comboId) {
      const found = (comboPayload.combos || []).find((c) => c.id === comboId);
      if (found) {
        combo = found;
        isNew = false;
        combo.aliasLoaded = Array.isArray(aliasPayload.records);
        combo.aliasRecord = findComboAliasRecord(aliasPayload.records, found.name);
        const alias = combo.aliasRecord?.alias || Object.entries(comboAliases).find(([, target]) => target === `combo:${found.name}`)?.[0];
        if (alias) combo.publicAlias = alias;
      }
    }

    let isSaving = false;
    const { close } = mountModalBackdrop(
      'combo-modal-overlay',
      comboBuilderForm(combo, isNew, allActiveModels, providerOptions),
      () => !isSaving
    );
    setupComboBuilderInteractions(combo, isNew, close, (busy) => { isSaving = busy; });
  });
}

function bindComboEditors() {
  document.querySelectorAll('[data-edit-combo]').forEach((btn) => {
    btn.onclick = () => {
      openCreateComboModal(btn.dataset.editCombo);
    };
  });
}

async function openCreateAliasModal(editAlias = '', editTarget = '', editActive = 1, editConnectionID = '', editCapabilities = []) {
  const [provPayload, nodesPayload, aliasPayload] = await Promise.all([
    request('/api/providers?summary=1&includeConnections=0').catch(() => ({ providerStats: {} })),
    fetchProviderNodes().catch(() => ({ nodes: [] })),
    request('/api/model-aliases').catch(() => ({ aliases: {}, records: [] }))
  ]);
  const accountCount = (provider) => provPayload.providerStats?.[provider]?.total || 0;
  const customNodes = (nodesPayload.nodes || []).slice();
  cachedProviderNodes = customNodes;
  const publishedAliasRecords = Array.isArray(aliasPayload.records) ? aliasPayload.records : [];

  const customNodeIds = new Set(customNodes.map((n) => n.id));
  const connectedProviders = Array.from(new Set(
    Object.keys(provPayload.providerStats || {}).filter((p) => p && !customNodeIds.has(p))
  )).sort();
  const connectedSet = new Set(connectedProviders);
  const otherCatalogProviders = (typeof KNOWN_PROVIDER_CATALOG !== 'undefined' && Array.isArray(KNOWN_PROVIDER_CATALOG))
    ? KNOWN_PROVIDER_CATALOG.filter((p) => p && p.id && !customNodeIds.has(p.id) && !connectedSet.has(p.id))
    : [];

  const targetText = String(editTarget || '');
  const targetSeparator = targetText.indexOf('/');
  let selectedProvider = targetSeparator >= 0 ? targetText.slice(0, targetSeparator) : targetText;
  let selectedModel = targetSeparator >= 0 ? targetText.slice(targetSeparator + 1) : '';

  if (!selectedProvider) {
    if (connectedProviders.length > 0) {
      selectedProvider = connectedProviders[0];
    } else if (customNodes.length > 0) {
      selectedProvider = customNodes[0].id;
    } else if (otherCatalogProviders.length > 0) {
      selectedProvider = otherCatalogProviders[0].id;
    } else {
      selectedProvider = 'antigravity';
    }
  }

  const allKnownIds = new Set([
    ...customNodes.map((n) => n.id),
    ...connectedProviders,
    ...otherCatalogProviders.map((p) => p.id)
  ]);

  const providerMenuItems = [];
  connectedProviders.forEach((pId) => {
    const cat = (typeof KNOWN_PROVIDER_CATALOG !== 'undefined') ? KNOWN_PROVIDER_CATALOG.find((p) => p.id === pId) : null;
    const count = accountCount(pId);
    const name = cat?.name || pId.toUpperCase();
    providerMenuItems.push({
      id: pId,
      name,
      icon: cat?.icon || '⚡',
      group: 'Connected Accounts',
      badge: `${count} acct${count > 1 ? 's' : ''}`,
      badgeClass: 'connected',
      search: `${pId} ${name} ${cat?.alias || ''} ${cat?.desc || ''}`.toLowerCase()
    });
  });

  customNodes.forEach((node) => {
    const isAnthropic = node.type === 'anthropic-compatible';
    const count = accountCount(node.id);
    const name = node.name || 'Custom Node';
    providerMenuItems.push({
      id: node.id,
      name,
      icon: isAnthropic ? '🎭' : '🔌',
      group: 'Custom Provider Nodes',
      badge: count > 0 ? `${count} acct${count > 1 ? 's' : ''}` : (node.prefix || 'node'),
      badgeClass: 'node',
      search: `${node.id} ${name} ${node.prefix || ''} ${node.baseUrl || ''}`.toLowerCase()
    });
  });

  otherCatalogProviders.forEach((cat) => {
    const modelCount = Array.isArray(cat.defaultModels) ? cat.defaultModels.length : 0;
    providerMenuItems.push({
      id: cat.id,
      name: cat.name || cat.id,
      icon: cat.icon || '⚡',
      group: 'Official Catalog',
      badge: modelCount > 0 ? `${modelCount} models` : 'catalog',
      badgeClass: 'catalog',
      search: `${cat.id} ${cat.name || ''} ${cat.alias || ''} ${cat.desc || ''}`.toLowerCase()
    });
  });

  if (selectedProvider && !allKnownIds.has(selectedProvider)) {
    providerMenuItems.push({
      id: selectedProvider,
      name: selectedProvider,
      icon: '🔌',
      group: 'Other Provider',
      badge: 'custom',
      badgeClass: 'node',
      search: selectedProvider.toLowerCase()
    });
  }

  const sanitizeAlias = (raw) => {
    let clean = String(raw || '').trim();
    if (clean.startsWith('models/')) clean = clean.slice(7);
    if (clean.includes('/')) clean = clean.split('/').pop();
    return clean.toLowerCase().replace(/[^a-z0-9._-]/g, '-');
  };

  document.querySelector('#alias-modal-overlay')?.remove();

  const isEdit = Boolean(editAlias);
  const editRecord = isEdit ? publishedAliasRecords.find((record) => record?.alias === editAlias) : null;
  // If the stored record failed to load, saving must not blank its system prompt.
  const canEditPrompt = !isEdit || Boolean(editRecord);
  const initialCaps = Array.isArray(editCapabilities) ? editCapabilities : [];
  const capPresets = ['chat', 'vision', 'tools', 'reasoning', 'search', 'audio', 'image'];
  const initialActive = Number(editActive) !== 0 ? 1 : 0;

  const backdrop = document.createElement('div');
  backdrop.id = 'alias-modal-overlay';
  backdrop.className = 'modal-backdrop';
  backdrop.innerHTML = `
    <form class="alias-modal-card" data-create="aliases" role="dialog" aria-modal="true" aria-labelledby="alias-modal-title">
      <div class="alias-modal-head">
        <div style="min-width:0;">
          <div class="alias-modal-title-row">
            <span class="kicker" style="color:var(--lime);">Model routing</span>
            <span class="table-badge active">Alias-only public contract</span>
          </div>
          <h2 id="alias-modal-title">${isEdit ? `Edit Alias · ${escapeHtml(editAlias)}` : 'Publish New Model Alias'}</h2>
          <div class="alias-route-preview" id="alias-route-preview">
            <strong>${escapeHtml(editAlias || 'alias-id')}</strong>
            <span>&rarr;</span>
            <code>${escapeHtml(providerName(selectedProvider))}/${escapeHtml(selectedModel || '...')}</code>
          </div>
        </div>
        <button class="alias-modal-close" type="button" id="btn-close-alias-modal" aria-label="Close modal">&times;</button>
      </div>

      <div class="alias-modal-body">
        <div class="alias-modal-grid">
          <!-- LEFT COLUMN: Provider & Upstream Picker -->
          <div class="alias-modal-panel">
            <div class="alias-panel-head">
              <span class="kicker" style="color:var(--lime); font-size:12px;">1 · Upstream target</span>
              <span style="font-size:12px; color:var(--muted);">Private routing backend</span>
            </div>

            <div class="alias-field">
              <span class="alias-field-label">Provider</span>
              <input type="hidden" name="provider" id="alias-provider-input" value="${escapeHtml(selectedProvider)}" required />
              <div class="alias-combo" id="alias-provider-combo">
                <button type="button" class="alias-combo-trigger" id="alias-provider-trigger" aria-haspopup="listbox" aria-expanded="false"></button>
                <div class="alias-combo-menu" id="alias-provider-menu" hidden>
                  <div class="alias-combo-search-wrap">
                    <input type="text" class="alias-combo-search" id="alias-provider-search" placeholder="Search provider (antigravity, openai, claude...)" />
                  </div>
                  <div class="alias-combo-list" id="alias-provider-options" role="listbox"></div>
                </div>
              </div>
            </div>
            <div id="alias-provider-meta-hint" style="font-size:12px; color:var(--muted); font-family:var(--mono); display:flex; align-items:center; gap:6px; flex-wrap:wrap; margin-top:-4px;"></div>

            <div class="alias-field">
              <div class="alias-field-label">
                <span>Upstream Model</span>
                <span id="alias-model-count-badge" style="color:var(--dim);">Loading...</span>
              </div>
              <div class="alias-search-row">
                <input type="text" id="model-picker-search" class="alias-modal-input" placeholder="Search or type custom upstream model ID..." style="flex:1;" />
                <button type="button" class="secondary-button" id="btn-fetch-alias-models" style="height:33px; white-space:nowrap;" title="Fetch live models from upstream">↻ Fetch models</button>
              </div>
            </div>

            <div id="model-picker-container" class="alias-picker-list">
              <div style="padding:14px; color:var(--muted); font-size:12px;">Loading inventory...</div>
            </div>
            <input type="hidden" name="upstreamModel" id="target-model-input" value="${escapeHtml(selectedModel)}" required />
            <datalist id="alias-models-datalist"></datalist>
          </div>

          <!-- RIGHT COLUMN: Public Alias & Governance -->
          <div class="alias-modal-panel">
            <div class="alias-panel-head">
              <span class="kicker" style="color:var(--cyan); font-size:12px;">2 · Public alias &amp; policy</span>
              <span style="font-size:12px; color:var(--muted);">Client-facing ID</span>
            </div>

            <div class="alias-selected-pill">
              <div style="min-width:0;">
                <div style="font:600 12px var(--mono); color:var(--muted); letter-spacing:0.06em;">SELECTED UPSTREAM</div>
                <code id="selected-model-display" style="font-size:12px; color:var(--lime); font-weight:600; word-break:break-all;">${selectedModel ? escapeHtml(selectedModel) : 'Pick a model on the left'}</code>
              </div>
              <button type="button" class="model-test-btn" id="btn-test-picked-model" style="flex-shrink:0; display:${selectedModel ? 'inline-block' : 'none'};">Test Model</button>
            </div>

            <label class="alias-field">
              <span class="alias-field-label">
                <span>Public Alias ID</span>
                <span style="font-weight:400; color:var(--dim); text-transform:none;">no "/" allowed</span>
              </span>
              <input name="alias" id="alias-input" class="alias-modal-input" value="${escapeHtml(editAlias)}" placeholder="e.g. gemini-4-argon-high" ${isEdit ? 'readonly style="opacity:0.7; cursor:not-allowed;"' : 'required'} pattern="[^/\\s]+" />
            </label>
            <div id="alias-name-suggestions" style="display:flex; flex-wrap:wrap; gap:5px; margin-top:-4px;"></div>

            <div class="alias-field">
              <span class="alias-field-label">Visibility in /v1/models</span>
              <input type="hidden" name="isActive" id="alias-active-input" value="${initialActive}" />
              <div class="alias-segment" id="alias-state-segment">
                <button type="button" class="alias-segment-btn ${initialActive === 1 ? 'active' : ''}" data-active-choice="1">Published (Active)</button>
                <button type="button" class="alias-segment-btn ${initialActive === 0 ? 'active' : ''}" data-active-choice="0">Hidden (Draft)</button>
              </div>
            </div>

            <label class="alias-field">
              <span class="alias-field-label">Pin Specific Account (Optional)</span>
              <select name="connectionId" id="alias-connection-input" class="alias-modal-select">
                <option value="">Auto / strategy routing (any active account)</option>
                ${editConnectionID ? `<option value="${escapeHtml(editConnectionID)}" selected>${escapeHtml(editConnectionID)}</option>` : ''}
              </select>
              <input type="search" id="alias-connection-search" class="alias-modal-input" placeholder="Search accounts by name or key" aria-label="Search accounts to pin" hidden />
            </label>

            <div class="alias-field">
              <span class="alias-field-label">Capabilities (Admin Metadata)</span>
              <div class="alias-cap-chips" id="alias-cap-chips">
                ${capPresets.map((cap) => {
                  const activeCap = initialCaps.map((c) => String(c).toLowerCase()).includes(cap);
                  return `<button type="button" class="alias-cap-chip ${activeCap ? 'active' : ''}" data-cap-chip="${cap}">${cap}</button>`;
                }).join('')}
              </div>
              <input name="capabilities" id="alias-capabilities-input" class="alias-modal-input" value="${escapeHtml(initialCaps.join(', '))}" placeholder="chat, vision, tools" />
            </div>

            ${systemPromptFieldsMarkup(editRecord, { canEdit: canEditPrompt, placeholder: 'Write, paste, or drop a .md / .txt file. Added to every request that uses this alias.' })}
            ${isEdit ? '' : '<p class="alias-field-note">Administrator keys can use a new alias right away. For other keys, allow it in Account Types, Manage Models.</p>'}
          </div>
        </div>
      </div>

      <div class="alias-modal-footer">
        <p class="form-error" role="alert" style="margin:0; color:var(--danger-text); font-size:12px; flex:1;"></p>
        <div style="display:flex; gap:8px; flex-shrink:0;">
          <button class="cancel-button" type="button" id="btn-cancel-alias-form">Cancel</button>
          <button class="solid-button" type="submit">${isEdit ? 'Save Alias Mapping' : 'Publish Alias'}</button>
        </div>
      </div>
    </form>
  `;

  document.body.appendChild(backdrop);
  const form = backdrop.querySelector('[data-create="aliases"]');
  if (!form) return;

  const providerCombo = form.querySelector('#alias-provider-combo');
  const providerTrigger = form.querySelector('#alias-provider-trigger');
  const providerMenu = form.querySelector('#alias-provider-menu');
  const providerSearch = form.querySelector('#alias-provider-search');
  const providerOptionsList = form.querySelector('#alias-provider-options');

  const closeProviderMenu = () => {
    if (!providerMenu || providerMenu.hidden) return;
    providerMenu.hidden = true;
    providerTrigger?.setAttribute('aria-expanded', 'false');
    providerCombo?.classList.remove('open');
  };

  const closeHandler = () => {
    document.removeEventListener('keydown', onEscKey);
    document.removeEventListener('click', onDocClick);
    backdrop.remove();
  };
  const onEscKey = (e) => {
    if (e.key === 'Escape') {
      if (providerMenu && !providerMenu.hidden) {
        closeProviderMenu();
        return;
      }
      closeHandler();
    }
  };
  const onDocClick = (e) => {
    if (providerCombo && !providerCombo.contains(e.target)) {
      closeProviderMenu();
    }
  };
  document.addEventListener('keydown', onEscKey);
  document.addEventListener('click', onDocClick);
  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop) closeHandler();
  });
  form.querySelector('#btn-close-alias-modal')?.addEventListener('click', closeHandler);
  form.querySelector('#btn-cancel-alias-form')?.addEventListener('click', closeHandler);

  const providerSelect = form.querySelector('#alias-provider-input');
  const connectionSelect = form.querySelector('#alias-connection-input');
  const targetModelInput = form.querySelector('#target-model-input');
  const selectedModelDisplay = form.querySelector('#selected-model-display');
  const testPickedModelBtn = form.querySelector('#btn-test-picked-model');
  const aliasInput = form.querySelector('#alias-input');
  const activeHiddenInput = form.querySelector('#alias-active-input');
  const capabilitiesInput = form.querySelector('#alias-capabilities-input');
  const suggestionsBox = form.querySelector('#alias-name-suggestions');
  const pickerContainer = form.querySelector('#model-picker-container');
  const searchInput = form.querySelector('#model-picker-search');
  const fetchModelsBtn = form.querySelector('#btn-fetch-alias-models');
  const datalist = form.querySelector('#alias-models-datalist');
  const routePreview = form.querySelector('#alias-route-preview');
  const countBadge = form.querySelector('#alias-model-count-badge');

  const readSystemPrompt = bindSystemPromptFields(form);

  const syncRoutePreview = () => {
    if (!routePreview) return;
    const aliasName = String(aliasInput?.value || '').trim() || 'alias-id';
    const prov = String(providerSelect?.value || '').trim() || 'provider';
    const model = String(targetModelInput?.value || '').trim() || '...';
    routePreview.innerHTML = `<strong>${escapeHtml(aliasName)}</strong><span>&rarr;</span><code>${escapeHtml(prov === 'provider' ? prov : providerName(prov))}/${escapeHtml(model)}</code>`;
  };

  form.querySelectorAll('[data-active-choice]').forEach((btn) => {
    btn.onclick = () => {
      const val = btn.dataset.activeChoice === '0' ? '0' : '1';
      if (activeHiddenInput) activeHiddenInput.value = val;
      form.querySelectorAll('[data-active-choice]').forEach((b) => {
        b.classList.toggle('active', b.dataset.activeChoice === val);
      });
    };
  });

  const syncCapChipsFromInput = () => {
    const activeSet = new Set(String(capabilitiesInput?.value || '').split(',').map((s) => s.trim().toLowerCase()).filter(Boolean));
    form.querySelectorAll('[data-cap-chip]').forEach((chip) => {
      chip.classList.toggle('active', activeSet.has(chip.dataset.capChip));
    });
  };
  form.querySelectorAll('[data-cap-chip]').forEach((chip) => {
    chip.onclick = () => {
      const name = chip.dataset.capChip;
      const list = String(capabilitiesInput?.value || '').split(',').map((s) => s.trim()).filter(Boolean);
      const lower = list.map((s) => s.toLowerCase());
      const idx = lower.indexOf(name);
      if (idx >= 0) list.splice(idx, 1);
      else list.push(name);
      if (capabilitiesInput) capabilitiesInput.value = list.join(', ');
      syncCapChipsFromInput();
    };
  });
  capabilitiesInput?.addEventListener('input', syncCapChipsFromInput);
  aliasInput?.addEventListener('input', syncRoutePreview);

  const updateProviderHint = (provId) => {
    const hintEl = form.querySelector('#alias-provider-meta-hint');
    if (!hintEl) return;
    const node = customNodes.find((n) => n.id === provId);
    if (node) {
      const acctCount = accountCount(node.id);
      hintEl.innerHTML = `
        <span style="color:var(--lime); font-weight:600;">Custom Node: ${escapeHtml(node.name || 'node')}</span>
        <span style="color:var(--line);">&bull;</span>
        <span>${escapeHtml(node.baseUrl || 'internal')}</span>
        ${acctCount > 0 ? `<span style="color:var(--line);">&bull;</span><span class="ui-text-accent">${acctCount} account${acctCount > 1 ? 's' : ''}</span>` : ''}
      `;
      return;
    }
    const cat = (typeof KNOWN_PROVIDER_CATALOG !== 'undefined') ? KNOWN_PROVIDER_CATALOG.find((p) => p.id === provId) : null;
    if (cat) {
      const acctCount = accountCount(provId);
      hintEl.innerHTML = `
        <span style="color:var(--text-bright); font-weight:600;">${cat.icon || '⚡'} ${escapeHtml(cat.name)}</span>
        ${acctCount > 0 ? `<span style="color:var(--line);">&bull;</span><span class="ui-text-accent">${acctCount} account${acctCount > 1 ? 's' : ''}</span>` : ''}
      `;
      return;
    }
    hintEl.innerHTML = `<span>Provider: <code style="color:var(--text-bright);">${escapeHtml(provId)}</code></span>`;
  };

  updateProviderHint(selectedProvider);

  let loadedModels = [];
  let autoFilledAlias = '';

  const updateSuggestions = (modelId) => {
    if (!modelId || isEdit) {
      suggestionsBox.innerHTML = '';
      return;
    }
    const clean = sanitizeAlias(modelId);
    const suggestions = Array.from(new Set([clean, `fast-${clean}`, `smart-${clean}`]));
    suggestionsBox.innerHTML = `
      <span style="font-size:12px; color:var(--muted); margin-right:2px; align-self:center;">Quick fill:</span>
      ${suggestions.map((s) => `
        <button type="button" class="alias-cap-chip" data-suggest-alias="${escapeHtml(s)}">${escapeHtml(s)}</button>
      `).join('')}
    `;
    suggestionsBox.querySelectorAll('[data-suggest-alias]').forEach((btn) => {
      btn.onclick = () => {
        aliasInput.value = btn.dataset.suggestAlias;
        autoFilledAlias = btn.dataset.suggestAlias;
        syncRoutePreview();
      };
    });
  };

  const pickModel = (modelId) => {
    targetModelInput.value = modelId;
    selectedModelDisplay.textContent = modelId;
    testPickedModelBtn.style.display = 'inline-block';
    testPickedModelBtn.className = 'model-test-btn';
    testPickedModelBtn.textContent = 'Test Model';

    if (!isEdit && (!aliasInput.value || aliasInput.value === autoFilledAlias)) {
      const clean = sanitizeAlias(modelId);
      aliasInput.value = clean;
      autoFilledAlias = clean;
    }
    updateSuggestions(modelId);
    syncRoutePreview();

    pickerContainer.querySelectorAll('.alias-pick-row').forEach((card) => {
      card.classList.toggle('selected', card.dataset.modelId === modelId);
    });
  };

  const renderPickerCards = (filter = '') => {
    const q = filter.trim().toLowerCase();
    const filtered = q ? loadedModels.filter((m) => m.toLowerCase().includes(q)) : loadedModels;
    if (countBadge) countBadge.textContent = `${filtered.length} / ${loadedModels.length} models`;
    const exactMatch = loadedModels.some((m) => m.toLowerCase() === q);
    const customCardHtml = (q && !exactMatch) ? `
      <div class="alias-pick-row custom-model-option" data-model-id="${escapeHtml(filter.trim())}" style="border-style:dashed; border-color:var(--accent); background:var(--accent-dim);">
        <div class="ui-row" style="min-width:0;">
          <code class="ui-text-accent" style="font-size:12px; font-family:var(--mono);">${escapeHtml(filter.trim())}</code>
          <span class="table-badge" style="background:var(--accent); color:var(--on-accent); border-color:var(--accent);">Custom input</span>
        </div>
        <span class="ui-text-accent" style="font-size:12px; font-weight:600;">Use &rarr;</span>
      </div>
    ` : '';

    if (filtered.length === 0) {
      if (customCardHtml) {
        pickerContainer.innerHTML = customCardHtml;
        pickerContainer.querySelectorAll('.alias-pick-row').forEach((card) => {
          card.onclick = () => pickModel(card.dataset.modelId);
        });
        return;
      }
      pickerContainer.innerHTML = `<div style="padding:14px; color:var(--muted); font-size:12px; text-align:center;">No models match "${escapeHtml(filter)}".</div>`;
      return;
    }

    const currentPicked = targetModelInput.value;
    pickerContainer.innerHTML = customCardHtml + filtered.map((modelId) => {
      const isSelected = modelId === currentPicked;
      const matchingRecord = publishedAliasRecords.find((r) => r && r.upstreamModel === modelId && String(r.provider || '').toLowerCase() === providerSelect.value.toLowerCase());
      return `
        <div class="alias-pick-row ${isSelected ? 'selected' : ''}" data-model-id="${escapeHtml(modelId)}">
          <div style="display:flex; align-items:center; gap:6px; min-width:0; overflow:hidden;">
            <code style="font-size:12px; color:${isSelected ? 'var(--lime)' : 'var(--text-bright)'}; font-family:var(--mono); white-space:nowrap; overflow:hidden; text-overflow:ellipsis;">${escapeHtml(modelId)}</code>
            ${matchingRecord ? `<span class="table-badge active">Aliased</span>` : `<span class="table-badge">New</span>`}
          </div>
          <div style="display:flex; align-items:center; gap:4px;" onclick="event.stopPropagation();">
            <button type="button" class="model-test-btn" data-test-picker-model="${escapeHtml(modelId)}">Test</button>
          </div>
        </div>
      `;
    }).join('');

    pickerContainer.querySelectorAll('.alias-pick-row').forEach((card) => {
      card.onclick = () => pickModel(card.dataset.modelId);
    });

    pickerContainer.querySelectorAll('[data-test-picker-model]').forEach((btn) => {
      btn.onclick = async (e) => {
        e.stopPropagation();
        const testM = btn.dataset.testPickerModel;
        const currentProv = providerSelect.value;
        btn.className = 'model-test-btn testing';
        btn.textContent = '...';
        const start = Date.now();
        try {
          const res = await fetch(`${apiBase}/api/providers/${encodeURIComponent(currentProv)}/test-model`, {
            method: 'POST',
            headers: { ...getHeaders(), 'Content-Type': 'application/json' },
            body: JSON.stringify({ model: testM, prompt: 'ping' })
          });
          const data = await res.json().catch(() => ({}));
          if (res.ok && data.status === 'ok') {
            btn.className = 'model-test-btn ok';
            btn.textContent = `OK (${data.latencyMs || Date.now() - start}ms)`;
          } else {
            btn.className = 'model-test-btn error';
            btn.textContent = data.statusCode ? `Err:${data.statusCode}` : 'Err';
            btn.title = data.error || data.message || res.statusText;
          }
        } catch {
          btn.className = 'model-test-btn error';
          btn.textContent = 'Err';
        }
      };
    });
  };

  const loadProviderModels = async (prov, forceLive = false) => {
    const node = customNodes.find((n) => n.id === prov);
    const friendlyName = node ? (node.name || node.prefix || prov) : prov;
    pickerContainer.innerHTML = `<div style="padding:14px; color:var(--muted); font-size:12px; text-align:center;"><span class="spinner-icon"></span> Loading models for <strong>${escapeHtml(friendlyName)}</strong>...</div>`;
    if (fetchModelsBtn) {
      fetchModelsBtn.disabled = true;
      fetchModelsBtn.textContent = 'Fetching...';
    }
    try {
      const suffix = forceLive ? '' : '?cached=1';
      const payload = await request(`/api/providers/${encodeURIComponent(prov)}/models${suffix}`);
      const rawList = payload.models || payload.data || [];
      loadedModels = rawList.map((m) => typeof m === 'string' ? m : (m.id || m.name || '')).filter(Boolean);
      datalist.innerHTML = loadedModels.map((m) => `<option value="${escapeHtml(m)}"></option>`).join('');
      renderPickerCards(searchInput.value);

      if (targetModelInput.value && loadedModels.includes(targetModelInput.value)) {
        pickModel(targetModelInput.value);
      } else if (!targetModelInput.value && loadedModels.length > 0 && !isEdit) {
        pickModel(loadedModels[0]);
      } else {
        updateSuggestions(targetModelInput.value);
        syncRoutePreview();
      }
    } catch (err) {
      pickerContainer.innerHTML = `<div style="padding:12px; color:var(--danger-text); font-size:12px;">Failed to load models: ${escapeHtml(err.message)}</div>`;
    } finally {
      if (fetchModelsBtn) {
        fetchModelsBtn.disabled = false;
        fetchModelsBtn.textContent = '↻ Fetch models';
      }
    }
  };

  searchInput.oninput = () => renderPickerCards(searchInput.value);

  const syncProviderTrigger = (provId) => {
    if (!providerTrigger) return;
    const item = providerMenuItems.find((entry) => entry.id === provId) || {
      id: provId,
      name: provId,
      icon: '🔌',
      badge: 'provider',
      badgeClass: 'catalog'
    };
    providerTrigger.innerHTML = `
      <span class="alias-combo-val">
        <span class="alias-combo-icon">${renderProviderIcon(item.id, item.icon)}</span>
        <span class="alias-combo-name">${escapeHtml(item.name)}</span>
        ${/-compatible-/.test(item.id) ? '' : `<code class="alias-combo-id">${escapeHtml(item.id)}</code>`}
      </span>
      <span class="alias-combo-right">
        <span class="alias-combo-badge ${escapeHtml(item.badgeClass)}">${escapeHtml(item.badge)}</span>
        <span class="alias-combo-caret">&#9662;</span>
      </span>
    `;
  };

  // Large providers show the first page of accounts plus a search field.
  const connectionSearch = form.querySelector('#alias-connection-search');
  let accountsRequest = 0;
  const loadPinnableAccounts = async (prov) => {
    if (!connectionSelect) return;
    accountsRequest += 1;
    const startedAt = accountsRequest;
    const query = connectionSearch?.value || '';
    const payload = await fetchAccountPage(prov, { connQuery: query, connStatus: 'all' }).catch(() => ({ items: [], total: 0 }));
    if (startedAt !== accountsRequest) return;
    const pinned = connectionSelect.value;
    const pinnedLabel = connectionSelect.selectedOptions[0]?.textContent;
    const items = payload.items.map((conn) => [conn.id, conn.name]);
    if (pinned && !items.some(([id]) => id === pinned)) items.unshift([pinned, pinnedLabel || pinned]);
    connectionSelect.innerHTML = '<option value="">Auto / strategy routing (any active account)</option>'
      + items.map(([id, name]) => `<option value="${escapeHtml(id)}" ${id === pinned ? 'selected' : ''}>${escapeHtml(name)}</option>`).join('');
    if (connectionSearch) connectionSearch.hidden = payload.total <= ACCOUNT_PAGE_SIZE;
  };
  if (connectionSearch) {
    let timer = 0;
    connectionSearch.oninput = () => { clearTimeout(timer); timer = setTimeout(() => loadPinnableAccounts(providerSelect?.value || selectedProvider), 250); };
  }
  loadPinnableAccounts(selectedProvider);

  const applyProviderSelection = (prov) => {
    if (providerSelect) providerSelect.value = prov;
    syncProviderTrigger(prov);
    updateProviderHint(prov);
    if (connectionSelect) connectionSelect.value = '';
    if (connectionSearch) connectionSearch.value = '';
    loadPinnableAccounts(prov);
    targetModelInput.value = '';
    selectedModelDisplay.textContent = 'Pick a model on the left';
    testPickedModelBtn.style.display = 'none';
    if (!isEdit) aliasInput.value = '';
    suggestionsBox.innerHTML = '';
    syncRoutePreview();
    loadProviderModels(prov);
  };

  const renderProviderMenuOptions = (query = '') => {
    if (!providerOptionsList) return;
    const q = query.trim().toLowerCase();
    const filtered = q ? providerMenuItems.filter((item) => item.search.includes(q)) : providerMenuItems;
    if (filtered.length === 0) {
      providerOptionsList.innerHTML = `<div class="alias-combo-empty">No providers match "${escapeHtml(query)}".</div>`;
      return;
    }
    const groups = [];
    const groupMap = new Map();
    filtered.forEach((item) => {
      if (!groupMap.has(item.group)) {
        const list = [];
        groupMap.set(item.group, list);
        groups.push([item.group, list]);
      }
      groupMap.get(item.group).push(item);
    });
    const currentProv = providerSelect?.value || '';
    providerOptionsList.innerHTML = groups.map(([groupName, items]) => `
      <div class="alias-combo-group">${escapeHtml(groupName)}</div>
      ${items.map((item) => {
        const isCurrent = item.id === currentProv;
        return `
          <button type="button" class="alias-combo-opt ${isCurrent ? 'selected' : ''}" data-pick-provider="${escapeHtml(item.id)}" role="option" aria-selected="${isCurrent ? 'true' : 'false'}">
            <span class="alias-combo-val">
              <span class="alias-combo-icon">${renderProviderIcon(item.id, item.icon)}</span>
              <span class="alias-combo-name">${escapeHtml(item.name)}</span>
              ${/-compatible-/.test(item.id) ? '' : `<code class="alias-combo-id">${escapeHtml(item.id)}</code>`}
            </span>
            <span class="alias-combo-right">
              <span class="alias-combo-badge ${escapeHtml(item.badgeClass)}">${escapeHtml(item.badge)}</span>
              ${isCurrent ? '<span class="alias-combo-check">&#10003;</span>' : ''}
            </span>
          </button>
        `;
      }).join('')}
    `).join('');
    providerOptionsList.querySelectorAll('[data-pick-provider]').forEach((optBtn) => {
      optBtn.onclick = () => {
        const nextProv = optBtn.dataset.pickProvider;
        closeProviderMenu();
        if (nextProv && nextProv !== providerSelect?.value) {
          applyProviderSelection(nextProv);
        }
      };
    });
  };

  syncProviderTrigger(selectedProvider);

  providerTrigger?.addEventListener('click', (e) => {
    e.stopPropagation();
    if (!providerMenu) return;
    const willOpen = providerMenu.hidden;
    if (willOpen) {
      providerMenu.hidden = false;
      providerTrigger.setAttribute('aria-expanded', 'true');
      providerCombo?.classList.add('open');
      if (providerSearch) providerSearch.value = '';
      renderProviderMenuOptions('');
      setTimeout(() => providerSearch?.focus(), 0);
    } else {
      closeProviderMenu();
    }
  });

  providerSearch?.addEventListener('input', () => {
    renderProviderMenuOptions(providerSearch.value);
  });
  providerSearch?.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      const firstOpt = providerOptionsList?.querySelector('[data-pick-provider]');
      if (firstOpt) firstOpt.click();
    }
  });

  fetchModelsBtn.onclick = () => loadProviderModels(providerSelect.value, true);

  testPickedModelBtn.onclick = async () => {
    const model = targetModelInput.value;
    const prov = providerSelect.value;
    if (!model || !prov) return;
    testPickedModelBtn.className = 'model-test-btn testing';
    testPickedModelBtn.textContent = 'Testing...';
    const start = Date.now();
    try {
      const res = await fetch(`${apiBase}/api/providers/${encodeURIComponent(prov)}/test-model`, {
        method: 'POST',
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ model, prompt: 'ping' })
      });
      const data = await res.json().catch(() => ({}));
      if (res.ok && data.status === 'ok') {
        testPickedModelBtn.className = 'model-test-btn ok';
        testPickedModelBtn.textContent = `OK (${data.latencyMs || Date.now() - start}ms)`;
        testPickedModelBtn.title = data.reply ? `Reply: ${data.reply}` : 'Model responded successfully';
      } else {
        testPickedModelBtn.className = 'model-test-btn error';
        testPickedModelBtn.textContent = data.statusCode ? `Err: ${data.statusCode}` : `Err: ${res.status}`;
        testPickedModelBtn.title = data.error || data.message || res.statusText;
      }
    } catch {
      testPickedModelBtn.className = 'model-test-btn error';
      testPickedModelBtn.textContent = 'Net Err';
    }
  };

  loadProviderModels(selectedProvider);

  form.onsubmit = async (event) => {
    event.preventDefault();
    const submitBtn = form.querySelector('button[type="submit"]');
    submitBtn.disabled = true;
    const origText = submitBtn.innerHTML;
    submitBtn.innerHTML = '<span class="spinner-icon"></span> Saving...';
    form.querySelector('.form-error').textContent = '';
    try {
      const values = Object.fromEntries(new FormData(form).entries());
      const alias = values.alias.trim();
      const prov = values.provider.trim();
      const upstream = values.upstreamModel.trim();
      if (!upstream) throw new Error('Please select an upstream model ID');
      if (!alias) throw new Error('Please enter a public alias ID');

      const endpoint = isEdit ? `/api/model-aliases/${encodeURIComponent(alias)}` : '/api/model-aliases';
      const response = await fetch(`${apiBase}${endpoint}`, {
        method: isEdit ? 'PUT' : 'POST',
        headers: { ...getHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({
          alias,
          target: `${prov}/${upstream}`,
          provider: prov,
          upstreamModel: upstream,
          connectionId: values.connectionId || null,
          capabilities: values.capabilities.split(',').map((item) => item.trim()).filter(Boolean),
          isActive: Number(values.isActive),
          ...readSystemPrompt()
        })
      });
      const payload = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(payload.error || `${response.status} ${response.statusText}`);
      showToast(`Alias "${alias}" ${isEdit ? 'updated' : 'published'} successfully!`, 'success');
      closeHandler();
      if (window.location.hash.startsWith('#provider/')) {
        await renderProviderDetail(window.location.hash.slice('#provider/'.length));
      } else {
        await renderView('aliases');
      }
    } catch (error) {
      form.querySelector('.form-error').textContent = error.message;
    } finally {
      if (document.body.contains(form)) {
        submitBtn.disabled = false;
        submitBtn.innerHTML = origText;
      }
    }
  };
}

function bindAliasDeckActions() {
  const searchInput = document.querySelector('#alias-search-input');
  if (searchInput) {
    searchInput.oninput = () => {
      aliasSearchQuery = searchInput.value;
      aliasCurrentPage = 1;
      clearTimeout(searchInput._serverSearchTimer);
      searchInput._serverSearchTimer = setTimeout(() => renderView('aliases'), 300);
    };
  }

  document.querySelectorAll('[data-filter-prov]').forEach((chip) => {
    chip.onclick = () => {
      aliasProviderFilter = chip.dataset.filterProv;
      aliasCurrentPage = 1;
      renderView('aliases');
    };
  });

  const pageSizeSelect = document.querySelector('#alias-page-size-select');
  if (pageSizeSelect) {
    pageSizeSelect.onchange = () => {
      aliasPageSize = Number(pageSizeSelect.value) || 25;
      aliasCurrentPage = 1;
      renderView('aliases', { keepContent: true, anchorEl: pageSizeSelect, anchorSelector: '.aliases-pagination-bar' });
    };
  }

  const prevBtn = document.querySelector('#btn-alias-prev');
  if (prevBtn) {
    prevBtn.onclick = () => {
      if (aliasCurrentPage > 1) {
        aliasCurrentPage--;
        renderView('aliases', { keepContent: true, anchorEl: prevBtn, anchorSelector: '.aliases-pagination-bar' });
      }
    };
  }

  const nextBtn = document.querySelector('#btn-alias-next');
  if (nextBtn) {
    nextBtn.onclick = () => {
      aliasCurrentPage++;
      renderView('aliases', { keepContent: true, anchorEl: nextBtn, anchorSelector: '.aliases-pagination-bar' });
    };
  }

  const syncSelectionToolbar = () => {
    const checkboxes = Array.from(document.querySelectorAll('.alias-row-checkbox'));
    const selectAllEl = document.querySelector('#alias-select-all');
    const delSelBtn = document.querySelector('#btn-delete-selected-aliases');
    const delCountEl = document.querySelector('#selected-alias-count');
    if (delCountEl) delCountEl.textContent = String(selectedAliases.size);
    if (delSelBtn) delSelBtn.style.display = selectedAliases.size > 0 ? 'inline-flex' : 'none';
    if (selectAllEl) {
      const checkedOnPage = checkboxes.filter((cb) => cb.checked).length;
      selectAllEl.checked = checkboxes.length > 0 && checkedOnPage === checkboxes.length;
      selectAllEl.indeterminate = checkedOnPage > 0 && checkedOnPage < checkboxes.length;
    }
  };

  const selectAllEl = document.querySelector('#alias-select-all');
  if (selectAllEl) {
    syncSelectionToolbar();
    selectAllEl.onchange = () => {
      document.querySelectorAll('.alias-row-checkbox').forEach((cb) => {
        cb.checked = selectAllEl.checked;
        const alias = cb.dataset.selectAlias;
        if (!alias) return;
        if (selectAllEl.checked) selectedAliases.add(alias);
        else selectedAliases.delete(alias);
      });
      syncSelectionToolbar();
    };
  }

  document.querySelectorAll('.alias-row-checkbox').forEach((cb) => {
    cb.onchange = () => {
      const alias = cb.dataset.selectAlias;
      if (!alias) return;
      if (cb.checked) selectedAliases.add(alias);
      else selectedAliases.delete(alias);
      syncSelectionToolbar();
    };
  });

  const delSelectedBtn = document.querySelector('#btn-delete-selected-aliases');
  if (delSelectedBtn) {
    delSelectedBtn.onclick = async () => {
      const aliases = Array.from(selectedAliases);
      if (aliases.length === 0) return;
      const confirmed = await showConfirmModal({
        title: 'Delete Selected Model Aliases',
        kicker: 'Bulk delete',
        message: `Are you sure you want to delete ${aliases.length} selected model alias(es)? Clients using those aliases will immediately receive 403/404 until republished.`,
        confirmText: `Delete Selected (${aliases.length})`,
        danger: true
      });
      if (!confirmed) return;
      delSelectedBtn.disabled = true;
      delSelectedBtn.textContent = 'Deleting...';
      try {
        const res = await fetch(`${apiBase}/api/model-aliases/bulk-delete`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ aliases })
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);
        selectedAliases.clear();
        showToast(`Deleted ${data.deleted ?? aliases.length} selected alias(es)`, 'success');
        await renderView('aliases');
      } catch (err) {
        showToast(`Bulk delete failed: ${err.message}`, 'error');
        delSelectedBtn.disabled = false;
        syncSelectionToolbar();
      }
    };
  }

  // Clear all aliases batch button
  const clearAllBtn = document.querySelector('#btn-clear-all-aliases');
  if (clearAllBtn) {
    clearAllBtn.onclick = async () => {
      const totalCount = Number(cachedAliasesPayload?.totalAll ?? cachedAliasesPayload?.total ?? Object.keys(cachedAliasesPayload.aliases || {}).length);
      if (totalCount === 0) return;
      const confirmed = await showConfirmModal({
        title: 'Delete All Model Aliases',
        kicker: 'Disciplined prefix routing',
        message: `Are you sure you want to delete all ${totalCount} published model aliases? Client model discovery will become empty and raw provider models will remain unavailable.`,
        confirmText: 'Delete All Aliases',
        danger: true
      });
      if (!confirmed) return;
      clearAllBtn.disabled = true;
      clearAllBtn.innerHTML = '<span class="spinner-icon"></span> Deleting...';
      try {
        const res = await fetch(`${apiBase}/api/model-aliases/bulk-delete`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ deleteAll: true })
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);
        selectedAliases.clear();
        showToast(`All ${data.deleted ?? totalCount} aliases deleted successfully!`, 'success');
        cachedAliasesPayload = { aliases: {}, records: [] };
        aliasCurrentPage = 1;
        await renderView('aliases');
      } catch (err) {
        showToast(`Failed to clear aliases: ${err.message}`, 'error');
      }
    };
  }
  document.querySelectorAll('[data-edit-alias]').forEach((btn) => {
    btn.onclick = () => {
      const alias = btn.dataset.editAlias;
      const target = btn.dataset.target;
      let capabilities = [];
      try { capabilities = JSON.parse(btn.dataset.capabilities || '[]'); } catch {}
      openCreateAliasModal(alias, target, Number(btn.dataset.active) || 0, btn.dataset.connectionId || '', capabilities);
    };
  });

  // Delete alias
  document.querySelectorAll('[data-delete-alias]').forEach((btn) => {
    btn.onclick = async () => {
      const alias = btn.dataset.deleteAlias;
      const confirmed = await showConfirmModal({
        title: 'Delete Model Alias',
        kicker: 'Delete alias',
        message: `Are you sure you want to delete client model alias "${alias}"?`,
        confirmText: 'Delete Alias',
        danger: true
      });
      if (!confirmed) return;
      try {
        const res = await fetch(`${apiBase}/api/model-aliases/${encodeURIComponent(alias)}`, {
          method: 'DELETE',
          headers: getHeaders()
        });
        const data = await res.json().catch(() => ({}));
        if (!res.ok) throw new Error(data.error || `${res.status} ${res.statusText}`);
        selectedAliases.delete(alias);
        showToast(`Alias "${alias}" deleted`, 'info');
        await renderView('aliases');
      } catch (err) {
        showToast(`Failed to delete alias: ${err.message}`, 'error');
      }
    };
  });
  // Test live alias
  document.querySelectorAll('[data-copy-text]').forEach((btn) => {
    btn.onclick = async () => {
      try {
        await copyText(btn.dataset.copyText);
        showToast(`Copied ${btn.dataset.copyText}`, 'success');
      } catch (err) {
        showToast(`Copy failed: ${err.message}`, 'error');
      }
    };
  });
  document.querySelectorAll('[data-test-alias]').forEach((btn) => {
    btn.onclick = async () => {
      const alias = btn.dataset.testAlias;
      btn.className = 'secondary-button model-test-btn testing';
      btn.textContent = 'Testing';
      const start = Date.now();
      try {
        const res = await fetch(`${apiBase}/api/model-aliases/${encodeURIComponent(alias)}/test?live=true`, {
          method: 'POST',
          headers: getHeaders()
        });
        const latency = Date.now() - start;
        const data = await res.json().catch(() => ({}));
        if (res.ok && data.status === 'ok') {
          btn.className = 'secondary-button model-test-btn ok';
          btn.textContent = `OK (${data.latencyMs || latency}ms)`;
          btn.title = data.reply ? `Reply: ${data.reply}` : (data.message || 'Alias tested live');
        } else {
          btn.className = 'secondary-button model-test-btn error';
          btn.textContent = data.statusCode ? `Error ${data.statusCode}` : `Error ${res.status}`;
          btn.title = data.error || data.message || res.statusText;
        }
      } catch (err) {
        btn.className = 'secondary-button model-test-btn error';
        btn.textContent = 'No reply';
        btn.title = err.message;
      }
    };
  });
}
function openCreateKeyModal() {
  request('/api/admin/account-types')
    .catch(() => ({ accountTypes: [] }))
    .then((typesPayload) => {
      const newItem = { name: '', isActive: 1, accountTypeId: 'administrator', restrictions: '{}' };
      let isSaving = false;
      const { close } = mountModalBackdrop(
        'key-policy-modal-overlay',
        keyPolicyForm(newItem, true, typesPayload.accountTypes || []),
        () => !isSaving
      );
      setupPolicyBuilderInteractions(newItem, true, close, (busy) => { isSaving = busy; });
    });
}

async function waitForVercelDeployJob(jobId, statusContainer) {
  const render = (job) => {
    const done = Number(job.completed || 0) + Number(job.failed || 0);
    const total = Math.max(Number(job.total || 1), 1);
    const percent = Math.min(100, Math.round((done / total) * 100));
    statusContainer.innerHTML = `
      <div class="deploy-status-box deploy-progress-box">
        <div class="deploy-progress-head"><strong>Vercel ${escapeHtml(job.status || 'running')}</strong><span>${done} / ${total}</span></div>
        <div class="deploy-progress-track"><div class="deploy-progress-fill" style="width:${percent}%;"></div></div>
        <small>${escapeHtml(job.currentProject || 'Preparing next project')} ${job.failed ? `· ${job.failed} failed` : ''}</small>
      </div>
    `;
  };

  const deadline = Date.now() + 30 * 60 * 1000;
  while (Date.now() < deadline) {
    const response = await fetch(`${apiBase}/api/proxy-pools/vercel-deploy/jobs/${encodeURIComponent(jobId)}`, { headers: getHeaders() });
    const job = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(job.error?.message || job.error || 'Unable to read deployment job');
    render(job);
    if (job.status === 'completed') return;
    if (job.status === 'failed' || job.status === 'cancelled') {
      throw new Error(job.lastError || `Vercel deployment job ${job.status}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
  throw new Error('Vercel deployment job timed out after 30 minutes');
}

function bindDeployButtons() {
  document.querySelectorAll('[data-deploy]').forEach((button) => {
    button.onclick = () => {
      const type = button.dataset.deploy;

      const metaByType = {
        custom: {
          kicker: 'New custom proxy (HTTP / socks5)',
          title: 'Add Custom Proxy Pool',
          submitLabel: 'Save Proxy Pool',
          fieldsHtml: `
            <label>Proxy Pool Name<input name="name" placeholder="e.g. US Residential Proxy" required /></label>
            <label>Proxy URL<input name="proxyUrl" placeholder="http://user:pass@host:port or socks5://127.0.0.1:1080" required /></label>
            <label>Bypass Domains (No Proxy)<input name="noProxy" placeholder="localhost, 127.0.0.1 (optional)" /></label>
          `,
        },
        cloudflare: {
          kicker: 'Cloudflare Workers relay deploy',
          title: 'Deploy Cloudflare Worker Relay',
          submitLabel: 'Deploy to Cloudflare',
          fieldsHtml: `
            <label>Cloudflare Account ID<input name="accountId" placeholder="32-character hexadecimal Account ID" required /></label>
            <label>Cloudflare API Token<input name="apiToken" type="password" placeholder="API Token with Workers Scripts:Edit permission" required /></label>
            <label>Worker Project Name<input name="projectName" placeholder="relay-worker-1 (optional)" /></label>
          `,
        },
        deno: {
          kicker: 'Deno deploy relay',
          title: 'Deploy Deno Relay',
          submitLabel: 'Deploy to Deno',
          fieldsHtml: `
            <label>Deno Access Token<input name="apiToken" type="password" placeholder="Deno Deploy Access Token" required /></label>
            <label>Project Name (Optional)<input name="projectName" placeholder="relay-deno-1" /></label>
          `,
        },
        vercel: {
          kicker: 'Vercel relay deploy',
          title: 'Deploy Vercel Relay',
          submitLabel: 'Deploy to Vercel',
          fieldsHtml: `
            <label>Vercel Token<input name="apiToken" type="password" placeholder="Vercel personal access token" required /></label>
            <div class="form-grid-2">
              <label>Project Name (Optional)<input name="projectName" placeholder="zyrouter-relay-1" /></label>
              <label>Deploy Mode
                <select name="mode" id="vercel-deploy-mode">
                  <option value="single">Single project</option>
                  <option value="bulk">Bulk projects</option>
                </select>
              </label>
            </div>
            <label>Function Region
              <select name="region">
                <option value="">Auto (spread across regions)</option>
                <option value="syd1">syd1 — Sydney</option>
                <option value="sin1">sin1 — Singapore</option>
                <option value="hnd1">hnd1 — Tokyo</option>
                <option value="kix1">kix1 — Osaka</option>
                <option value="icn1">icn1 — Seoul</option>
                <option value="hkg1">hkg1 — Hong Kong</option>
                <option value="bom1">bom1 — Mumbai</option>
                <option value="fra1">fra1 — Frankfurt</option>
                <option value="cdg1">cdg1 — Paris</option>
                <option value="lhr1">lhr1 — London</option>
                <option value="dub1">dub1 — Dublin</option>
                <option value="arn1">arn1 — Stockholm</option>
                <option value="gru1">gru1 — São Paulo</option>
                <option value="iad1">iad1 — Washington, D.C.</option>
                <option value="cle1">cle1 — Cleveland</option>
                <option value="sfo1">sfo1 — San Francisco</option>
                <option value="pdx1">pdx1 — Portland</option>
                <option value="yul1">yul1 — Montréal</option>
                <option value="cpt1">cpt1 — Cape Town</option>
              </select>
            </label>
            <div class="deploy-bulk-grid" id="vercel-bulk-fields" hidden>
              <div class="form-grid-2">
                <label>Project Count<input name="count" type="number" min="1" max="50" value="5" /></label>
                <label>Delay Mode
                  <select name="delayMode">
                    <option value="fixed">Fixed delay</option>
                    <option value="random">Random delay</option>
                  </select>
                </label>
              </div>
              <div class="form-grid-2">
                <label>Min Delay (sec)<input name="delayMinSeconds" type="number" min="0" max="3600" value="5" /></label>
                <label>Max Delay (sec)<input name="delayMaxSeconds" type="number" min="0" max="3600" value="10" /></label>
              </div>
            </div>
          `,
        },
      };

      const meta = metaByType[type];
      if (!meta) return;

      let isSubmitting = false;
      const modalHtml = `
        <div class="cyber-modal-card deploy-modal" role="dialog" aria-modal="true" aria-label="${escapeHtml(meta.title)}">
          <form class="deploy-form" style="display:flex; flex-direction:column; flex:1; min-height:0;">
            <div class="cyber-modal-head">
              <div>
                <span class="kicker">${escapeHtml(meta.kicker)}</span>
                <h3>${escapeHtml(meta.title)}</h3>
              </div>
              <button type="button" class="alias-modal-close" id="btn-close-deploy-modal" aria-label="Close">&times;</button>
            </div>
            <div class="cyber-modal-body">
              ${meta.fieldsHtml}
              <div class="deploy-status-container"></div>
              <p class="form-error" role="alert"></p>
            </div>
            <div class="cyber-modal-actions">
              <button class="cancel-button" type="button">Cancel</button>
              <button class="solid-button" type="submit">${escapeHtml(meta.submitLabel)}</button>
            </div>
          </form>
        </div>
      `;

      const { backdrop, close } = mountModalBackdrop('deploy-pool-modal-overlay', modalHtml, () => !isSubmitting);
      const form = backdrop.querySelector('form');
      if (!form) return;
      const cancelBtn = form.querySelector('.cancel-button');
      const closeBtn = form.querySelector('#btn-close-deploy-modal');
      const submitBtn = form.querySelector('button[type="submit"]');
      const statusContainer = form.querySelector('.deploy-status-container');
      const errEl = form.querySelector('.form-error');
      const modeSelect = form.querySelector('#vercel-deploy-mode');
      const bulkBox = form.querySelector('#vercel-bulk-fields');

      if (modeSelect && bulkBox) {
        const syncBulkVisibility = () => {
          bulkBox.hidden = modeSelect.value !== 'bulk';
        };
        syncBulkVisibility();
        modeSelect.addEventListener('change', syncBulkVisibility);
      }

      const handleSafeClose = () => {
        if (isSubmitting) return;
        close();
      };
      if (cancelBtn) cancelBtn.onclick = handleSafeClose;
      if (closeBtn) closeBtn.onclick = handleSafeClose;

      form.querySelector('input:not([type="hidden"])')?.focus();

      form.onsubmit = async (event) => {
        event.preventDefault();
        if (isSubmitting) return; // Anti-spam lock

        isSubmitting = true;
        // Read form values before disabling controls; disabled inputs are
        // intentionally omitted by FormData.
        const values = Object.fromEntries(new FormData(form).entries());
        submitBtn.disabled = true;
        cancelBtn.disabled = true;
        if (closeBtn) closeBtn.disabled = true;
        form.querySelectorAll('input, select').forEach((el) => { el.disabled = true; });
        errEl.textContent = '';

        const originalBtnHtml = submitBtn.innerHTML;
        const actionLabel = type === 'custom' ? 'Saving Proxy Pool' : `Deploying to ${type.toUpperCase()}`;
        submitBtn.innerHTML = `<span class="spinner-icon"></span> ${escapeHtml(actionLabel)}...`;

        statusContainer.innerHTML = `
          <div class="deploy-status-box">
            <span class="spinner-icon"></span>
            <span>${type === 'custom' ? 'Validating and saving proxy pool...' : `Provisioning and compiling serverless relay on <strong>${type.toUpperCase()}</strong>... Please wait (~5-15s).`}</span>
          </div>
        `;

        try {
          let endpoint = `/api/proxy-pools/${type}-deploy`;
          let bodyPayload = { ...values };
          if (type === 'vercel') {
            bodyPayload.vercelToken = values.apiToken || values.vercelToken || values.token || '';
            bodyPayload.apiToken = bodyPayload.vercelToken;
            if (values.mode === 'bulk') {
              endpoint = '/api/proxy-pools/vercel-deploy/jobs';
              bodyPayload = {
                vercelToken: bodyPayload.vercelToken,
                projectName: values.projectName || '',
                region: values.region || '',
                count: Math.min(Math.max(Number(values.count || 1), 1), 50),
                delayMode: values.delayMode === 'random' ? 'random' : 'fixed',
                delayMinSeconds: Math.max(Number(values.delayMinSeconds || 0), 0),
                delayMaxSeconds: Math.max(Number(values.delayMaxSeconds || values.delayMinSeconds || 0), 0)
              };
            }
          } else if (type === 'deno') {
            bodyPayload.denoToken = values.apiToken || values.denoToken || values.token || '';
            bodyPayload.apiToken = bodyPayload.denoToken;
          } else if (type === 'custom') {
            endpoint = '/api/proxy-pools';
            bodyPayload = { name: values.name, proxyUrl: values.proxyUrl, noProxy: values.noProxy, type: 'http', isActive: 1 };
          }
          let response = await fetch(`${apiBase}${endpoint}`, {
            method: 'POST',
            headers: { ...getHeaders(), 'Content-Type': 'application/json' },
            body: JSON.stringify(bodyPayload)
          });
          if (!response.ok && endpoint.startsWith('/api/')) {
            const fallbackEndpoint = endpoint.replace('/api/', '/');
            const altRes = await fetch(`${apiBase}${fallbackEndpoint}`, {
              method: 'POST',
              headers: { ...getHeaders(), 'Content-Type': 'application/json' },
              body: JSON.stringify(bodyPayload)
            }).catch(() => null);
            if (altRes && altRes.ok) response = altRes;
          }

          const resText = await response.text();
          let payload = {};
          try {
            payload = JSON.parse(resText);
          } catch {
            payload = { error: resText || `${response.status} ${response.statusText}` };
          }
          let errorMsg = '';
          if (payload) {
            if (typeof payload.error === 'string') errorMsg = payload.error;
            else if (payload.error && typeof payload.error.message === 'string') errorMsg = payload.error.message;
            else if (typeof payload.message === 'string') errorMsg = payload.message;
            else if (typeof payload.error === 'object') errorMsg = JSON.stringify(payload.error);
          }
          if (!errorMsg) errorMsg = resText || `${response.status} ${response.statusText}`;
          if (!response.ok) throw new Error(errorMsg);

          if (type === 'vercel' && endpoint.endsWith('/jobs')) {
            const jobId = payload.id || payload.jobId;
            if (!jobId) throw new Error('Vercel deployment job did not return an ID');
            await waitForVercelDeployJob(jobId, statusContainer);
          }

          isSubmitting = false;
          close();
          showToast(type === 'vercel' && endpoint.endsWith('/jobs') ? 'Bulk Vercel deployment completed.' : 'Proxy pool deployed and saved.', 'success');
          await renderView('pools');
        } catch (error) {
          isSubmitting = false;
          statusContainer.innerHTML = '';
          errEl.textContent = error.message;
          if (document.body.contains(form)) {
            submitBtn.disabled = false;
            submitBtn.innerHTML = originalBtnHtml;
            cancelBtn.disabled = false;
            if (closeBtn) closeBtn.disabled = false;
            form.querySelectorAll('input, select').forEach((el) => { el.disabled = false; });
          }
        }
      };
    };
  });
  // Individual Proxy Test Action with instant in-place DOM feedback
  document.querySelectorAll('[data-test-pool]').forEach((btn) => {
    btn.onclick = async () => {
      const poolId = btn.dataset.testPool;
      const statusBadge = document.querySelector(`#badge-status-${CSS.escape(poolId)}`);
      const activeBadge = document.querySelector(`#badge-active-${CSS.escape(poolId)}`);
      
      btn.disabled = true;
      const origText = btn.innerHTML;
      btn.innerHTML = '<span class="spinner-icon"></span> Testing...';
      if (statusBadge) {
        statusBadge.className = 'table-badge inactive';
        statusBadge.textContent = 'TESTING...';
      }

      try {
        const data = await request(`/api/proxy-pools/${encodeURIComponent(poolId)}/test`, { method: 'POST' });
        const poolItem = (cachedPoolsPayload.proxyPools || []).find(p => String(p.id) === String(poolId));
        if (data.ok) {
          if (poolItem) markPoolPassed(poolItem);
          if (statusBadge) {
            statusBadge.className = 'table-badge active';
            statusBadge.textContent = 'Passed';
          }
          if (activeBadge) {
            activeBadge.className = 'table-badge active';
            activeBadge.textContent = 'Active';
          }
          showToast(`Proxy test passed (${data.elapsedMs || 0}ms)`, 'success');
        } else {
          if (poolItem) { poolItem.testStatus = 'error'; }
          if (statusBadge) {
            statusBadge.className = 'table-badge error';
            statusBadge.textContent = 'Error';
          }
          showToast(`Proxy test failed: ${data.error || 'Connection error'}`, 'error');
        }
      } catch (err) {
        // The test did not run, so the proxy itself is not marked as failed.
        if (statusBadge) {
          statusBadge.className = 'table-badge inactive';
          statusBadge.textContent = 'Not tested';
        }
        showToast(`Proxy test error: ${err.message}`, 'error');
      } finally {
        btn.disabled = false;
        btn.innerHTML = origText;
      }
    };
  });

  const runPoolBatchHealthCheck = async (pools, triggerBtn, busyLabel = 'Health Checking...') => {
    if (!pools || pools.length === 0) return;
    const testAllBtnEl = document.querySelector('#btn-test-all-pools');
    const testSelBtnEl = document.querySelector('#btn-test-selected-pools');
    const origHtml = triggerBtn ? triggerBtn.innerHTML : '';
    if (testAllBtnEl) testAllBtnEl.disabled = true;
    if (testSelBtnEl) testSelBtnEl.disabled = true;
    if (triggerBtn) triggerBtn.innerHTML = `<span class="spinner-icon"></span> ${busyLabel}`;

    const progressWrap = document.querySelector('#pool-health-progress-wrap');
    const progressLabel = document.querySelector('#pool-health-progress-label');
    const progressStats = document.querySelector('#pool-health-progress-stats');
    const progressFill = document.querySelector('#pool-health-progress-fill');

    if (progressWrap) progressWrap.style.display = 'block';

    let passed = 0;
    let failed = 0;
    let untested = 0;
    let completed = 0;
    const total = pools.length;
    const chunkSize = 20; // the limit of one bulk-test request

    const updateProgress = () => {
      const pct = Math.round((completed / total) * 100);
      if (progressFill) progressFill.style.width = `${pct}%`;
      if (progressStats) progressStats.textContent = `${completed} / ${total} (${passed} passed, ${failed} failed${untested ? `, ${untested} not tested` : ''})`;
      if (progressLabel) progressLabel.textContent = `Testing proxies (${pct}%)...`;
    };
    updateProgress();

    const setBadge = (kind, id, tone, text) => {
      const badge = document.querySelector(`#badge-${kind}-${CSS.escape(id)}`);
      if (!badge) return;
      badge.className = `table-badge ${tone}`;
      badge.textContent = text;
    };
    const setBusy = (id, busy) => {
      const btn = document.querySelector(`#btn-test-pool-${CSS.escape(id)}`);
      if (!btn) return;
      btn.disabled = busy;
      btn.innerHTML = busy ? '<span class="spinner-icon"></span>' : 'Test';
    };
    let requestError = '';
    for (let start = 0; start < total; start += chunkSize) {
      const chunk = pools.slice(start, start + chunkSize);
      chunk.forEach((pool) => { setBusy(pool.id, true); setBadge('status', pool.id, 'inactive', 'TESTING...'); });
      let results = {};
      try {
        results = (await postJSON('/api/proxy-pools/bulk-test', { ids: chunk.map((pool) => String(pool.id)) })).results || {};
      } catch (err) {
        requestError = err.message;
      }
      chunk.forEach((pool) => {
        const result = results[pool.id];
        if (!result) {
          // The test did not run. Never mark the proxy as failed for that:
          // "Delete failed" would remove a working proxy.
          untested++;
          setBadge('status', pool.id, 'inactive', 'Not tested');
        } else if (result.ok) {
          passed++;
          markPoolPassed(pool);
          setBadge('status', pool.id, 'active', 'Passed');
          setBadge('active', pool.id, 'active', 'Active');
        } else {
          failed++;
          pool.testStatus = 'error';
          setBadge('status', pool.id, 'error', 'Error');
        }
        completed++;
        setBusy(pool.id, false);
      });
      updateProgress();
    }
    if (untested > 0) showToast(`${untested} proxies were not tested${requestError ? `: ${requestError}` : ''}`, 'error');
    showToast(`Health check complete: ${passed} passed, ${failed} failed`, passed > 0 ? 'success' : 'error');

    if (progressLabel) progressLabel.textContent = `✓ Health Check Finished (${passed} passed, ${failed} failed)`;
    setTimeout(() => {
      if (progressWrap) progressWrap.style.display = 'none';
    }, 4000);

    if (testAllBtnEl) testAllBtnEl.disabled = false;
    if (testSelBtnEl) testSelBtnEl.disabled = false;
    if (triggerBtn) triggerBtn.innerHTML = origHtml;

    content.innerHTML = renderPools();
    bindDeployButtons();
  };

  const deleteProxyPoolsByIds = async (poolIds) => {
    const responses = await postInChunks(poolIds, '/api/proxy-pools/bulk-delete', (part) => ({ ids: part }));
    const deletedIds = new Set(poolIds.map(String));
    deletedIds.forEach((id) => selectedPools.delete(id));
    if (cachedPoolsPayload && Array.isArray(cachedPoolsPayload.proxyPools)) {
      cachedPoolsPayload.proxyPools = cachedPoolsPayload.proxyPools.filter((p) => !deletedIds.has(String(p.id)));
    }
    return responses.reduce((total, res) => total + (res.deleted || 0), 0);
  };

  const testAllBtn = document.querySelector('#btn-test-all-pools');
  if (testAllBtn) {
    testAllBtn.onclick = () => runPoolBatchHealthCheck(cachedPoolsPayload.proxyPools || [], testAllBtn, 'Health Checking...');
  }

  const syncPoolSelectionToolbar = () => {
    const checkboxes = Array.from(document.querySelectorAll('.pool-row-checkbox'));
    const selectAllEl = document.querySelector('#pool-select-all');
    const delSelBtn = document.querySelector('#btn-delete-selected-pools');
    const testSelBtn = document.querySelector('#btn-test-selected-pools');
    const clearSelBtn = document.querySelector('#btn-clear-selected-pools');
    const delCountEl = document.querySelector('#selected-pool-count');
    const testCountEl = document.querySelector('#selected-pool-test-count');

    if (delCountEl) delCountEl.textContent = String(selectedPools.size);
    if (testCountEl) testCountEl.textContent = String(selectedPools.size);
    const display = selectedPools.size > 0 ? 'inline-flex' : 'none';
    if (delSelBtn) delSelBtn.style.display = display;
    if (testSelBtn) testSelBtn.style.display = display;
    if (clearSelBtn) clearSelBtn.style.display = display;

    if (selectAllEl) {
      const checkedOnPage = checkboxes.filter((cb) => cb.checked).length;
      selectAllEl.checked = checkboxes.length > 0 && checkedOnPage === checkboxes.length;
      selectAllEl.indeterminate = checkedOnPage > 0 && checkedOnPage < checkboxes.length;
    }
  };

  syncPoolSelectionToolbar();
  const selectAllEl = document.querySelector('#pool-select-all');
  if (selectAllEl) {
    selectAllEl.onchange = () => {
      document.querySelectorAll('.pool-row-checkbox').forEach((cb) => {
        cb.checked = selectAllEl.checked;
        const poolId = cb.dataset.selectPool;
        if (!poolId) return;
        if (selectAllEl.checked) selectedPools.add(String(poolId));
        else selectedPools.delete(String(poolId));
      });
      syncPoolSelectionToolbar();
    };
  }

  document.querySelectorAll('.pool-row-checkbox').forEach((cb) => {
    cb.onchange = () => {
      const poolId = cb.dataset.selectPool;
      if (!poolId) return;
      if (cb.checked) selectedPools.add(String(poolId));
      else selectedPools.delete(String(poolId));
      syncPoolSelectionToolbar();
    };
  });

  const selectFilteredBtn = document.querySelector('#btn-select-filtered-pools');
  if (selectFilteredBtn) {
    selectFilteredBtn.onclick = () => {
      const filteredPools = getFilteredProxyPools(cachedPoolsPayload.proxyPools || []);
      filteredPools.forEach((p) => selectedPools.add(String(p.id)));
      document.querySelectorAll('.pool-row-checkbox').forEach((cb) => {
        if (cb.dataset.selectPool && selectedPools.has(String(cb.dataset.selectPool))) {
          cb.checked = true;
        }
      });
      syncPoolSelectionToolbar();
      showToast(`Selected ${filteredPools.length} matching proxy pool(s)`, 'info');
    };
  }

  const clearSelectedBtn = document.querySelector('#btn-clear-selected-pools');
  if (clearSelectedBtn) {
    clearSelectedBtn.onclick = () => {
      selectedPools.clear();
      document.querySelectorAll('.pool-row-checkbox').forEach((cb) => { cb.checked = false; });
      syncPoolSelectionToolbar();
    };
  }

  const testSelectedBtn = document.querySelector('#btn-test-selected-pools');
  if (testSelectedBtn) {
    testSelectedBtn.onclick = async () => {
      const poolsToTest = (cachedPoolsPayload.proxyPools || []).filter((p) => selectedPools.has(String(p.id)));
      if (poolsToTest.length === 0) return;
      await runPoolBatchHealthCheck(poolsToTest, testSelectedBtn, 'Testing Selected...');
    };
  }

  const deleteSelectedBtn = document.querySelector('#btn-delete-selected-pools');
  if (deleteSelectedBtn) {
    deleteSelectedBtn.onclick = async () => {
      const poolIds = Array.from(selectedPools);
      if (poolIds.length === 0) return;
      const confirmed = await showConfirmModal({
        title: 'Delete Selected Proxy Pools',
        kicker: 'Bulk delete',
        message: `Are you sure you want to delete ${poolIds.length} selected proxy pool(s)? This action cannot be undone.`,
        confirmText: `Delete Selected (${poolIds.length})`,
        danger: true
      });
      if (!confirmed) return;

      deleteSelectedBtn.disabled = true;
      const originalText = deleteSelectedBtn.innerHTML;
      deleteSelectedBtn.innerHTML = '<span class="spinner-icon"></span> Deleting...';
      try {
        const deletedCount = await deleteProxyPoolsByIds(poolIds);
        content.innerHTML = renderPools();
        bindDeployButtons();
        showToast(`Deleted ${deletedCount} selected proxy pool(s)`, 'success');
      } catch (err) {
        showToast(`Bulk delete failed: ${err.message}`, 'error');
        await renderView('pools');
      } finally {
        deleteSelectedBtn.disabled = false;
        deleteSelectedBtn.innerHTML = originalText;
      }
    };
  }

  const deleteErrorsBtn = document.querySelector('#btn-delete-error-pools');
  if (deleteErrorsBtn) {
    deleteErrorsBtn.onclick = async () => {
      const errorPools = (cachedPoolsPayload.proxyPools || []).filter((pool) => {
        let d = {};
        try { d = typeof pool.data === 'string' ? JSON.parse(pool.data) : (pool.data || {}); } catch {}
        const status = String(pool.testStatus || d.testStatus || '').toLowerCase();
        return status === 'error' || status === 'failed' || Boolean(d.lastError);
      });
      if (errorPools.length === 0) return;
      const confirmed = await showConfirmModal({
        title: 'Delete Failed Proxy Pools',
        kicker: 'Bulk delete',
        message: `Delete all ${errorPools.length} proxy pools with test status ERROR? This action cannot be undone.`,
        confirmText: `Delete ${errorPools.length} Pools`,
        danger: true
      });
      if (!confirmed) return;

      deleteErrorsBtn.disabled = true;
      const originalText = deleteErrorsBtn.innerHTML;
      deleteErrorsBtn.innerHTML = '<span class="spinner-icon"></span> Deleting...';
      try {
        const deletedCount = await deleteProxyPoolsByIds(errorPools.map((p) => String(p.id)));
        poolStatusFilter = 'all';
        poolCurrentPage = 1;
        content.innerHTML = renderPools();
        bindDeployButtons();
        showToast(`Deleted ${deletedCount} failed proxy pools`, 'success');
      } catch (err) {
        showToast(`Bulk delete failed: ${err.message}`, 'error');
        await renderView('pools');
      } finally {
        deleteErrorsBtn.disabled = false;
        deleteErrorsBtn.innerHTML = originalText;
      }
    };
  }

  // Search input binding
  const searchInput = document.querySelector('#pool-search-input');
  if (searchInput) {
    searchInput.oninput = () => {
      poolSearchQuery = searchInput.value;
      poolCurrentPage = 1;
      content.innerHTML = renderPools();
      bindDeployButtons();
      // Maintain focus at end of search input
      const newSearch = document.querySelector('#pool-search-input');
      if (newSearch) {
        newSearch.focus();
        newSearch.setSelectionRange(newSearch.value.length, newSearch.value.length);
      }
    };
  }

  // Type filter chips
  document.querySelectorAll('[data-filter-pool-type]').forEach((chip) => {
    chip.onclick = () => {
      poolTypeFilter = chip.dataset.filterPoolType;
      poolCurrentPage = 1;
      content.innerHTML = renderPools();
      bindDeployButtons();
    };
  });

  // Status filter chips
  document.querySelectorAll('[data-filter-pool-status]').forEach((chip) => {
    chip.onclick = () => {
      poolStatusFilter = chip.dataset.filterPoolStatus;
      poolCurrentPage = 1;
      content.innerHTML = renderPools();
      bindDeployButtons();
    };
  });

  // Page size selector
  const pageSizeSelect = document.querySelector('#pool-page-size-select');
  if (pageSizeSelect) {
    pageSizeSelect.onchange = () => {
      const restoreScroll = captureScrollAnchor(pageSizeSelect);
      poolPageSize = Number(pageSizeSelect.value) || 25;
      poolCurrentPage = 1;
      content.innerHTML = renderPools();
      bindDeployButtons();
      restoreScroll('.aliases-pagination-bar');
    };
  }

  // Pagination Prev / Next buttons
  const prevBtn = document.querySelector('#btn-pool-prev');
  if (prevBtn) {
    prevBtn.onclick = () => {
      if (poolCurrentPage > 1) {
        const restoreScroll = captureScrollAnchor(prevBtn);
        poolCurrentPage--;
        content.innerHTML = renderPools();
        bindDeployButtons();
        restoreScroll('.aliases-pagination-bar');
      }
    };
  }

  const nextBtn = document.querySelector('#btn-pool-next');
  if (nextBtn) {
    nextBtn.onclick = () => {
      const restoreScroll = captureScrollAnchor(nextBtn);
      poolCurrentPage++;
      content.innerHTML = renderPools();
      bindDeployButtons();
      restoreScroll('.aliases-pagination-bar');
    };
  }

  // Ensure all delete buttons on the current page are bound!
  bindDeleteButtons('pools');
}

function bindSettings() {
  const save = document.querySelector('#save-settings');
  const json = document.querySelector('#settings-json');
  const result = document.querySelector('#settings-result');
  const toggles = document.querySelectorAll('[data-setting]');
  const exportBtn = document.querySelector('#export-settings');
  const importInput = document.querySelector('#import-settings');
  const changePassForm = document.querySelector('#change-password-form');
  const exportDbBtn = document.querySelector('#btn-export-database');
  const importDbInput = document.querySelector('#import-database-file');
  const dbStatusEl = document.querySelector('#db-backup-status');
  const appearanceResult = document.querySelector('#appearance-result');
  const appearanceDraft = normalizeDashboardAppearance(json ? JSON.parse(json.value || '{}') : {});
  const brandIconPreview = document.querySelector('#brand-icon-preview');
  const faviconPreview = document.querySelector('#favicon-preview');

  const updateAppearancePreviews = () => {
    if (brandIconPreview) {
      if (appearanceDraft.brandIcon) brandIconPreview.src = appearanceDraft.brandIcon;
      else brandIconPreview.removeAttribute('src');
      brandIconPreview.classList.toggle('has-image', Boolean(appearanceDraft.brandIcon));
    }
    if (faviconPreview) {
      if (appearanceDraft.favicon) faviconPreview.src = appearanceDraft.favicon;
      else faviconPreview.removeAttribute('src');
      faviconPreview.classList.toggle('has-image', Boolean(appearanceDraft.favicon));
    }
  };

  const bindImageInput = (inputId, key, options) => {
    const input = document.querySelector(inputId);
    if (!input) return;
    input.onchange = async () => {
      const file = input.files?.[0];
      input.value = '';
      if (!file) return;
      try {
        if (appearanceResult) appearanceResult.textContent = `Compressing ${key === 'brandIcon' ? 'brand icon' : 'website icon'}...`;
        appearanceDraft[key] = await compressImageFile(file, options);
        updateAppearancePreviews();
        if (appearanceResult) appearanceResult.textContent = 'Compressed locally. Save Appearance to persist it.';
      } catch (error) {
        if (appearanceResult) appearanceResult.textContent = `Image failed: ${error.message}`;
        showToast(error.message, 'error');
      }
    };
  };

  updateAppearancePreviews();
  bindImageInput('#brand-icon-file', 'brandIcon', { maxDimension: 512, maxBytes: 2 * 1024 * 1024 });
  bindImageInput('#favicon-file', 'favicon', { maxDimension: 256, maxBytes: 256 * 1024, outputType: 'image/png' });

  const brandName = document.querySelector('#brand-name');
  if (brandName) brandName.oninput = () => {
    appearanceDraft.brandName = brandName.value;
    applyDashboardCustomization(appearanceDraft);
  };
  const brandSubtitle = document.querySelector('#brand-subtitle-input');
  if (brandSubtitle) brandSubtitle.oninput = () => {
    appearanceDraft.brandSubtitle = brandSubtitle.value;
    applyDashboardCustomization(appearanceDraft);
  };
  document.querySelector('#clear-brand-icon')?.addEventListener('click', () => {
    appearanceDraft.brandIcon = '';
    updateAppearancePreviews();
    applyDashboardCustomization(appearanceDraft);
  });
  document.querySelector('#clear-favicon')?.addEventListener('click', () => {
    appearanceDraft.favicon = '';
    updateAppearancePreviews();
    applyDashboardCustomization(appearanceDraft);
  });

  const saveAppearance = document.querySelector('#save-appearance');
  if (saveAppearance && json) {
    saveAppearance.onclick = async () => {
      saveAppearance.disabled = true;
      const originalText = saveAppearance.textContent;
      saveAppearance.textContent = 'Saving...';
      try {
        const payload = JSON.parse(json.value || '{}');
        Object.assign(payload, normalizeDashboardAppearance(appearanceDraft));
        const response = await fetch(`${apiBase}/api/settings`, {
          method: 'PUT',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify(payload)
        });
        const resText = await response.text();
        let body = {};
        try { body = JSON.parse(resText); } catch {}
        if (!response.ok) throw new Error(body.error || resText || `${response.status} ${response.statusText}`);
        json.value = JSON.stringify(payload, null, 2);
        applyDashboardCustomization(payload);
        if (appearanceResult) appearanceResult.textContent = 'Appearance saved to SQLite.';
        showToast('Appearance saved successfully!', 'success');
      } catch (error) {
        if (appearanceResult) appearanceResult.textContent = `Save failed: ${error.message}`;
        showToast(`Appearance save failed: ${error.message}`, 'error');
      } finally {
        saveAppearance.disabled = false;
        saveAppearance.textContent = originalText;
      }
    };
  }

  // Full Database Backup Export
  if (exportDbBtn) {
    exportDbBtn.onclick = async () => {
      exportDbBtn.disabled = true;
      const origHtml = exportDbBtn.innerHTML;
      exportDbBtn.innerHTML = '<span class="spinner-icon"></span> Exporting database...';
      try {
        const res = await fetch(`${apiBase}/api/settings/database`, {
          headers: getHeaders()
        });
        if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
        const blob = await res.blob();
        const url = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = url;
        link.download = `zyrouter-full-backup-${new Date().toISOString().slice(0, 10)}.json`;
        link.click();
        URL.revokeObjectURL(url);
        showToast('Full database backup downloaded successfully!', 'success');
      } catch (err) {
        showToast(`Export failed: ${err.message}`, 'error');
      } finally {
        exportDbBtn.disabled = false;
        exportDbBtn.innerHTML = origHtml;
      }
    };
  }

  // Full Database Backup Restore
  if (importDbInput) {
    importDbInput.onchange = (event) => {
      const file = event.target.files?.[0];
      importDbInput.value = '';
      if (!file) return;
      const reader = new FileReader();
      reader.onload = async () => {
        try {
          const parsed = JSON.parse(reader.result);
          const confirmed = await showConfirmModal({
            title: 'Restore Full Database',
            kicker: 'Database restore',
            message: 'Restoring this backup will replace all active provider connections, API keys, account type settings, proxy pools, combos, and custom models with the data from this backup file. Bansos links are not part of backups, so existing ones will be removed. Do you want to proceed?',
            confirmText: 'Restore Database',
            danger: true
          });
          if (!confirmed) return;

          if (dbStatusEl) {
            dbStatusEl.style.color = 'var(--lime)';
            dbStatusEl.innerHTML = '<span class="spinner-icon"></span> Restoring database...';
          }

          const res = await fetch(`${apiBase}/api/settings/database`, {
            method: 'POST',
            headers: { ...getHeaders(), 'Content-Type': 'application/json' },
            body: JSON.stringify(parsed)
          });
          const resText = await res.text();
          let data = {};
          try { data = JSON.parse(resText); } catch {}
          if (!res.ok) throw new Error(data.error || resText || `${res.status} ${res.statusText}`);

          const skippedKeys = data.summary?.apiKeysSkipped || [];
          if (skippedKeys.length) {
            if (dbStatusEl) {
              dbStatusEl.style.color = 'var(--danger-text)';
              dbStatusEl.textContent = `Database restored, but ${skippedKeys.length} API key(s) could not be recovered because this older backup only contains their first 12 characters. Create them again: ${skippedKeys.join(', ')}`;
            }
            showToast(`Database restored. ${skippedKeys.length} API key(s) must be created again.`, 'error');
            return;
          }
          showToast('Database restored successfully! Reloading...', 'success');
          setTimeout(() => window.location.reload(), 1000);
        } catch (err) {
          showToast(`Restore failed: ${err.message}`, 'error');
          if (dbStatusEl) {
            dbStatusEl.style.color = 'var(--danger-text)';
            dbStatusEl.textContent = `Restore failed: ${err.message}`;
          }
        }
      };
      reader.readAsText(file);
    };
  }

  // Change Password
  if (changePassForm) {
    changePassForm.onsubmit = async (e) => {
      e.preventDefault();
      const submitBtn = changePassForm.querySelector('#btn-change-password-submit');
      const statusEl = changePassForm.querySelector('#change-password-status');
      const values = Object.fromEntries(new FormData(changePassForm).entries());
      submitBtn.disabled = true;
      const origText = submitBtn.innerHTML;
      submitBtn.innerHTML = '<span class="spinner-icon"></span> Updating...';
      if (statusEl) statusEl.textContent = '';
      try {
        const res = await fetch(`${apiBase}/api/auth/change-password`, {
          method: 'POST',
          headers: { ...getHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({
            currentPassword: values.currentPassword,
            newPassword: values.newPassword
          })
        });
        const resText = await res.text();
        let data = {};
        try { data = JSON.parse(resText); } catch {}
        if (!res.ok) throw new Error(data.error || resText || 'Failed to update password');
        showToast('Dashboard password updated successfully!', 'success');
        changePassForm.reset();
        if (statusEl) {
          statusEl.style.color = 'var(--lime)';
          statusEl.textContent = '✓ Password updated';
          setTimeout(() => { statusEl.textContent = ''; }, 3000);
        }
      } catch (err) {
        showToast(err.message, 'error');
        if (statusEl) {
          statusEl.style.color = 'var(--danger-text)';
          statusEl.textContent = err.message;
        }
      } finally {
        submitBtn.disabled = false;
        submitBtn.innerHTML = origText;
      }
    };
  }

  if (exportBtn) {
    exportBtn.onclick = () => {
      const blob = new Blob([json.value], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = `zyrouter-settings-${new Date().toISOString().slice(0, 10)}.json`;
      link.click();
      URL.revokeObjectURL(url);
    };
  }

  if (importInput) {
    importInput.onchange = (event) => {
      const file = event.target.files?.[0];
      importInput.value = '';
      if (!file) return;
      const reader = new FileReader();
      reader.onload = async () => {
        try {
          const parsed = JSON.parse(reader.result);
          json.value = JSON.stringify(parsed, null, 2);
          result.textContent = 'Settings JSON loaded into editor. Click Save to persist.';
        } catch (error) {
          result.textContent = `Import failed: ${error.message}`;
        }
      };
      reader.readAsText(file);
    };
  }

  const ponytailControls = document.querySelector('#ponytail-level-controls');
  const ponytailStatusBadge = document.querySelector('#ponytail-status-badge');
  const ponytailDesc = document.querySelector('#ponytail-level-desc');
  const ponytailButtons = document.querySelectorAll('[data-ponytail-level]');
  const themeChoiceButtons = document.querySelectorAll('[data-theme-choice]');

  themeChoiceButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      const choice = btn.dataset.themeChoice || 'auto';
      setThemeMode(choice);
      themeChoiceButtons.forEach((item) => item.classList.toggle('active', item.dataset.themeChoice === choice));
      showToast(`Window appearance set to ${choice}`, 'info');
    });
  });

  const darkPresetButtons = document.querySelectorAll('[data-dark-preset-choice]');
  darkPresetButtons.forEach((btn) => {
    btn.addEventListener('click', () => {
      const preset = btn.dataset.darkPresetChoice || 'sapphire';
      setDarkPreset(preset);
      if (resolveThemeMode(getThemeMode()) !== 'dark') {
        setThemeMode('dark');
        themeChoiceButtons.forEach((item) => item.classList.toggle('active', item.dataset.themeChoice === 'dark'));
      }
      darkPresetButtons.forEach((item) => item.classList.toggle('active', item.dataset.darkPresetChoice === preset));
      showToast(`Dark theme set to ${DARK_PRESET_META[preset]?.name || preset}`, 'info');
    });
  });

  const syncPonytailControls = (payload) => {
    const enabled = Boolean(payload?.ponytailEnabled);
    const level = normalizePonytailLevel(payload?.ponytailLevel);
    const meta = PONYTAIL_LEVELS.find((item) => item.id === level) || PONYTAIL_LEVELS[1];
    if (ponytailControls) ponytailControls.classList.toggle('is-inactive', !enabled);
    if (ponytailStatusBadge) {
      ponytailStatusBadge.textContent = enabled ? 'On' : 'Off';
      ponytailStatusBadge.classList.toggle('active', enabled);
      ponytailStatusBadge.classList.toggle('inactive', !enabled);
    }
    ponytailButtons.forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.ponytailLevel === level);
    });
    if (ponytailDesc) ponytailDesc.textContent = meta.desc;
  };

  const persistSettingsPayload = async (payload, toastMessage = 'Settings saved successfully!') => {
    const response = await fetch(`${apiBase}/api/settings`, {
      method: 'PUT',
      headers: { ...getHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    const resText = await response.text();
    let body = {};
    try { body = JSON.parse(resText); } catch {}
    if (!response.ok) throw new Error(body.error || resText || `${response.status} ${response.statusText}`);
    if (result) result.textContent = 'Settings saved to SQLite database.';
    applyDashboardCustomization(payload);
    showToast(toastMessage, 'success');
  };

  if (save && json && result) {
    save.addEventListener('click', async () => {
      try {
        const payload = JSON.parse(json.value);
        await persistSettingsPayload(payload);
      } catch (error) {
        result.textContent = `Save failed: ${error.message}`;
        showToast(`Save failed: ${error.message}`, 'error');
      }
    });
  }

  const retention = document.querySelector('#usage-retention');
  if (retention && json) {
    let savedDays = retention.value;
    retention.addEventListener('change', async () => {
      const days = Number(retention.value);
      const shorter = days && (!Number(savedDays) || days < Number(savedDays));
      if (shorter && !await showConfirmModal({
        title: `Delete usage older than ${days} days?`, kicker: 'Usage history', confirmText: `Keep ${days} days`, danger: true,
        message: `Request records older than ${days} days will be deleted now and from here on. This cannot be undone.`
      })) {
        retention.value = savedDays;
        return;
      }
      try {
        const payload = { ...JSON.parse(json.value), usageRetentionDays: days };
        await persistSettingsPayload(payload, days ? `Usage history is kept for ${days} days` : 'Usage history is kept forever');
        json.value = JSON.stringify(payload, null, 2);
        savedDays = retention.value;
      } catch (error) {
        retention.value = savedDays;
        showToast(`Update failed: ${error.message}`, 'error');
      }
    });
  }

  toggles.forEach((checkbox) => {
    checkbox.addEventListener('change', async () => {
      try {
        const payload = JSON.parse(json.value);
        payload[checkbox.dataset.setting] = checkbox.checked;
        if (checkbox.dataset.setting === 'ponytailEnabled' && !payload.ponytailLevel) {
          payload.ponytailLevel = 'full';
        }
        json.value = JSON.stringify(payload, null, 2);
        syncPonytailControls(payload);
        if (checkbox.dataset.setting === 'ponytailEnabled') {
          await persistSettingsPayload(
            payload,
            checkbox.checked ? `Ponytail (${normalizePonytailLevel(payload.ponytailLevel)}) enabled` : 'Ponytail disabled'
          );
        }
      } catch (error) {
        if (result) result.textContent = `Unable to update settings draft: ${error.message}`;
        showToast(`Update failed: ${error.message}`, 'error');
      }
    });
  });

  ponytailButtons.forEach((btn) => {
    btn.addEventListener('click', async () => {
      try {
        const payload = JSON.parse(json.value);
        const level = normalizePonytailLevel(btn.dataset.ponytailLevel);
        payload.ponytailLevel = level;
        json.value = JSON.stringify(payload, null, 2);
        syncPonytailControls(payload);
        await persistSettingsPayload(payload, `Ponytail level set to ${level}`);
      } catch (error) {
        if (result) result.textContent = `Unable to update Ponytail level: ${error.message}`;
        showToast(`Update failed: ${error.message}`, 'error');
      }
    });
  });
}

let consoleIsPaused = false;
let activeLogStreamCleanup = null;
function bindLogStream() {
  consoleIsPaused = false;
  if (activeLogStreamCleanup) {
    activeLogStreamCleanup();
    activeLogStreamCleanup = null;
  }

  const terminalBody = document.querySelector('#console-terminal-body');
  const scrollContainer = document.querySelector('#console-scroll-container');
  const inflightBadge = document.querySelector('#console-inflight-badge');
  const footerCountEl = document.querySelector('#console-footer-count');
  const footerErrorsEl = document.querySelector('#console-footer-errors');
  const statusText = document.querySelector('#console-stream-status-text');
  const pauseBtn = document.querySelector('#btn-console-pause');
  const clearBtn = document.querySelector('#btn-console-clear');
  const searchInput = document.querySelector('#console-search-input');
  const levelBtns = document.querySelectorAll('#console-level-filters .ow-ls-level-btn');
  const providerSelect = document.querySelector('#console-provider-filter');
  const jumpBtn = document.querySelector('#btn-ls-jump');

  const activeLevels = new Set(['info', 'warn', 'error']);
  let activeProvider = 'all';
  let activeSearch = '';
  let stickToBottom = true;
  let openLineKey = null;

  const toLogLine = (req) => {
    const rawStatus = String(req.status ?? '').trim().toLowerCase();
    const numericStatus = Number(rawStatus);
    const statusCode = (rawStatus === 'ok' || rawStatus === 'success')
      ? 200
      : (Number.isFinite(numericStatus) && numericStatus > 0 ? numericStatus : (rawStatus === 'error' || req.errorMessage ? 500 : 200));
    let level = 'info';
    if (rawStatus === 'error' || statusCode >= 500 || (req.errorMessage && statusCode < 400)) level = 'error';
    else if (statusCode >= 400) level = 'warn';
    else if (req.durationMs && req.durationMs < 15) level = 'debug';

    const prov = String(req.provider || 'gateway').toLowerCase();
    const model = String((req.publicModel && req.publicModel !== 'unknown') ? req.publicModel : (req.model || req.alias || 'chat'));
    const tok = (req.promptTokens || 0) + (req.completionTokens || 0);
    const ms = req.durationMs ? `${Math.round(req.durationMs)}ms` : (req.latency || '--');
    const timeStr = formatWIBTimestamp(req.timestamp).split(' ').pop() || formatWIBTimestamp(req.timestamp);
    const key = String(req.id || `${req.timestamp}|${prov}|${model}|${req.account || ''}`);
    const who = [req.clientIdentity, req.clientUser].filter(Boolean).join(' / ');
    const net = [req.clientIp, req.clientSource].filter(Boolean).join(' · ');
    const clientPart = [who, net].filter(Boolean).join(' · ');
    return {
      key,
      time: timeStr,
      level,
      source: prov,
      message: `POST /v1/chat ${statusCode} · ${model}${clientPart ? ` · ${clientPart}` : ''} · ${tok > 0 ? `${tok} tok · ` : ''}${ms}`,
      raw: req
    };
  };

  let allLines = (Array.isArray(window.__owLogStreamSeed) ? window.__owLogStreamSeed : [])
    .slice(0, 200)
    .reverse()
    .map(toLogLine);
  let pendingLines = [];
  const seenKeys = new Set(allLines.map((l) => l.key));

  const hlText = (str) => {
    const safe = escapeHtml(str);
    if (!activeSearch) return safe;
    const idx = str.toLowerCase().indexOf(activeSearch);
    if (idx < 0) return safe;
    const before = escapeHtml(str.slice(0, idx));
    const match = escapeHtml(str.slice(idx, idx + activeSearch.length));
    const after = escapeHtml(str.slice(idx + activeSearch.length));
    return `${before}<mark class="ow-ls-mark">${match}</mark>${after}`;
  };

  const updateJumpPill = () => {
    if (!jumpBtn) return;
    if (consoleIsPaused && pendingLines.length > 0) {
      jumpBtn.style.display = 'inline-flex';
      jumpBtn.textContent = `↓ ${pendingLines.length} new line${pendingLines.length === 1 ? '' : 's'}`;
    } else if (!stickToBottom) {
      jumpBtn.style.display = 'inline-flex';
      jumpBtn.textContent = '↓ Jump to latest';
    } else {
      jumpBtn.style.display = 'none';
    }
  };

  const renderLines = () => {
    if (!terminalBody) return;
    const lvCounts = { debug: 0, info: 0, warn: 0, error: 0 };
    allLines.forEach((l) => { lvCounts[l.level] = (lvCounts[l.level] || 0) + 1; });
    ['debug', 'info', 'warn', 'error'].forEach((lv) => {
      const el = document.querySelector(`#lv-count-${lv}`);
      if (el) el.textContent = String(lvCounts[lv] || 0);
    });

    const shown = allLines.filter((l) => {
      if (!activeLevels.has(l.level)) return false;
      if (activeProvider !== 'all') {
        if (activeProvider === 'custom') {
          if (!l.source.startsWith('openai-compatible') && !l.source.startsWith('anthropic-compatible')) return false;
        } else if (!l.source.includes(activeProvider)) {
          return false;
        }
      }
      if (activeSearch && !`${l.source} ${l.message}`.toLowerCase().includes(activeSearch)) return false;
      return true;
    });

    if (shown.length === 0) {
      terminalBody.innerHTML = `<div style="padding:120px 16px; text-align:center; color:var(--muted); font-family:var(--sans); font-size:13px;">${allLines.length ? 'No lines match these filters' : 'Waiting for logs…'}</div>`;
    } else {
      terminalBody.innerHTML = shown.map((l) => `
        <div role="button" tabindex="0" class="ow-ls-row ${l.level === 'error' ? 'is-error' : ''}" data-line-key="${escapeHtml(l.key)}">
          <span class="ow-ls-time">${escapeHtml(l.time)}</span>
          <span class="ow-ls-bar lv-${escapeHtml(l.level)}" aria-label="${escapeHtml(l.level)}"></span>
          <span class="ow-ls-line"><span class="ow-ls-source">${hlText(l.source)}</span>  ${hlText(l.message)}</span>
        </div>
      `).join('');

      terminalBody.querySelectorAll('[data-line-key]').forEach((row) => {
        const openDetail = () => {
          const line = allLines.find((x) => x.key === row.dataset.lineKey);
          if (line) openPayloadInspectorDrawer(line.raw);
        };
        row.onclick = openDetail;
        row.onkeydown = (e) => {
          if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openDetail(); }
        };
      });
    }

    if (footerCountEl) footerCountEl.textContent = `${shown.length} of ${allLines.length} lines`;
    if (footerErrorsEl) footerErrorsEl.textContent = `${lvCounts.error} error${lvCounts.error === 1 ? '' : 's'}`;
    if (stickToBottom && scrollContainer) scrollContainer.scrollTop = scrollContainer.scrollHeight;
    updateJumpPill();
  };

  if (scrollContainer) {
    scrollContainer.addEventListener('scroll', () => {
      const atEnd = scrollContainer.scrollHeight - scrollContainer.scrollTop - scrollContainer.clientHeight < 14;
      if (atEnd !== stickToBottom) {
        stickToBottom = atEnd;
        updateJumpPill();
      }
    });
  }

  if (searchInput) {
    searchInput.oninput = () => {
      activeSearch = searchInput.value.trim().toLowerCase();
      renderLines();
    };
  }

  levelBtns.forEach((btn) => {
    btn.onclick = () => {
      const lv = btn.dataset.lv;
      if (activeLevels.has(lv)) activeLevels.delete(lv);
      else activeLevels.add(lv);
      btn.classList.toggle('active', activeLevels.has(lv));
      btn.setAttribute('aria-pressed', activeLevels.has(lv) ? 'true' : 'false');
      renderLines();
    };
  });

  if (providerSelect) {
    providerSelect.onchange = () => {
      activeProvider = providerSelect.value;
      renderLines();
    };
  }

  const setPausedState = (paused) => {
    consoleIsPaused = paused;
    if (pauseBtn) pauseBtn.textContent = paused ? 'Resume' : 'Pause';
    if (statusText) statusText.textContent = paused ? 'Paused' : 'Live';
    const pulseDot = document.querySelector('#console-stream-pulse-dot');
    if (pulseDot) pulseDot.classList.toggle('paused', paused);
    if (!paused) {
      if (pendingLines.length > 0) {
        allLines = [...allLines, ...pendingLines].slice(-200);
        pendingLines = [];
      }
      stickToBottom = true;
      renderLines();
    } else {
      updateJumpPill();
    }
  };

  if (pauseBtn) {
    pauseBtn.onclick = () => setPausedState(!consoleIsPaused);
  }
  if (jumpBtn) {
    jumpBtn.onclick = () => {
      if (consoleIsPaused) setPausedState(false);
      else {
        stickToBottom = true;
        if (scrollContainer) scrollContainer.scrollTop = scrollContainer.scrollHeight;
        updateJumpPill();
      }
    };
  }
  if (clearBtn) {
    clearBtn.onclick = () => {
      allLines = [];
      pendingLines = [];
      seenKeys.clear();
      openLineKey = null;
      renderLines();
    };
  }

  renderLines();

  // Subscribe to live SSE usage stream
  const streamPath = '/api/usage/stream';
  const fallbackStreamPath = '/translator/console-logs/stream';
  void fallbackStreamPath;
  const handleLogStream = (payload) => {
    if (!terminalBody || !document.body.contains(terminalBody)) return;

    const activeList = Array.isArray(payload.activeRequests) ? payload.activeRequests : [];
    const totalActive = activeList.reduce((sum, item) => sum + (item.count || 0), 0);
    if (inflightBadge) {
      inflightBadge.textContent = `${totalActive} IN-FLIGHT`;
      inflightBadge.className = `table-badge ${totalActive > 0 ? 'active' : ''}`;
    }

    if (Array.isArray(payload.recentRequests) && payload.recentRequests.length > 0) {
      const recent = sortRecentRequests(payload.recentRequests);
      const newlyArrived = [];
      for (let i = recent.length - 1; i >= 0; i--) {
        const topReq = recent[i];
        const timeStr = formatWIBTimestamp(topReq.timestamp);
        const line = toLogLine(topReq, timeStr);
        if (seenKeys.has(line.key)) continue;
        seenKeys.add(line.key);
        newlyArrived.push(line);
      }
      if (newlyArrived.length > 0) {
        const emptyRow = terminalBody.querySelector('#console-empty-row');
        if (emptyRow) emptyRow.remove();
        if (consoleIsPaused) {
          pendingLines.push(...newlyArrived);
          updateJumpPill();
        } else {
          allLines = [...allLines, ...newlyArrived].slice(-200);
          renderLines();
        }
      }
    }
  };

  activeLogStreamCleanup = startStream(streamPath, handleLogStream);
}

function openPayloadInspectorDrawer(reqData = {}) {
  const existing = document.querySelector('#payload-drawer-overlay');
  if (existing) existing.remove();

  const overlay = document.createElement('div');
  overlay.id = 'payload-drawer-overlay';
  overlay.className = 'payload-drawer-backdrop';
  overlay.innerHTML = `
    <div class="payload-drawer" role="dialog" aria-modal="true" aria-label="Payload Inspector">
      <div class="payload-drawer-head">
        <div>
          <span class="kicker">Payload Inspector</span>
          <h3 style="font-size:14px; margin:2px 0 0; color:var(--text-bright); font-family:var(--mono);">
            ${escapeHtml(reqData.id || reqData.model || 'Request Details')}
          </h3>
        </div>
        <button type="button" class="alias-modal-close" id="btn-close-payload-drawer" aria-label="Close">&times;</button>
      </div>

      <div class="payload-drawer-body">
        <div class="prov-modal-grid-3">
          <div class="card" style="padding:10px;">
            <span class="kicker">Status</span>
            <div style="font-size:14px; font-weight:700;" class="${(reqData.status || 200) < 400 ? 'ui-text-success' : 'ui-text-danger'}">
              ${escapeHtml(String(reqData.status || 200))}
            </div>
          </div>
          <div class="card" style="padding:10px;">
            <span class="kicker">Tokens</span>
            <div style="font-size:14px; font-weight:700; color:var(--text-bright);">
              ${((reqData.promptTokens || 0) + (reqData.completionTokens || 0)).toLocaleString()}t
            </div>
          </div>
          <div class="card" style="padding:10px;">
            <span class="kicker">Latency</span>
            <div style="font-size:14px; font-weight:700;" class="ui-text-accent">
              ${escapeHtml(reqData.durationMs ? (reqData.durationMs / 1000).toFixed(2) + 's' : (reqData.latency || '--'))}
            </div>
          </div>
        </div>

        ${(reqData.errorMessage || reqData.error) ? `
          <div class="card" style="padding:12px; border-left:3px solid var(--danger); background:var(--red-dim);">
            <div class="ui-row-between" style="margin-bottom:4px;">
              <span class="kicker ui-text-danger">Error Message</span>
              <span class="ui-mono-muted ui-text-danger">HTTP ${escapeHtml(String(reqData.status || 500))}</span>
            </div>
            <div class="ui-text-danger" style="font-family:var(--mono); font-size:12px; line-height:1.45; word-break:break-word; max-height:140px; overflow-y:auto;">
              ${escapeHtml(reqData.errorMessage || reqData.error)}
            </div>
          </div>
        ` : ''}

        <div class="card" style="padding:12px;">
          <span class="kicker">Routing &amp; Proxy Trace</span>
          <div style="display:grid; gap:6px; margin-top:6px; font-family:var(--mono); font-size:12px;">
            <div><span class="ui-mono-muted">Provider:</span> <strong style="color:var(--text-bright);">${escapeHtml(reqData.provider || '--')}</strong></div>
            <div><span class="ui-mono-muted">Model:</span> <strong class="ui-text-accent">${escapeHtml((reqData.publicModel && reqData.publicModel !== 'unknown') ? reqData.publicModel : (reqData.model || '--'))}</strong></div>
            <div><span class="ui-mono-muted">Key Name:</span> <strong style="color:var(--text-bright);">${escapeHtml(reqData.clientIdentity || '--')}</strong>${reqData.clientUser ? ` <span class="ui-mono-muted">(${escapeHtml(reqData.clientUser)})</span>` : ''}</div>
            <div><span class="ui-mono-muted">Client IP &amp; Source:</span> <span style="color:var(--text-bright);">${escapeHtml([reqData.clientIp, reqData.clientSource].filter(Boolean).join(' · ') || '--')}</span></div>
            <div><span class="ui-mono-muted">Account:</span> <span style="color:var(--text-bright);">${escapeHtml(withProviderNames(reqData.account || reqData.connectionId || 'Primary Node'))}</span></div>
            <div><span class="ui-mono-muted">Outbound Proxy:</span> <span class="table-badge ${reqData.proxy && reqData.proxy !== 'Direct' ? 'purple' : ''}">${escapeHtml(reqData.proxy || 'Direct')}</span></div>
            <div><span class="ui-mono-muted">Strategy:</span> <span>${escapeHtml(reqData.strategy || 'fallback')}</span></div>
          </div>
        </div>

        <div class="card" style="padding:12px;">
          <div class="ui-row-between" style="margin-bottom:8px;">
            <span class="kicker">Raw Event JSON</span>
            <button class="secondary-button" id="btn-copy-raw-json">Copy JSON</button>
          </div>
          <pre style="background:var(--surface-input); border:1px solid var(--line); padding:10px; border-radius:var(--radius-control); font-family:var(--mono); font-size:12px; line-height:1.55; color:var(--text); white-space:pre-wrap; word-break:break-all; overflow-wrap:anywhere; max-height:260px; overflow-y:auto; margin:0;">${escapeHtml(JSON.stringify(reqData, null, 2))}</pre>
        </div>
      </div>
    </div>
  `;

  document.body.appendChild(overlay);
  const handleEscape = (e) => {
    if (e.key === 'Escape') closeDrawer();
  };
  const closeDrawer = () => {
    document.removeEventListener('keydown', handleEscape);
    overlay.remove();
  };
  overlay.__modalClose = closeDrawer;
  overlay.onclick = (e) => {
    if (e.target === overlay) closeDrawer();
  };
  const closeBtn = overlay.querySelector('#btn-close-payload-drawer');
  if (closeBtn) closeBtn.onclick = closeDrawer;
  document.addEventListener('keydown', handleEscape);

  const copyBtn = overlay.querySelector('#btn-copy-raw-json');
  if (copyBtn) {
    copyBtn.onclick = async () => {
      await copyText(JSON.stringify(reqData, null, 2));
      copyBtn.textContent = 'Copied!';
      setTimeout(() => { copyBtn.textContent = 'Copy JSON'; }, 1500);
    };
  }
}

function closeTransientModals() {
  [
    'deploy-pool-modal-overlay',
    'labs-model-modal',
    'labs-compare-modal',
    'provider-modal-overlay',
    'alias-modal-overlay',
    'combo-modal-overlay',
    'generic-create-modal-overlay',
    'key-policy-modal-overlay',
    'tier-edit-modal',
    'manage-tier-models-modal',
    'payload-drawer-overlay',
    'reveal-key-modal-overlay',
    'batch-alias-modal',
    'error-rules-modal',
    'compatible-node-modal',
    'spotlight-overlay',
  ].forEach((id) => {
    const el = document.getElementById(id);
    if (!el) return;
    if (typeof el.__modalClose === 'function') el.__modalClose();
    else el.remove();
  });
  document.querySelectorAll('.zy-select-portal-menu').forEach((el) => el.remove());
  if (window.__zyLabsEscHandler) {
    document.removeEventListener('keydown', window.__zyLabsEscHandler);
    window.__zyLabsEscHandler = null;
  }
}

let isApplyingView = false;
function setView(name) {
  isApplyingView = true;
  try {
    closeTransientModals();
    window.scrollTo({ top: 0, behavior: 'auto' });
    if (window.location.hash.slice(1) !== name) {
      window.location.hash = name;
    }
    const baseName = name.startsWith('provider/') ? 'providers' : name;
    if (baseName !== 'logs' && activeLogStreamCleanup) {
      activeLogStreamCleanup();
      activeLogStreamCleanup = null;
    }
    if (baseName !== 'topology') {
      window.__pendingTopologyMount = null;
      window.zyTopologyMap?.destroy?.();
      window.zyMultiverseTimeline?.destroy?.();
    }
    const data = views[baseName] || views.overview;
    window.zyNavShell?.sync?.(name);
    overview.classList.toggle('hidden', name !== 'overview');
    generic.classList.toggle('hidden', name === 'overview');
    generic.classList.toggle('labs-mode', name === 'labs');
    generic.classList.toggle('topology-mode', name === 'topology');
    breadcrumb.textContent = name.startsWith('provider/') ? `Providers / ${providerName(name.split('/')[1])}` : data[0];
    if (name !== 'overview') {
      document.querySelector('#generic-title').textContent = data[1];
      document.querySelector('#generic-subtitle').textContent = data[2];
      document.querySelector('#generic-action').textContent = data[3];
      const genericActionBtn = document.querySelector('#generic-action-button');
      if (genericActionBtn) {
        const hidePrimaryCta = name.startsWith('provider/') || ['providers', 'labs', 'usage', 'logs', 'pools', 'settings'].includes(baseName);
        genericActionBtn.style.display = hidePrimaryCta ? 'none' : '';
      }
      const actionIcon = document.querySelector('#generic-action-button .material-symbols-outlined');
      if (actionIcon) actionIcon.textContent = (baseName === 'topology' || baseName === 'authlogs') ? 'refresh' : 'add';
      renderView(name);
    } else {
      loadOverview();
    }
  } finally {
    isApplyingView = false;
  }
}
window.zyNavigateToView = setView;
window.addEventListener('hashchange', () => {
  if (isApplyingView || !hasDashboardAccess()) return;
  const target = window.location.hash.slice(1) || 'overview';
  if (views[target] || target.startsWith('provider/')) {
    setView(target);
  }
});
let isLoadingOverview = false;
let overviewAutoRefreshTimer = null;

function formatSystemDuration(seconds) {
  const total = Math.max(0, Number(seconds) || 0);
  if (total < 60) return `${Math.floor(total)}s`;
  const minutes = Math.floor(total / 60);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  if (days > 0) return `${days}d ${hours % 24}h`;
  if (hours > 0) return `${hours}h ${minutes % 60}m`;
  return `${minutes}m ${Math.floor(total % 60)}s`;
}

function formatSystemLatency(ms) {
  const value = Number(ms) || 0;
  if (value >= 1000) return `${(value / 1000).toFixed(1)}s`;
  return `${Math.round(value)}ms`;
}

function updateSystemOverview(payload = {}) {
  const memory = payload.memory || {};
  const latency = payload.latency || {};
  const pools = payload.proxyPools || {};
  const heapAlloc = Number(memory.heapAllocMb) || 0;
  const totalEndpoints = Number(pools.totalEndpoints) || 0;
  const activeEndpoints = Number(pools.activeEndpoints) || 0;
  const uptimeDisplay = Number.isFinite(Number(payload.uptimeSecs)) ? formatSystemDuration(payload.uptimeSecs) : '--';

  const setText = (selector, value) => {
    const element = document.querySelector(selector);
    if (element) element.textContent = value;
  };
  setText('#system-uptime-value', uptimeDisplay);
  setText('#system-memory-value', heapAlloc > 0 ? `${heapAlloc.toFixed(1)} MB` : '--');
  setText('#system-latency-p95', latency.count > 0 ? formatSystemLatency(latency.p95Ms) : '--');
  setText('#system-proxy-value', `${activeEndpoints.toLocaleString()}/${totalEndpoints.toLocaleString()}`);
}

async function loadSystemOverview() {
  if (!hasDashboardAccess()) return;
  const refreshButton = document.querySelector('#btn-system-overview-refresh');
  if (refreshButton?.disabled) return;
  if (refreshButton) {
    refreshButton.disabled = true;
    refreshButton.setAttribute('aria-busy', 'true');
  }
  try {
    updateSystemOverview(await request('/api/system/overview'));
  } catch (error) {
    console.debug('[zyrouter] system overview unavailable', error.message);
    showToast('Could not refresh runtime metrics. Try again.', 'error');
  } finally {
    if (refreshButton) {
      refreshButton.disabled = false;
      refreshButton.removeAttribute('aria-busy');
    }
  }
}

// === BENTO_HELPERS_START ===
function buildSmoothCurvePath(points, width = 400, height = 120, padX = 18, padY = 18) {
  const w = Math.max(Number(width) || 400, 40);
  const h = Math.max(Number(height) || 120, 40);
  const px = Math.min(Math.max(Number(padX) || 0, 0), w / 3);
  const py = Math.min(Math.max(Number(padY) || 0, 0), h / 3);
  const baselineY = Number((h - py).toFixed(2));
  const leftX = Number(px.toFixed(2));
  const rightX = Number((w - px).toFixed(2));
  const values = Array.isArray(points)
    ? points.map((v) => {
        const n = Number(v);
        return Number.isFinite(n) && n >= 0 ? n : 0;
      })
    : [];

  if (values.length === 0) {
    const linePath = `M ${leftX} ${baselineY} L ${rightX} ${baselineY}`;
    const areaPath = `${linePath} L ${rightX} ${baselineY} L ${leftX} ${baselineY} Z`;
    return { linePath, areaPath, coords: [], peakIndex: -1 };
  }

  const max = Math.max(...values, 0);
  const denom = max > 0 ? max : 1;
  const usableW = Math.max(w - px * 2, 1);
  const usableH = Math.max(h - py * 2, 1);

  if (values.length === 1) {
    const val = values[0];
    const cx = Number((w / 2).toFixed(2));
    const cy = val > 0 ? Number((baselineY - usableH * 0.72).toFixed(2)) : baselineY;
    const midLeft = Number(((leftX + cx) / 2).toFixed(2));
    const midRight = Number(((cx + rightX) / 2).toFixed(2));
    const linePath = `M ${leftX} ${cy} C ${midLeft} ${cy} ${midLeft} ${cy} ${cx} ${cy} C ${midRight} ${cy} ${midRight} ${cy} ${rightX} ${cy}`;
    const areaPath = `${linePath} L ${rightX} ${baselineY} L ${leftX} ${baselineY} Z`;
    return { linePath, areaPath, coords: [{ x: cx, y: cy, value: val }], peakIndex: 0 };
  }

  let peakIndex = 0;
  const coords = values.map((val, idx) => {
    if (val > values[peakIndex]) peakIndex = idx;
    const x = px + (idx / (values.length - 1)) * usableW;
    const y = max > 0 ? baselineY - (val / denom) * usableH : baselineY;
    return {
      x: Number(x.toFixed(2)),
      y: Number(y.toFixed(2)),
      value: val,
    };
  });

  const clampY = (y) => Number(Math.min(baselineY, Math.max(py, y)).toFixed(2));
  let linePath = `M ${coords[0].x} ${coords[0].y}`;
  for (let i = 0; i < coords.length - 1; i += 1) {
    const p0 = coords[Math.max(i - 1, 0)];
    const p1 = coords[i];
    const p2 = coords[i + 1];
    const p3 = coords[Math.min(i + 2, coords.length - 1)];
    const cp1x = Number((p1.x + (p2.x - p0.x) / 6).toFixed(2));
    const cp1y = clampY(p1.y + (p2.y - p0.y) / 6);
    const cp2x = Number((p2.x - (p3.x - p1.x) / 6).toFixed(2));
    const cp2y = clampY(p2.y - (p3.y - p1.y) / 6);
    linePath += ` C ${cp1x} ${cp1y} ${cp2x} ${cp2y} ${p2.x} ${p2.y}`;
  }
  const areaPath = `${linePath} L ${coords[coords.length - 1].x} ${baselineY} L ${coords[0].x} ${baselineY} Z`;
  return { linePath, areaPath, coords, peakIndex };
}

function buildOverviewTrendSeries(usagePayload = {}, metric = 'tokens') {
  const normalizedMetric = metric === 'requests' ? 'requests' : 'tokens';
  const daily = Array.isArray(usagePayload?.daily) ? usagePayload.daily : [];
  const recentRequests = Array.isArray(usagePayload?.recentRequests) ? usagePayload.recentRequests : [];

  const formatDayLabel = (rawDate) => {
    const str = String(rawDate || '').trim();
    if (/^\d{4}-\d{2}-\d{2}/.test(str)) {
      const parsed = new Date(`${str.slice(0, 10)}T00:00:00Z`);
      if (!Number.isNaN(parsed.getTime())) {
        return parsed.toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
      }
      return str.slice(5, 10);
    }
    return str || '--';
  };

  if (daily.length >= 2 || (daily.length === 1 && recentRequests.length === 0)) {
    const sorted = [...daily]
      .sort((a, b) => String(a?.date || '').localeCompare(String(b?.date || '')))
      .slice(-14);
    const items = sorted.map((row) => {
      const tokens = Number(row?.tokens ?? row?.totalTokens ?? ((Number(row?.promptTokens) || 0) + (Number(row?.completionTokens) || 0))) || 0;
      const reqs = Number(row?.requests ?? row?.totalRequests ?? row?.count) || 0;
      return {
        label: formatDayLabel(row?.date),
        value: normalizedMetric === 'requests' ? reqs : tokens,
      };
    });
    const total = items.reduce((sum, item) => sum + item.value, 0);
    return { items, metric: normalizedMetric, total, bucket: "days" };
  }

  if (recentRequests.length > 0) {
    const buckets = new Map();
    recentRequests.forEach((req) => {
      const dt = req?.timestamp ? new Date(req.timestamp) : null;
      let sortKey = '0000-00-00 00';
      let label = '--:00';
      if (dt && !Number.isNaN(dt.getTime())) {
        const parts = new Intl.DateTimeFormat('en-CA', {
          timeZone: 'Asia/Jakarta',
          year: 'numeric',
          month: '2-digit',
          day: '2-digit',
          hour: '2-digit',
          hourCycle: 'h23',
        }).formatToParts(dt).reduce((acc, part) => {
          acc[part.type] = part.value;
          return acc;
        }, {});
        sortKey = `${parts.year}-${parts.month}-${parts.day} ${parts.hour}`;
        label = `${parts.hour}:00`;
      }
      const addVal = normalizedMetric === 'requests'
        ? 1
        : ((Number(req?.promptTokens) || 0) + (Number(req?.completionTokens) || 0));
      const existing = buckets.get(sortKey);
      if (existing) {
        existing.value += addVal;
      } else {
        buckets.set(sortKey, { sortKey, label, value: addVal });
      }
    });
    const items = Array.from(buckets.values())
      .sort((a, b) => a.sortKey.localeCompare(b.sortKey))
      .slice(-12)
      .map(({ label, value, sortKey }) => ({ label, value, detail: sortKey.startsWith("0000-") ? "Time unavailable" : `${formatDayLabel(sortKey)} · ${label} WIB` }));
    const total = items.reduce((sum, item) => sum + item.value, 0);
    return { items, metric: normalizedMetric, total, bucket: "hours" };
  }

  return { items: [], metric: normalizedMetric, total: 0 };
}

function buildOverviewBarSeries(usagePayload = {}) {
  const daily = Array.isArray(usagePayload?.daily) ? usagePayload.daily : [];
  const recentRequests = Array.isArray(usagePayload?.recentRequests) ? usagePayload.recentRequests : [];

  const shortDay = (rawDate) => {
    const str = String(rawDate || '').trim();
    if (/^\d{4}-\d{2}-\d{2}/.test(str)) {
      const parsed = new Date(`${str.slice(0, 10)}T00:00:00Z`);
      if (!Number.isNaN(parsed.getTime())) {
        return parsed.toLocaleDateString('en-US', { weekday: 'short', timeZone: 'UTC' });
      }
    }
    return str.slice(-5) || '--';
  };

  const compactModel = (model) => {
    const clean = String(model || 'unknown').split('/').pop().trim();
    if (clean.length <= 8) return clean;
    return `${clean.slice(0, 7)}..`;
  };

  if (daily.length >= 2) {
    const sorted = [...daily]
      .sort((a, b) => String(a?.date || '').localeCompare(String(b?.date || '')))
      .slice(-7);
    const items = sorted.map((row) => ({
      label: shortDay(row?.date),
      fullLabel: String(row?.date || ''),
      value: Number(row?.requests ?? row?.totalRequests ?? row?.count) || 0,
    }));
    return { mode: 'daily', items };
  }

  if (recentRequests.length > 0) {
    const counts = new Map();
    recentRequests.forEach((req) => {
      const model = String(req?.model || 'unknown').trim() || 'unknown';
      counts.set(model, (counts.get(model) || 0) + 1);
    });
    const items = Array.from(counts.entries())
      .sort((a, b) => (b[1] - a[1]) || a[0].localeCompare(b[0]))
      .slice(0, 7)
      .map(([model, count]) => ({
        label: compactModel(model),
        fullLabel: model,
        value: count,
      }));
    return { mode: 'models', items };
  }

  if (daily.length === 1) {
    const row = daily[0];
    return {
      mode: 'daily',
      items: [{
        label: shortDay(row?.date),
        fullLabel: String(row?.date || ''),
        value: Number(row?.requests ?? row?.totalRequests ?? row?.count) || 0,
      }],
    };
  }

  return { mode: 'empty', items: [] };
}

function sortOverviewProviders(providerPayload = {}, nodesPayload = {}) {
  const catalog = typeof KNOWN_PROVIDER_CATALOG !== 'undefined' && Array.isArray(KNOWN_PROVIDER_CATALOG)
    ? KNOWN_PROVIDER_CATALOG
    : [];
  const connections = Array.isArray(providerPayload?.connections) ? providerPayload.connections : [];
  const customNodes = Array.isArray(nodesPayload?.nodes) ? nodesPayload.nodes : [];
  const providerStats = providerPayload?.stats || providerPayload?.providerStats || {};
  const customNodeIds = new Set(customNodes.map((n) => String(n?.id || '').trim().toLowerCase()).filter(Boolean));
  const customNodeMap = new Map(customNodes.map((n) => [String(n?.id || '').trim().toLowerCase(), n]));

  const findStat = (pid) => {
    const lower = String(pid || '').trim().toLowerCase();
    if (providerStats[lower]) return providerStats[lower];
    if (providerStats[pid]) return providerStats[pid];
    const entry = Object.entries(providerStats).find(([k]) => k.toLowerCase() === lower);
    return entry ? entry[1] : null;
  };

  const stripParen = (name) => String(name || '').split('(')[0].trim();
  const provMap = new Map();

  const resolveDisplay = (rawLower, fallbackName, iconFallback) => {
    const nodeMeta = customNodeMap.get(rawLower);
    if (nodeMeta) {
      return {
        name: stripParen(nodeMeta.name || nodeMeta.prefix || 'Custom Node') || 'Custom Node',
        iconKey: rawLower.startsWith('anthropic') ? 'anthropic' : 'openai',
      };
    }
    const cat = catalog.find((p) => p.id === rawLower || rawLower.startsWith(`${p.id}-`));
    if (cat) {
      return { name: stripParen(cat.name) || cat.id, iconKey: cat.id };
    }
    if (rawLower.startsWith('anthropic-compatible')) {
      return { name: stripParen(fallbackName) || 'Anthropic Node', iconKey: 'anthropic' };
    }
    if (rawLower.startsWith('openai-compatible')) {
      return { name: stripParen(fallbackName) || 'OpenAI Node', iconKey: 'openai' };
    }
    return { name: stripParen(fallbackName) || rawLower.toUpperCase(), iconKey: iconFallback || rawLower };
  };

  connections.forEach((conn) => {
    const rawId = String(conn?.provider || '').trim();
    const lowerId = rawId.toLowerCase();
    if (!lowerId) return;
    const isCustom = lowerId.startsWith('openai-compatible-') || lowerId.startsWith('anthropic-compatible-');
    if (isCustom && !customNodeIds.has(lowerId)) return;

    if (!provMap.has(lowerId)) {
      const display = resolveDisplay(lowerId, conn?.name, lowerId);
      const stat = findStat(rawId);
      provMap.set(lowerId, {
        provId: rawId,
        name: display.name,
        iconKey: display.iconKey,
        active: stat ? (Number(stat.active) || 0) : 0,
        total: stat ? (Number(stat.total) || 0) : 0,
        hasStats: Boolean(stat),
        isPublic: false,
      });
    }
    const entry = provMap.get(lowerId);
    if (!entry.hasStats) {
      entry.total += 1;
      if (typeof isItemActive === 'function' ? isItemActive(conn) : Boolean(conn?.isActive)) {
        entry.active += 1;
      }
    }
  });

  customNodes.forEach((node) => {
    const rawId = String(node?.id || '').trim();
    const lowerId = rawId.toLowerCase();
    if (!lowerId) return;
    const stat = findStat(rawId);
    if (!provMap.has(lowerId)) {
      const display = resolveDisplay(lowerId, node?.name || node?.prefix, 'openai');
      provMap.set(lowerId, {
        provId: rawId,
        name: display.name,
        iconKey: display.iconKey,
        active: Number(stat?.active) || 0,
        total: Number(stat?.total) || 0,
        hasStats: Boolean(stat),
        isPublic: false,
      });
    }
  });

  Object.keys(providerStats).forEach((rawId) => {
    const lowerId = String(rawId || '').trim().toLowerCase();
    if (!lowerId || provMap.has(lowerId)) return;
    const isCustom = lowerId.startsWith('openai-compatible-') || lowerId.startsWith('anthropic-compatible-');
    if (isCustom && !customNodeIds.has(lowerId)) return;
    const stat = findStat(rawId) || {};
    const display = resolveDisplay(lowerId, rawId, lowerId);
    provMap.set(lowerId, {
      provId: rawId,
      name: display.name,
      iconKey: display.iconKey,
      active: Number(stat.active) || 0,
      total: Number(stat.total) || 0,
      hasStats: true,
      isPublic: false,
    });
  });

  const openCodeMeta = catalog.find((p) => p.id === 'opencode' && p.authType === 'free');
  if (openCodeMeta) {
    const lowerId = openCodeMeta.id.toLowerCase();
    if (!provMap.has(lowerId)) {
      provMap.set(lowerId, {
        provId: openCodeMeta.id,
        name: openCodeMeta.name,
        iconKey: openCodeMeta.id,
        active: 0,
        total: 0,
        hasStats: false,
        isPublic: true,
      });
    } else {
      provMap.get(lowerId).isPublic = true;
    }
  }

  return Array.from(provMap.values())
    .map(({ provId, name, iconKey, active, total, isPublic }) => ({
      provId,
      name,
      iconKey,
      active,
      total,
      isPublic,
    }))
    .sort((a, b) => {
      const aOnline = a.active > 0 ? 1 : 0;
      const bOnline = b.active > 0 ? 1 : 0;
      if (bOnline !== aOnline) return bOnline - aOnline;
      if (b.active !== a.active) return b.active - a.active;
      if (Number(b.isPublic) !== Number(a.isPublic)) return Number(b.isPublic) - Number(a.isPublic);
      if (b.total !== a.total) return b.total - a.total;
      return a.name.localeCompare(b.name);
    });
}

function summarizeOverviewDailySlo(window24h) {
  if (!window24h || typeof window24h !== 'object') {
    return null;
  }
  const successful = Math.max(0, Number(window24h.successfulRequests) || 0);
  const errorCount = Math.max(0, Number(window24h.errorRequests) || 0);
  const known = successful + errorCount;
  return {
    successful,
    errorCount,
    known,
    successRate: known > 0 ? (successful * 100) / known : null,
  };
}
// === BENTO_HELPERS_END ===

let liveTokDecayTimer = null;
function computeObservedTokenRate(recentReqs = [], activeCount = 0, nowMs = Date.now(), liveTokPerSec = null) {
  if (typeof liveTokPerSec === 'number' && Number.isFinite(liveTokPerSec) && liveTokPerSec >= 0) {
    if (liveTokPerSec > 0) return String(Math.round(liveTokPerSec));
    return activeCount > 0 ? '...' : '0';
  }
  const timed = (Array.isArray(recentReqs) ? recentReqs : [])
    .map((req) => {
      const toks = Number(req?.completionTokens) || 0;
      const durMs = Number(req?.durationMs) || 0;
      const ts = req?.timestamp ? Date.parse(req.timestamp) : NaN;
      return { toks, durMs, ts };
    })
    .filter((entry) => entry.toks > 0 && entry.durMs > 0);

  const freshWindow = timed.filter((entry) => Number.isFinite(entry.ts) && (nowMs - entry.ts) >= -5000 && (nowMs - entry.ts) <= 10000);
  const sample = freshWindow.length > 0 ? freshWindow : (activeCount > 0 ? timed.slice(0, 3) : []);
  if (sample.length === 0) {
    return activeCount > 0 ? '...' : '0';
  }
  const sumToks = sample.reduce((sum, item) => sum + item.toks, 0);
  const sumMs = sample.reduce((sum, item) => sum + item.durMs, 0);
  if (sumMs <= 0) return activeCount > 0 ? '...' : '0';
  return String(Math.round((sumToks * 1000) / sumMs));
}

function updateLiveTokIndicators(rateText, activeCount = 0) {
  const title = activeCount > 0
    ? `${activeCount} in-flight request(s) · live output tok/s (5s window)`
    : 'Real-time output generation speed (5s sliding window)';
  const tokRateEl = document.querySelector('#realtime-tok-rate');
  if (tokRateEl) {
    tokRateEl.textContent = rateText;
    tokRateEl.title = title;
  }
  const topbarTokEl = document.querySelector('#topbar-tok-rate');
  if (topbarTokEl) topbarTokEl.textContent = rateText;
  const topbarPill = document.querySelector('#topbar-live-pill');
  if (topbarPill) topbarPill.title = title;

  if (liveTokDecayTimer) {
    clearTimeout(liveTokDecayTimer);
    liveTokDecayTimer = null;
  }
  if (activeCount === 0 && rateText !== '0') {
    liveTokDecayTimer = setTimeout(() => {
      liveTokDecayTimer = null;
      updateLiveTokIndicators('0', 0);
    }, 6000);
  }
}

let overviewTrendMetric = 'tokens';
let lastOverviewUsagePayload = null;

function buildOverviewEventRow(req = {}) {
  const isErr = req.status === 'error' || String(req.status).startsWith('4') || String(req.status).startsWith('5');
  const statusCode = (req.status === 'ok' || req.status === 'success') ? 200 : (req.status || 200);
  const statusColor = isErr ? 'var(--danger-text)' : 'var(--emerald)';
  const toks = (Number(req.promptTokens) || 0) + (Number(req.completionTokens) || 0);
  const pName = String(req.provider || 'gateway').toLowerCase();
  const cleanP = pName.startsWith('openai-compatible') ? 'custom' : (pName.startsWith('anthropic-compatible') ? 'anthropic' : pName);
  const timeStr = formatWIBTime(req.timestamp);
  const requestKey = String(req.id || `${req.timestamp}|${req.provider}|${req.model}|${req.account || ''}`);

  const row = document.createElement('div');
  row.className = `console-log-row overview-event-row live-stream-row ${isErr ? 'is-error live-row-err' : 'live-row-ok'}`;
  row.dataset.requestKey = requestKey;
  row.dataset.req = JSON.stringify(req);
  row.setAttribute('role', 'button');
  row.setAttribute('tabindex', '0');
  row.setAttribute('title', `Inspect trace: ${req.model || 'model'} (${statusCode})`);
  const displayModel = (req.publicModel && req.publicModel !== 'unknown') ? req.publicModel : (req.model || 'model');
  row.innerHTML = `
    <div class="overview-event-main">
      <span class="overview-event-status" style="color:${statusColor};">● ${escapeHtml(String(statusCode))}</span>
      <span class="method-tag post">POST</span>
      <strong class="overview-event-model">${escapeHtml(displayModel)}</strong>
    </div>
    <div class="overview-event-meta">
      <span class="prov-pill overview-event-provider ${escapeHtml(cleanP)}">${escapeHtml(cleanP)}</span>
      <span class="overview-event-tokens">${toks > 0 ? `${formatTokenCount(toks)}t` : '--'}</span>
      <span class="overview-event-time">${escapeHtml(timeStr)}</span>
    </div>
  `;
  const openInspector = () => {
    try {
      const parsed = JSON.parse(row.dataset.req || '{}');
      openPayloadInspectorDrawer(parsed);
    } catch {
      openPayloadInspectorDrawer(req);
    }
  };
  row.addEventListener('click', openInspector);
  row.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      openInspector();
    }
  });
  return row;
}

function renderOverviewTrendChart(usagePayload = {}, metric = overviewTrendMetric) {
  const container = document.querySelector('#overview-trend-chart');
  if (!container) return;
  const series = buildOverviewTrendSeries(usagePayload, metric);
  const signature = JSON.stringify(series);
  if (container.dataset.trendSignature === signature) return;
  container.dataset.trendSignature = signature;
  const noun = series.metric === 'requests' ? 'requests' : 'tokens';
  const exact = (value) => new Intl.NumberFormat('en-US').format(value);
  const range = series.bucket === 'days' ? 'Daily rollup (UTC)' : 'Hourly intervals (WIB)';
  const summaryEl = document.querySelector('#overview-trend-summary');
  const unitEl = document.querySelector('#overview-trend-unit');
  const rangeEl = document.querySelector('#overview-trend-range');
  if (summaryEl) {
    summaryEl.textContent = series.items.length ? exact(series.total) : '—';
    summaryEl.title = series.items.length ? `${exact(series.total)} ${noun}` : '';
  }
  if (unitEl) unitEl.textContent = noun;
  if (rangeEl) rangeEl.textContent = !series.items.length ? 'No data yet'
    : series.items.length === 1 ? 'One recorded interval' : range;
  container.dataset.trendMetric = series.metric;
  if (window.zyTelemetryCharts?.renderTrend) {
    window.zyTelemetryCharts.renderTrend(container, series);
  }
}

function bindOverviewTrendToggle() {
  const toggleGroup = document.querySelector('#overview-trend-toggle');
  if (!toggleGroup || toggleGroup.dataset.bound === '1') return;
  toggleGroup.dataset.bound = '1';
  toggleGroup.addEventListener('click', (event) => {
    const btn = event.target.closest('[data-trend-metric]');
    if (!btn) return;
    const nextMetric = btn.dataset.trendMetric === 'requests' ? 'requests' : 'tokens';
    overviewTrendMetric = nextMetric;
    toggleGroup.querySelectorAll('[data-trend-metric]').forEach((item) => {
      const isSelected = item.dataset.trendMetric === nextMetric;
      item.classList.toggle('active', isSelected);
      item.setAttribute('aria-selected', isSelected ? 'true' : 'false');
    });
    renderOverviewTrendChart(lastOverviewUsagePayload || {}, overviewTrendMetric);
  });
}

function renderOverviewBarChart(usagePayload = {}) {
  const container = document.querySelector('#overview-bar-chart');
  if (!container) return;
  const titleEl = document.querySelector('#overview-bar-title');
  if (titleEl) titleEl.textContent = 'Model & provider share';
  if (window.zyTelemetryCharts?.renderShare) {
    window.zyTelemetryCharts.renderShare(container, usagePayload);
  }
}

function renderOverviewProviderHealthTable(providersList = []) {
  const list = document.querySelector('#overview-provider-health-table');
  if (!list) return;
  if (providersList.length === 0) {
    list.innerHTML = `<div class="zy-chart-empty">No configured upstream providers</div>`;
    return;
  }
  list.innerHTML = providersList.map((p) => {
    const isOnline = p.active > 0;
    const isFree = !isOnline && p.isPublic;
    const statusClass = isOnline ? 'online' : (isFree ? 'free' : 'offline');
    const statusLabel = isOnline ? 'Optimal' : (isFree ? 'Public' : 'Idle');
    const ratioLabel = isFree ? 'Free' : `${p.active}/${Math.max(p.total, p.active)}`;
    return `
      <button type="button" class="bento-health-row" data-health-provider-id="${escapeHtml(p.provId)}">
        <span class="bento-health-left">
          <span class="bento-health-dot ${statusClass}" aria-hidden="true"></span>
          <span class="bento-health-icon">${renderProviderIcon(p.iconKey || p.provId)}</span>
          <span class="bento-health-name">${escapeHtml(p.name)}</span>
        </span>
        <span class="bento-health-right">
          <span class="bento-health-ratio">${escapeHtml(ratioLabel)}</span>
          <span class="bento-health-pill ${statusClass}">${statusLabel}</span>
        </span>
      </button>
    `;
  }).join('');
  list.querySelectorAll('[data-health-provider-id]').forEach((row) => {
    row.addEventListener('click', () => {
      const pid = row.dataset.healthProviderId;
      if (pid) setView(`provider/${pid}`);
    });
  });
}


function summarizeOverviewRouting(input) {
  const unique = new Map();
  for (const row of sortRecentRequests(input)) {
    if (!row || typeof row !== 'object') continue;
    const key = String(row.id || [row.timestamp, row.provider, row.model, row.account, row.status].join('|'));
    if (!unique.has(key)) unique.set(key, row);
    if (unique.size === 20) break;
  }
  const rows = [...unique.values()];
  const items = rows.map((request) => ({ request, status: topologyStatus(request) }));
  const errors = items.filter(({ status }) => status.tone === 'error');
  const successful = items.filter(({ status }) => status.tone === 'ok').length;
  const known = successful + errors.length;
  const durations = rows.map((r) => Number(r.durationMs)).filter((n) => Number.isFinite(n) && n > 0);
  return { rows, errors, successful, unknown: rows.length - known,
    successRate: known ? (successful * 100) / known : null,
    averageMs: durations.length ? durations.reduce((a, b) => a + b, 0) / durations.length : null };
}

function renderOverviewDailyTokens(window24h, fallbackPayload = {}) {
  const has24h = window24h && typeof window24h === 'object';
  const promptTokens = has24h
    ? Number(window24h.promptTokens || 0)
    : Number(fallbackPayload.promptTokens ?? fallbackPayload.totalPromptTokens ?? 0);
  const completionTokens = has24h
    ? Number(window24h.completionTokens || 0)
    : Number(fallbackPayload.completionTokens ?? fallbackPayload.totalCompletionTokens ?? 0);
  const totalTokens = has24h
    ? Number(window24h.totalTokens ?? (promptTokens + completionTokens) ?? 0)
    : Number(fallbackPayload.totalTokens ?? (promptTokens + completionTokens) ?? 0);

  const totalTokensEl = document.querySelector('#cost-saved-value');
  if (totalTokensEl) {
    totalTokensEl.textContent = formatTokenCount(totalTokens);
    totalTokensEl.title = `${totalTokens.toLocaleString('en-US')} tokens (24h)`;
  }
  const tokenRatioEl = document.querySelector('#tokens-in-out-ratio');
  if (tokenRatioEl) {
    tokenRatioEl.textContent = (promptTokens > 0 || completionTokens > 0)
      ? `${formatTokenCount(promptTokens)} in / ${formatTokenCount(completionTokens)} out`
      : '0 tokens (24h)';
    tokenRatioEl.title = `${promptTokens.toLocaleString('en-US')} in / ${completionTokens.toLocaleString('en-US')} out (24h)`;
  }
  const heroStatTok = document.querySelector('#hero-stat-tokens');
  if (heroStatTok) {
    heroStatTok.textContent = `${formatTokenCount(totalTokens)} tok`;
    heroStatTok.title = `${totalTokens.toLocaleString('en-US')} tokens (24h)`;
  }
}

function renderOverviewRoutingHealth(source, window24h = lastOverviewUsagePayload?.window24h) {
  const available = Array.isArray(source);
  const { rows, errors, successful, unknown, successRate, averageMs } = summarizeOverviewRouting(source);
  const dailySlo = summarizeOverviewDailySlo(window24h);
  const activeSuccessRate = dailySlo ? dailySlo.successRate : successRate;
  const write = (selector, value) => {
    const el = document.querySelector(selector);
    if (el && el.textContent !== value) el.textContent = value;
  };
  const rate = document.querySelector('#slo-rate-value');
  if (rate) rate.classList.toggle('is-empty', activeSuccessRate === null);
  write('#slo-rate-value', activeSuccessRate === null
    ? (dailySlo || (available && rows.length === 0) ? 'No data yet' : 'Unavailable')
    : new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(activeSuccessRate) + '%');
  if (dailySlo) {
    write('#hero-slo-breakdown', dailySlo.known === 0
      ? 'No requests in last 24h'
      : `${dailySlo.successful.toLocaleString('en-US')} successful · ${dailySlo.errorCount.toLocaleString('en-US')} ${dailySlo.errorCount === 1 ? 'error' : 'errors'}`);
    write('#slo-total-reqs', dailySlo.known ? `${dailySlo.known.toLocaleString('en-US')} in 24h` : '');
    write('#slo-total-sub', dailySlo.known ? `Based on ${dailySlo.known.toLocaleString('en-US')} requests in last 24h` : '');
  } else {
    write('#hero-slo-breakdown', !available ? 'Request history unavailable' : !rows.length ? 'Waiting for a completed request' :
      ` ${successful} successful · ${errors.length} ${errors.length === 1 ? 'error' : 'errors'}${unknown ? ` · ${unknown} unknown` : ''}`.trim());
    write('#slo-total-reqs', rows.length ? ` ${rows.length} recent`.trim() : '');
    write('#slo-total-sub', rows.length ? ` Based on ${rows.length} recent requests`.trim() : '');
  }
  const count = document.querySelector('#slo-total-reqs');
  if (count) count.hidden = dailySlo ? !dailySlo.known : !rows.length;
  const latency = document.querySelector('#slo-avg-latency');
  if (latency) {
    latency.hidden = averageMs === null;
    if (averageMs !== null) write('#slo-avg-latency', ` ${formatSystemLatency(averageMs)} avg`.trim());
  }
  const latest = rows[0];
  write('#hero-stat-last', latest ? ` ${latest.model || latest.alias || latest.provider || 'Request'} (${topologyStatus(latest).label})`.trim() : 'No recent request');

  const issues = document.querySelector('#overview-routing-issues');
  if (issues) {
    const summary = !available ? 'Request history unavailable.' : !rows.length ? 'No requests recorded yet.' :
      errors.length ? `${errors.length} of ${rows.length} recent requests failed.` :
        unknown ? `No known errors in ${rows.length - unknown} classified requests.` :
        `All ${rows.length} recent routes healthy.`;
    issues.classList.toggle('has-issues', errors.length > 0);
    const dot = document.querySelector('#overview-issues-dot');
    if (dot) {
      dot.classList.toggle('amber', errors.length > 0);
      dot.classList.toggle('emerald', errors.length === 0);
    }
    write('#overview-issues-summary', summary);
    const list = document.querySelector('#overview-issues-list');
    if (list) {
      const markup = errors.slice(0, 3).map(({ request, status }) => `<li class="overview-issue-row">
          <div><strong>${escapeHtml(request.model || 'Model not recorded')}</strong><small>${escapeHtml(request.provider || 'Provider not recorded')}${request.timestamp ? ' · ' + escapeHtml(formatWIBTime(request.timestamp)) : ''}</small></div>
          <span class="route-explorer-badge is-error">${escapeHtml(status.label)}</span>
        </li>`).join('');
      if (list._overviewMarkup !== markup) {
        list.innerHTML = markup;
        list._overviewMarkup = markup;
      }
      list.hidden = !errors.length;
    }
  }

  const heroRoutesEl = document.querySelector('#overview-live-routes');
  if (heroRoutesEl && window.zyTelemetryCharts?.renderHeroRoutes) {
    window.zyTelemetryCharts.renderHeroRoutes(heroRoutesEl, rows, (req) => {
      topologySelectedKey = topologyEventKey(req);
      setView('topology');
    });
  }
}

let lastOverviewLoadedAt = 0;

async function loadOverview() {
  if (isLoadingOverview) return;
  if (!hasDashboardAccess()) {
    renderFullLoginGate();
    return;
  }
  isLoadingOverview = true;
  try {
    const [providerPayload, usagePayload, systemPayload, topoPayload] = await Promise.all([
      request('/api/providers?summary=1&includeConnections=0').catch(() => ({ connections: [], nodes: [] })),
      request('/api/usage/stats?days=30&includeRecent=0').catch(() => ({})),
      request('/api/system/overview').catch(() => ({})),
      request('/api/topology/map').catch(() => ({}))
    ]);
    lastOverviewLoadedAt = Date.now();
    const nodesPayload = { nodes: Array.isArray(providerPayload?.nodes) ? providerPayload.nodes : [] };
    updateSystemOverview(systemPayload);
    const overviewGlobeCanvas = document.querySelector('#overview-globe-canvas');
    if (overviewGlobeCanvas && window.zyTopologyMap?.mountOverview) {
      latestTopologyMapPayload = topoPayload || latestTopologyMapPayload || {};
      window.zyTopologyMap.mountOverview(
        overviewGlobeCanvas,
        document.querySelector('#overview-globe-overlay'),
        latestTopologyMapPayload
      );
    }
    const providers = providerPayload.connections || [];
    const customNodes = nodesPayload.nodes || [];
    const providerStats = providerPayload.stats || providerPayload.providerStats || {};
    const openCodeMeta = KNOWN_PROVIDER_CATALOG.find((provider) => provider.id === 'opencode' && provider.authType === 'free');
    const findProviderStat = (providerID) => {
      const rawID = String(providerID || '').trim();
      const lowerID = rawID.toLowerCase();
      if (providerStats[lowerID]) return providerStats[lowerID];
      if (providerStats[rawID]) return providerStats[rawID];
      const match = Object.entries(providerStats).find(([key]) => key.toLowerCase() === lowerID);
      return match ? match[1] : null;
    };
    const statForProvider = (providerID) => findProviderStat(providerID) || { active: 0, total: 0 };
    const customNodeIds = new Set(customNodes.map((n) => String(n.id || '').toLowerCase()));
    const customNodeMap = new Map(customNodes.map((node) => [String(node.id || '').toLowerCase(), node]));
    // Hide stale custom connections whose provider node was already deleted.
    const meshProviders = providers.filter((connection) => {
      const provider = String(connection.provider || '').toLowerCase();
      const isCustom = provider.startsWith('openai-compatible-') || provider.startsWith('anthropic-compatible-');
      return !isCustom || customNodeIds.has(provider);
    });
    const nodeNameMap = new Map();
    customNodes.forEach((n) => {
      const name = String(n.name || n.prefix || 'Custom Node').split('(')[0].trim();
      nodeNameMap.set(n.id.toLowerCase(), name);
      if (n.prefix) nodeNameMap.set(n.prefix.toLowerCase(), name);
    });
    const topoActiveList = Array.isArray(topoPayload?.activeRequests) ? topoPayload.activeRequests : [];
    const usageActiveList = Array.isArray(usagePayload.activeRequests) && usagePayload.activeRequests.length ? usagePayload.activeRequests : topoActiveList;
    const active = usageActiveList.reduce((sum, item) => sum + (item.count || 0), 0);
    const promptTokens = Number(usagePayload.promptTokens ?? usagePayload.totalPromptTokens ?? 0);
    const completionTokens = Number(usagePayload.completionTokens ?? usagePayload.totalCompletionTokens ?? 0);
    const totalTokens = Number(usagePayload.totalTokens ?? (promptTokens + completionTokens) ?? 0);
    const statsActiveCount = Object.values(providerStats).reduce((sum, item) => sum + (Number(item?.active) || 0), 0);
    const activeConnsCount = Object.keys(providerStats).length > 0 ? statsActiveCount : providers.filter(isItemActive).length;
    const providerKey = (connection) => String(connection?.provider || '').trim().toLowerCase();
    const totalUpstreamProviders = new Set([
      ...meshProviders.map(providerKey).filter(Boolean),
      ...customNodes.map((node) => String(node.id || '').trim().toLowerCase()).filter(Boolean),
      ...Object.keys(providerStats).map((key) => key.toLowerCase()),
      ...(openCodeMeta ? ['opencode'] : []),
    ]);
    const activeUpstreamProviders = new Set([
      ...meshProviders.filter(isItemActive).map(providerKey).filter(Boolean),
      ...Object.entries(providerStats).filter(([, item]) => Number(item?.active) > 0).map(([key]) => key.toLowerCase()),
    ]);

    // 1. Real-time observed output tok/s (reuse topology recent events to avoid duplicate DB pull)
    const recentReqs = (Array.isArray(usagePayload.recentRequests) && usagePayload.recentRequests.length)
      ? usagePayload.recentRequests
      : (Array.isArray(topoPayload?.events) ? topoPayload.events : []);
    const liveServerTPS = typeof usagePayload.liveTokPerSec === 'number' ? usagePayload.liveTokPerSec : null;
    const observedTokRate = computeObservedTokenRate(recentReqs, active, Date.now(), liveServerTPS);
    updateLiveTokIndicators(observedTokRate, active);

    updateHeaderLiveDate();
    bindOverviewTrendToggle();
    lastOverviewUsagePayload = { ...usagePayload, recentRequests: recentReqs };
    renderOverviewRoutingHealth(recentReqs, usagePayload.window24h);
    renderOverviewTrendChart(usagePayload, overviewTrendMetric);
    renderOverviewBarChart(usagePayload);
    const sortedOverviewProviders = sortOverviewProviders(providerPayload, nodesPayload);
    renderOverviewProviderHealthTable(sortedOverviewProviders);

    // 2. Real 24h Daily Token Usage from SQLite
    renderOverviewDailyTokens(usagePayload.window24h, usagePayload);

    // 3. Upstream Nodes Card V2
    const nodesCountEl = document.querySelector('#providers-count-v2');
    if (nodesCountEl) {
      nodesCountEl.textContent = `${activeUpstreamProviders.size}/${totalUpstreamProviders.size}`;
    }
    const activeAccountsTxt = document.querySelector('#active-accounts-txt');
    if (activeAccountsTxt) {
      activeAccountsTxt.textContent = `${activeConnsCount} Active Account(s)`;
    }

    updateProvidersBadge(providerPayload);

    // 4. Supplemental gateway metrics
    const heroStatProv = document.querySelector('#hero-stat-providers');
    const heroStatKeys = document.querySelector('#hero-stat-keys');

    if (heroStatProv) {
      heroStatProv.textContent = `${totalUpstreamProviders.size} Prov · ${activeConnsCount} Acct`;
    }
    if (heroStatKeys) {
      const activeKeysCount = Number(topoPayload?.ingressSummary?.totalActiveKeys ?? 0);
      heroStatKeys.textContent = `${activeKeysCount.toLocaleString()} Gateway Key${activeKeysCount === 1 ? '' : 's'}`;
    }

    const overviewStreamBox = document.querySelector('#overview-recent-stream-box');
    if (recentReqs.length > 0) {
      // Populate Overview Event Activity Box (up to 5 clickable traces)
      if (overviewStreamBox) {
        overviewStreamBox.innerHTML = '';
        recentReqs.slice(0, 5).forEach((req) => {
          overviewStreamBox.appendChild(buildOverviewEventRow(req));
        });
      }
    } else {
      if (overviewStreamBox) {
        overviewStreamBox.innerHTML = `
          <div class="console-log-row overview-event-row overview-event-placeholder">
            <span class="console-log-time">[LIVE]</span>
            <span>No routed traffic recorded yet</span>
          </div>
        `;
      }
    }

  } catch (error) {
    if (error.status === 401 || (error.message && error.message.includes('401'))) {
      renderFullLoginGate();
    } else {
      console.debug('[zyrouter] overview data unavailable', error.message);
    }
  } finally {
    isLoadingOverview = false;
  }
}

let liveStreamInitialized = false;
const seenLiveStreamRequestIds = new Set();

const streamListeners = new Set();
let globalStreamController = null;
let streamReconnectTimer = null;
let hiddenStreamCloseTimer = null;
let lastTopologyMapSyncAt = 0;

function closeGlobalStream() {
  clearTimeout(streamReconnectTimer);
  streamReconnectTimer = null;
  if (globalStreamController) {
    globalStreamController.abort();
    globalStreamController = null;
  }
}

function ensureGlobalStream() {
  if (globalStreamController) return;
  if (!hasDashboardAccess() || document.hidden) return;

  const controller = new AbortController();
  globalStreamController = controller;
  const streamPath = `${apiBase}/api/usage/stream`;

  fetch(streamPath, { headers: getHeaders(), signal: controller.signal }).then(async (response) => {
    if (!response.ok || !response.body) throw new Error(`${response.status} ${response.statusText}`);
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    while (!controller.signal.aborted) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      const events = buffer.split('\n\n');
      buffer = events.pop();
      events.forEach((event) => {
        event.split('\n')
          .filter((line) => line.startsWith('data: '))
          .forEach((line) => {
            const raw = line.slice(6).trim();
            if (!raw || raw === '[DONE]' || raw === 'ping' || raw === '200 OK') return;
            let parsed = raw;
            try {
              parsed = JSON.parse(raw);
            } catch {}
            streamListeners.forEach((fn) => {
              try { fn(parsed); } catch (e) { console.debug('[zyrouter] stream callback err', e); }
            });
          });
      });
    }
  }).catch((error) => {
    if (!controller.signal.aborted) {
      console.debug('[zyrouter] global stream disconnected, reconnecting in 2s...', error.message);
    }
  }).finally(() => {
    if (globalStreamController === controller) {
      globalStreamController = null;
    }
    if (!controller.signal.aborted && hasDashboardAccess() && !document.hidden) {
      clearTimeout(streamReconnectTimer);
      streamReconnectTimer = setTimeout(ensureGlobalStream, 2000);
    }
  });
}

function startStream(path, onMessage) {
  if (typeof onMessage === 'function') {
    streamListeners.add(onMessage);
  }
  ensureGlobalStream();
  return () => {
    if (typeof onMessage === 'function') {
      streamListeners.delete(onMessage);
    }
  };
}
document.addEventListener('click', (event) => {
  const trigger = event.target.closest('[data-view]');
  if (!trigger) return;
  const navGroup = trigger.dataset.navGroup;
  if (navGroup && window.zyNavShell) {
    const currentHash = window.location.hash.slice(1) || 'overview';
    const currentGroup = window.zyNavShell.resolveGroup(currentHash);
    if (navGroup === currentGroup) {
      // HIG Law #5: re-tapping active peer tab returns to its root sub-view
      setView(trigger.dataset.view);
    } else {
      setView(window.zyNavShell.getLastSubView(navGroup));
    }
    return;
  }
  setView(trigger.dataset.view);
});
document.querySelector('#refresh-button')?.addEventListener('click', () => {
  const activeView = window.location.hash.slice(1) || 'overview';
  if (activeView === 'overview') {
    loadOverview();
  } else if (activeView === 'topology') {
    refreshTopologyMapInPlace();
  } else {
    renderView(activeView);
  }
});
document.querySelector('#btn-system-overview-refresh')?.addEventListener('click', loadSystemOverview);
document.querySelectorAll('.avatar').forEach((avatarBtn) => {
  avatarBtn.addEventListener('click', async () => {
    const confirmed = await showConfirmModal({
      title: 'Sign Out of Dashboard',
      kicker: 'Session security',
      message: 'Are you sure you want to log out of this dashboard session? You will need your dashboard password to sign in again.',
      confirmText: 'Sign Out',
      danger: false
    });
    if (confirmed) {
      await fetch(`${apiBase}/api/auth/logout`, { method: 'POST', headers: getHeaders() }).catch(() => {});
      dashboardAuthenticated = false;
      setAuthToken(null);
      // Lock the current view immediately. The delayed reload is only a
      // secondary reset; it must not leave private dashboard data visible while
      // the browser is waiting for navigation.
      if (globalStreamController) {
        globalStreamController.abort();
        globalStreamController = null;
      }
      clearTimeout(streamReconnectTimer);
      if (overviewAutoRefreshTimer) {
        clearInterval(overviewAutoRefreshTimer);
        overviewAutoRefreshTimer = null;
      }
      renderFullLoginGate();
      showToast('Signed out of dashboard', 'info');
      setTimeout(() => window.location.reload(), 400);
    }
  });
});

startStream('/api/usage/stream', (payload) => {
  if (!hasDashboardAccess() || !payload) return;

  const active = Array.isArray(payload.activeRequests) ? payload.activeRequests.reduce((sum, item) => sum + (item.count || 0), 0) : 0;
  const streamRecent = Array.isArray(payload.recentRequests) && payload.recentRequests.length > 0
    ? payload.recentRequests
    : (cachedUsagePayload?.recentRequests || []);
  const liveServerTPS = typeof payload.liveTokPerSec === 'number' ? payload.liveTokPerSec : null;
  const computedTokRate = computeObservedTokenRate(streamRecent, active, Date.now(), liveServerTPS);
  updateLiveTokIndicators(computedTokRate, active);
  if (Array.isArray(payload.recentRequests) && payload.recentRequests.length) {
    renderOverviewRoutingHealth([...payload.recentRequests, ...(lastOverviewUsagePayload?.recentRequests || [])]);
  }

  const hadStreamInitialized = liveStreamInitialized;
  liveStreamInitialized = true;

  if (Array.isArray(payload.recentRequests) && payload.recentRequests.length > 0) {
    const sortedRecent = sortRecentRequests(payload.recentRequests);
    const topReq = sortedRecent[0];
    if (!hadStreamInitialized) {
      sortedRecent.forEach((item) => {
        const sid = String(item.id || `${item.timestamp}_${item.provider}_${item.model}`);
        seenLiveStreamRequestIds.add(sid);
      });
    } else {
      const topStreamId = String(topReq.id || `${topReq.timestamp}_${topReq.provider}_${topReq.model}`);
      if (!seenLiveStreamRequestIds.has(topStreamId)) {
        seenLiveStreamRequestIds.add(topStreamId);
        if (seenLiveStreamRequestIds.size > 120) {
          const oldest = seenLiveStreamRequestIds.values().next().value;
          seenLiveStreamRequestIds.delete(oldest);
        }
        const curHash = window.location.hash.slice(1) || 'overview';
        if (curHash === 'overview') {
          window.zyTopologyMap?.pulseOverviewRequest?.(topReq);
        }
        if (curHash === 'topology' && !document.hidden) {
          window.zyMultiverseTimeline?.pulseRequest?.(topReq);
          // Throttle full /api/topology/map re-syncs to at most once every 6s so
          // high-traffic gateways never hammer bandwidth while keeping 3D photons instant.
          const elapsed = Date.now() - lastTopologyMapSyncAt;
          const delay = elapsed >= 6000 ? 350 : (6000 - elapsed);
          if (!topologyRefreshTimer) {
            const generation = ++topologyRefreshGeneration;
            topologyRefreshTimer = setTimeout(async () => {
              topologyRefreshTimer = null;
              if (window.location.hash !== '#topology' || document.hidden) return;
              lastTopologyMapSyncAt = Date.now();
              const payload = await refreshTopologyMapInPlace();
              if (window.location.hash !== '#topology' || generation !== topologyRefreshGeneration) return;
              showTopologyRequestEffect(lookupTopologyStreamEvent(payload, topReq) || topReq);
            }, delay);
          }
        }
      }
    }

    // 1. Update In-Memory Cache for Usage Ledger
    if (cachedUsagePayload) {
      if (!Array.isArray(cachedUsagePayload.recentRequests)) cachedUsagePayload.recentRequests = [];
      const topId = topReq.id || `${topReq.timestamp}_${topReq.model}`;
      const isDupe = cachedUsagePayload.recentRequests.some(r => r.id === topId || (r.timestamp === topReq.timestamp && r.model === topReq.model && r.promptTokens === topReq.promptTokens));
      if (!isDupe) {
        cachedUsagePayload.recentRequests.unshift({ ...topReq, id: topId });
        cachedUsagePayload.totalRequests = (cachedUsagePayload.totalRequests || 0) + 1;
        const pToks = Number(topReq.promptTokens || 0);
        const cToks = Number(topReq.completionTokens || 0);
        cachedUsagePayload.totalTokens = (cachedUsagePayload.totalTokens || 0) + pToks + cToks;
        if (topReq.cost) cachedUsagePayload.totalCost = (cachedUsagePayload.totalCost || 0) + topReq.cost;
      }
    }

    // 2. Real-time Live DOM Sync on #usage view (Cards, Sparklines, Table)
    const totalReqEl = document.querySelector('#usage-total-requests');
    if (totalReqEl && cachedUsagePayload) {
      totalReqEl.textContent = Number(cachedUsagePayload.totalRequests || 0).toLocaleString();
    }

    const totalTokEl = document.querySelector('#usage-total-tokens');
    if (totalTokEl && cachedUsagePayload) {
      const tt = Number(cachedUsagePayload.totalTokens || 0);
      totalTokEl.textContent = formatTokenCount(tt);
      totalTokEl.title = `${tt.toLocaleString('en-US')} tokens`;
    }

    const totalCostEl = document.querySelector('#usage-total-cost');
    if (totalCostEl && cachedUsagePayload) {
      totalCostEl.textContent = `$${Number(cachedUsagePayload.totalCost || 0).toFixed(4)}`;
    }

    const countBadge = document.querySelector('#usage-recent-count-badge');
    if (countBadge && cachedUsagePayload && cachedUsagePayload.recentRequests) {
      countBadge.textContent = `${cachedUsagePayload.recentRequests.length} RECENT`;
    }

    // The global stream is the single owner of live Usage Ledger rows. The
    // logs view has its own callback for the console table, so deduplicate by
    // request ID before touching the ledger DOM.
    const usageTbody = document.querySelector('#usage-recent-tbody');
    const usageFilterForm = document.querySelector('#usage-filters');
    const unfilteredUsage = usageFilterForm?.elements.namedItem('days')?.value === 'all' &&
      !usageFilterForm.elements.namedItem('provider')?.value.trim() &&
      !usageFilterForm.elements.namedItem('model')?.value.trim() && !usageHistoryCursor;
    if (usageTbody && unfilteredUsage && topReq && topReq.model) {
      const requestKey = String(topReq.id || `${topReq.timestamp}|${topReq.provider}|${topReq.model}|${topReq.account || ''}`);
      const alreadyRendered = Array.from(usageTbody.querySelectorAll('tr[data-request-key]')).some((row) => row.dataset.requestKey === requestKey);
      if (!alreadyRendered) {
        const emptyTr = usageTbody.querySelector('td[colspan]');
        if (emptyTr) emptyTr.closest('tr').remove();
        const timeStr = formatWIBTime(topReq.timestamp);
        const dateStr = formatWIBDate(topReq.timestamp);
        const pToks = Number(topReq.promptTokens || 0);
        const cToks = Number(topReq.completionTokens || 0);
        const toks = pToks + cToks;
        const isErr = topReq.status === 'error' || String(topReq.status).startsWith('4') || String(topReq.status).startsWith('5');
        const displayStatus = (topReq.status === 'ok' || topReq.status === 'success') ? '200' : String(topReq.status || 200);
        const displayModel = (topReq.publicModel && topReq.publicModel !== 'unknown') ? topReq.publicModel : (topReq.model || '--');
        const proxyName = topReq.proxy || 'Direct';
        const clientIdentity = topReq.clientIdentity || 'Unknown Client';
        const clientUser = topReq.clientUser || '';
        const clientTitle = [clientIdentity, clientUser].filter(Boolean).join(' · ');
        const clientIP = topReq.clientIp || '';
        const clientSource = topReq.clientSource || '';
        const clientMeta = [clientIP, clientSource].filter(Boolean).join(' · ') || '--';
        const tr = document.createElement('tr');
        tr.dataset.requestKey = requestKey;
        tr.className = `live-stream-row ${isErr ? 'live-row-err' : 'live-row-ok'}`;
        tr.innerHTML = `
          <td><div style="font-family:var(--mono); line-height:1.2;"><span style="font-size:12px; color:var(--text-bright); font-weight:500;">${escapeHtml(timeStr)}</span><small style="display:block; font-size:12px; color:var(--muted);">${escapeHtml(dateStr)}</small></div></td>
          <td><code class="model-id-code" style="font-size:12px;">${escapeHtml(displayModel)}</code></td>
          <td><div style="line-height:1.25;"><strong style="color:var(--text-bright); font-size:12px;">${escapeHtml(topReq.provider || '--')}</strong><small style="display:block; font-size:12px; font-family:var(--mono); color:var(--muted); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; max-width:180px;">${escapeHtml(withProviderNames(topReq.account || topReq.connectionId || '--'))}</small></div></td>
          <td><div style="line-height:1.25;"><span class="table-badge ${proxyName !== 'Direct' && proxyName !== '--' ? 'purple' : ''}">${escapeHtml(proxyName)}</span>${topReq.strategy ? `<small class="ui-mono-muted" style="display:block; font-size:12px;  margin-top:2px;">${escapeHtml(topReq.strategy)}</small>` : ''}</div></td>
          <td><div style="line-height:1.3; max-width:230px;"><strong style="display:block; color:var(--text-bright); font-size:12px; white-space:nowrap; overflow:hidden; text-overflow:ellipsis;" title="${escapeHtml(clientTitle)}">${escapeHtml(clientIdentity)}${clientUser ? ` <span style="font-weight:500; color:var(--muted);">(${escapeHtml(clientUser)})</span>` : ''}</strong><small style="display:block; font-size:12px; font-family:var(--mono); color:var(--muted); white-space:nowrap; overflow:hidden; text-overflow:ellipsis;" title="${escapeHtml(clientMeta)}">${escapeHtml(clientMeta)}</small></div></td>
          <td><span class="table-cell-mono" style="font-size:12px; color:var(--text);">${toks > 0 ? toks.toLocaleString() : '--'}</span></td>
          <td style="text-align:right;"><span class="table-badge ${isErr ? 'inactive' : 'active'} live-badge-ping">${escapeHtml(displayStatus)}</span></td>
        `;
        usageTbody.insertBefore(tr, usageTbody.firstChild);
        while (usageTbody.children.length > usageRecentPageSize) usageTbody.removeChild(usageTbody.lastChild);
      }
    }

    // 2. Live prepend to Overview Event Activity Box (capped at 5 clickable traces)
    const overviewStreamBox = document.querySelector('#overview-recent-stream-box');
    if (overviewStreamBox && topReq && topReq.model) {
      const requestKey = String(topReq.id || `${topReq.timestamp}|${topReq.provider}|${topReq.model}|${topReq.account || ''}`);
      const alreadyShown = Array.from(overviewStreamBox.querySelectorAll('[data-request-key]')).some((row) => row.dataset.requestKey === requestKey);
      if (!alreadyShown) {
        overviewStreamBox.querySelector('.overview-event-placeholder')?.remove();
        const itemEl = buildOverviewEventRow(topReq);
        overviewStreamBox.insertBefore(itemEl, overviewStreamBox.firstChild);
        while (overviewStreamBox.children.length > 5) {
          overviewStreamBox.removeChild(overviewStreamBox.lastChild);
        }
        if (lastOverviewUsagePayload) {
          if (!Array.isArray(lastOverviewUsagePayload.recentRequests)) lastOverviewUsagePayload.recentRequests = [];
          const hasInOverview = lastOverviewUsagePayload.recentRequests.some((r) => (r.id && r.id === topReq.id) || (r.timestamp === topReq.timestamp && r.model === topReq.model));
          if (!hasInOverview) {
            lastOverviewUsagePayload.recentRequests.unshift(topReq);
            lastOverviewUsagePayload.totalRequests = (Number(lastOverviewUsagePayload.totalRequests) || 0) + 1;
            const addedPrompt = Number(topReq.promptTokens) || 0;
            const addedComp = Number(topReq.completionTokens) || 0;
            const addedTokens = addedPrompt + addedComp;
            lastOverviewUsagePayload.totalTokens = (Number(lastOverviewUsagePayload.totalTokens) || 0) + addedTokens;
            if (lastOverviewUsagePayload.window24h && typeof lastOverviewUsagePayload.window24h === 'object') {
              const w24 = lastOverviewUsagePayload.window24h;
              if (topologyStatus(topReq).tone === 'error') {
                w24.errorRequests = (Number(w24.errorRequests) || 0) + 1;
              } else {
                w24.successfulRequests = (Number(w24.successfulRequests) || 0) + 1;
              }
              w24.totalRequests = (Number(w24.successfulRequests) || 0) + (Number(w24.errorRequests) || 0);
              w24.promptTokens = (Number(w24.promptTokens) || 0) + addedPrompt;
              w24.completionTokens = (Number(w24.completionTokens) || 0) + addedComp;
              w24.totalTokens = w24.promptTokens + w24.completionTokens;
            }
            renderOverviewDailyTokens(lastOverviewUsagePayload.window24h, lastOverviewUsagePayload);
            renderOverviewRoutingHealth(lastOverviewUsagePayload.recentRequests, lastOverviewUsagePayload.window24h);
            if (!Array.isArray(lastOverviewUsagePayload.daily) || lastOverviewUsagePayload.daily.length < 2) {
              renderOverviewTrendChart(lastOverviewUsagePayload, overviewTrendMetric);
              renderOverviewBarChart(lastOverviewUsagePayload);
            }
          }
        }
      }
    }
  }
});

async function bootstrapDashboardAuth() {
  try {
    const response = await fetch(`${apiBase}/api/auth/status`, { credentials: 'same-origin' });
    const status = await response.json().catch(() => ({}));
    dashboardAuthenticated = response.ok && status.authenticated === true;
  } catch {
    dashboardAuthenticated = false;
  }

  if (dashboardAuthenticated) {
    document.querySelector('#full-login-overlay')?.remove();
    const settings = await request('/api/settings').catch(() => null);
    if (settings) applyDashboardCustomization(settings);
    ensureGlobalStream();
    setView(window.location.hash.slice(1) || 'overview');
  } else {
    renderFullLoginGate();
  }
}

initThemeControls();
initCommandPalette();
bootstrapDashboardAuth();

// Periodically refresh Overview state when visible (60s; live events & TPS arrive via SSE).
function startOverviewAutoRefresh() {
  if (overviewAutoRefreshTimer) return;
  overviewAutoRefreshTimer = window.setInterval(() => {
    if (document.hidden) return;
    const currentView = window.location.hash.slice(1).split('/')[0] || 'overview';
    if (currentView === 'overview' && hasDashboardAccess()) loadOverview();
  }, 60000);
}

// Pause live SSE after 15s in background to prevent idle bandwidth burn; resume immediately on return.
document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    clearTimeout(hiddenStreamCloseTimer);
    hiddenStreamCloseTimer = setTimeout(() => {
      if (document.hidden) closeGlobalStream();
    }, 15000);
  } else {
    clearTimeout(hiddenStreamCloseTimer);
    hiddenStreamCloseTimer = null;
    if (hasDashboardAccess()) {
      ensureGlobalStream();
      const currentView = window.location.hash.slice(1).split('/')[0] || 'overview';
      if (currentView === 'overview' && (Date.now() - lastOverviewLoadedAt) >= 60000) {
        loadOverview();
      }
    }
  }
});

startOverviewAutoRefresh();

// ─────────────────────────────────────────────────────────────
// Universal Modern Glassmorphic <select> Enhancer
// ─────────────────────────────────────────────────────────────
(() => {
  let activePortal = null;

  const closeActivePortal = () => {
    if (!activePortal) return;
    const { menu, wrap, onDocClick, onKey, onScroll } = activePortal;
    document.removeEventListener('mousedown', onDocClick, true);
    document.removeEventListener('keydown', onKey, true);
    window.removeEventListener('scroll', onScroll, true);
    window.removeEventListener('resize', closeActivePortal);
    wrap.classList.remove('open');
    wrap.querySelector('.zy-select-trigger')?.setAttribute('aria-expanded', 'false');
    menu.remove();
    activePortal = null;
  };

  function enhanceSelectElement(selectEl) {
    if (!selectEl || selectEl.tagName !== 'SELECT') return;
    if (selectEl.multiple || selectEl.dataset.nativeSelect === 'true') return;
    if (selectEl.dataset.zySelectEnhanced === '1') return;
    if (selectEl.closest('.zy-select-wrap')) return;

    selectEl.dataset.zySelectEnhanced = '1';

    const wrap = document.createElement('div');
    const isCompact = selectEl.classList.contains('console-prov-select') || selectEl.closest('.ui-row');
    wrap.className = `zy-select-wrap${isCompact ? ' zy-select-compact' : ''}`;
    if (selectEl.style.flex) wrap.style.flex = selectEl.style.flex;
    if (selectEl.style.minWidth) wrap.style.minWidth = selectEl.style.minWidth;

    const trigger = document.createElement('button');
    trigger.type = 'button';
    trigger.className = 'zy-select-trigger';
    trigger.setAttribute('aria-haspopup', 'listbox');
    trigger.setAttribute('aria-expanded', 'false');
    trigger.innerHTML = `<span class="zy-select-label"></span><span class="zy-select-caret" aria-hidden="true">&#9662;</span>`;

    const labelSpan = trigger.querySelector('.zy-select-label');

    const syncTrigger = () => {
      const opt = selectEl.options[selectEl.selectedIndex];
      labelSpan.textContent = opt ? opt.textContent : (selectEl.getAttribute('placeholder') || 'Select...');
      trigger.disabled = Boolean(selectEl.disabled);
      wrap.style.display = selectEl.style.display === 'none' ? 'none' : '';
    };

    selectEl.parentNode.insertBefore(wrap, selectEl);
    wrap.appendChild(selectEl);
    wrap.appendChild(trigger);
    selectEl.classList.add('zy-select-native');
    syncTrigger();

    selectEl.addEventListener('change', syncTrigger);
    // Setting select.value from code fires no event, so refresh the label here.
    const nativeValue = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value');
    Object.defineProperty(selectEl, 'value', {
      configurable: true,
      get() { return nativeValue.get.call(this); },
      set(next) { nativeValue.set.call(this, next); syncTrigger(); }
    });
    const selectObserver = new MutationObserver(syncTrigger);
    selectObserver.observe(selectEl, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['disabled', 'style']
    });

    trigger.addEventListener('click', (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (selectEl.disabled) return;

      if (activePortal && activePortal.selectEl === selectEl) {
        closeActivePortal();
        return;
      }
      closeActivePortal();

      const menu = document.createElement('div');
      menu.className = 'zy-select-portal-menu';

      const allOpts = Array.from(selectEl.options);
      const hasSearch = allOpts.length > 6;

      let searchInput = null;
      if (hasSearch) {
        const searchWrap = document.createElement('div');
        searchWrap.className = 'zy-select-portal-search-wrap';
        searchInput = document.createElement('input');
        searchInput.type = 'text';
        searchInput.className = 'zy-select-portal-search';
        searchInput.placeholder = 'Filter options…';
        searchWrap.appendChild(searchInput);
        menu.appendChild(searchWrap);
      }

      const listEl = document.createElement('div');
      listEl.className = 'zy-select-portal-list';
      listEl.setAttribute('role', 'listbox');
      menu.appendChild(listEl);

      const renderOptions = (q = '') => {
        const cleanQ = q.trim().toLowerCase();
        listEl.innerHTML = '';
        let count = 0;

        const appendOptBtn = (opt) => {
          const text = opt.textContent || '';
          if (cleanQ && !text.toLowerCase().includes(cleanQ) && !String(opt.value).toLowerCase().includes(cleanQ)) {
            return;
          }
          count++;
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.setAttribute('role', 'option');
          const isSelected = opt.index === selectEl.selectedIndex;
          btn.setAttribute('aria-selected', String(isSelected));
          btn.className = `zy-select-option zy-select-portal-opt${isSelected ? ' selected' : ''}`;
          btn.disabled = Boolean(opt.disabled);
          btn.innerHTML = `<span style="min-width:0; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;">${escapeHtml(text)}</span>${isSelected ? '<span class="material-symbols-outlined" style="font-size:16px;" aria-hidden="true">check</span>' : ''}`;
          btn.onclick = () => {
            if (opt.disabled) return;
            const changed = selectEl.value !== opt.value;
            selectEl.value = opt.value;
            syncTrigger();
            closeActivePortal();
            trigger.focus();
            if (changed) {
              selectEl.dispatchEvent(new Event('change', { bubbles: true }));
              selectEl.dispatchEvent(new Event('input', { bubbles: true }));
            }
          };
          listEl.appendChild(btn);
        };

        Array.from(selectEl.children).forEach((child) => {
          if (child.tagName === 'OPTGROUP') {
            const groupOpts = Array.from(child.children).filter((o) => o.tagName === 'OPTION');
            const matching = groupOpts.filter((o) => !cleanQ || (o.textContent || '').toLowerCase().includes(cleanQ));
            if (matching.length > 0) {
              const gLabel = document.createElement('div');
              gLabel.className = 'alias-combo-group';
              gLabel.textContent = child.label || '';
              listEl.appendChild(gLabel);
              matching.forEach(appendOptBtn);
            }
          } else if (child.tagName === 'OPTION') {
            appendOptBtn(child);
          }
        });

        if (count === 0) {
          const empty = document.createElement('div');
          empty.className = 'alias-combo-empty';
          empty.textContent = 'No matching options';
          listEl.appendChild(empty);
        }
      };

      renderOptions('');
      document.body.appendChild(menu);
      wrap.classList.add('open');
      trigger.setAttribute('aria-expanded', 'true');

      const rect = trigger.getBoundingClientRect();
      const menuWidth = Math.max(rect.width, 200);
      const maxLeft = Math.max(8, window.innerWidth - menuWidth - 8);
      menu.style.width = `${Math.min(menuWidth, window.innerWidth - 16)}px`;
      menu.style.left = `${Math.min(rect.left, maxLeft)}px`;

      const menuHeight = Math.min(menu.offsetHeight || 300, 320);
      const spaceBelow = window.innerHeight - rect.bottom - 10;
      const spaceAbove = rect.top - 10;
      if (spaceBelow < menuHeight && spaceAbove > spaceBelow) {
        menu.style.top = `${Math.max(8, rect.top - menuHeight - 6)}px`;
      } else {
        menu.style.top = `${Math.min(window.innerHeight - menuHeight - 8, rect.bottom + 6)}px`;
      }

      if (searchInput) {
        searchInput.addEventListener('input', () => renderOptions(searchInput.value));
        setTimeout(() => searchInput.focus(), 0);
      }

      const onDocClick = (ev) => {
        if (!menu.contains(ev.target) && !wrap.contains(ev.target)) {
          closeActivePortal();
        }
      };
      const onKey = (ev) => {
        if (ev.key === 'Escape') {
          ev.stopPropagation();
          closeActivePortal();
          trigger.focus();
          return;
        }
        if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
          const items = Array.from(listEl.querySelectorAll('.zy-select-option:not(:disabled)'));
          if (!items.length) return;
          ev.preventDefault();
          const curIdx = items.findIndex((b) => b.classList.contains('is-focused'));
          const nextIdx = ev.key === 'ArrowDown'
            ? (curIdx < items.length - 1 ? curIdx + 1 : 0)
            : (curIdx > 0 ? curIdx - 1 : items.length - 1);
          items.forEach((b, i) => b.classList.toggle('is-focused', i === nextIdx));
          items[nextIdx].scrollIntoView({ block: 'nearest' });
          return;
        }
        if (ev.key === 'Enter') {
          const focused = listEl.querySelector('.zy-select-option.is-focused:not(:disabled)');
          if (focused) {
            ev.preventDefault();
            focused.click();
          }
        }
      };
      const onScroll = (ev) => {
        if (menu.contains(ev.target)) return;
        closeActivePortal();
      };

      document.addEventListener('mousedown', onDocClick, true);
      document.addEventListener('keydown', onKey, true);
      window.addEventListener('scroll', onScroll, true);
      window.addEventListener('resize', closeActivePortal);

      activePortal = { selectEl, menu, wrap, onDocClick, onKey, onScroll };
    });
  }

  function enhanceAllSelects(root = document) {
    if (!root || !root.querySelectorAll) return;
    root.querySelectorAll('select').forEach(enhanceSelectElement);
  }

  const domObserver = new MutationObserver((mutations) => {
    for (const m of mutations) {
      for (const node of m.addedNodes) {
        if (node.nodeType !== 1) continue;
        if (node.tagName === 'SELECT') {
          enhanceSelectElement(node);
        } else if (node.querySelectorAll) {
          enhanceAllSelects(node);
        }
      }
    }
  });

  if (document.body) {
    enhanceAllSelects(document.body);
    domObserver.observe(document.body, { childList: true, subtree: true });
  } else {
    document.addEventListener('DOMContentLoaded', () => {
      enhanceAllSelects(document.body);
      domObserver.observe(document.body, { childList: true, subtree: true });
    });
  }
})();

// ─────────────────────────────────────────────────────────────
// Smoke Cursor Trail (Fixed Viewport Overlay)
// ─────────────────────────────────────────────────────────────
(() => {
  if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    return;
  }
  const canvas = document.createElement('canvas');
  canvas.id = 'zy-smoke-trail';
  const ctx = canvas.getContext('2d');
  const mountCanvas = () => {
    if (!canvas.parentNode && document.body) document.body.appendChild(canvas);
  };
  if (document.body) mountCanvas();
  else document.addEventListener('DOMContentLoaded', mountCanvas);

  const resizeCanvas = () => {
    canvas.width = window.innerWidth;
    canvas.height = window.innerHeight;
  };
  resizeCanvas();
  window.addEventListener('resize', resizeCanvas, { passive: true });

  const makeSmokeSprite = (isLight) => {
    const c = document.createElement('canvas');
    c.width = 64;
    c.height = 64;
    const g = c.getContext('2d');
    if (g) {
      const grad = g.createRadialGradient(32, 32, 0, 32, 32, 32);
      if (isLight) {
        grad.addColorStop(0, 'rgba(59, 130, 246, 0.16)');
        grad.addColorStop(0.5, 'rgba(100, 116, 139, 0.09)');
        grad.addColorStop(1, 'rgba(100, 116, 139, 0)');
      } else {
        grad.addColorStop(0, 'rgba(186, 230, 253, 0.22)');
        grad.addColorStop(0.45, 'rgba(96, 165, 250, 0.12)');
        grad.addColorStop(1, 'rgba(56, 189, 248, 0)');
      }
      g.fillStyle = grad;
      g.fillRect(0, 0, 64, 64);
    }
    return c;
  };
  const spriteDark = makeSmokeSprite(false);
  const spriteLight = makeSmokeSprite(true);

  const particles = [];
  const MAX_PARTICLES = 24;
  let lastX = null;
  let lastY = null;
  let loopRunning = false;
  let lastSmokeFrame = 0;

  const spawnSmoke = (x, y, vx, vy) => {
    if (particles.length >= MAX_PARTICLES) particles.shift();
    particles.push({
      x: x + (Math.random() - 0.5) * 6,
      y: y + (Math.random() - 0.5) * 6,
      vx: vx * 0.12 + (Math.random() - 0.5) * 0.55,
      vy: vy * 0.12 - 0.35 - Math.random() * 0.45,
      radius: 10 + Math.random() * 12,
      growth: 0.55 + Math.random() * 0.4,
      life: 1,
      decay: 0.032 + Math.random() * 0.015
    });
  };

  const renderSmoke = (now) => {
    if (!ctx) return;
    if (now - lastSmokeFrame < 32) {
      requestAnimationFrame(renderSmoke);
      return;
    }
    lastSmokeFrame = now;
    ctx.clearRect(0, 0, canvas.width, canvas.height);

    const isLight = document.documentElement.dataset.theme === 'light';
    const sprite = isLight ? spriteLight : spriteDark;
    ctx.globalCompositeOperation = isLight ? 'source-over' : 'lighter';

    for (let i = particles.length - 1; i >= 0; i--) {
      const p = particles[i];
      p.x += p.vx;
      p.y += p.vy;
      p.vx *= 0.96;
      p.vy = p.vy * 0.96 - 0.02;
      p.radius += p.growth;
      p.life -= p.decay;

      if (p.life <= 0) {
        particles.splice(i, 1);
        continue;
      }

      ctx.globalAlpha = p.life * p.life;
      const d = p.radius * 2;
      ctx.drawImage(sprite, p.x - p.radius, p.y - p.radius, d, d);
    }
    ctx.globalAlpha = 1;

    if (particles.length > 0) {
      requestAnimationFrame(renderSmoke);
    } else {
      loopRunning = false;
    }
  };

  window.addEventListener('pointermove', (e) => {
    const x = e.clientX;
    const y = e.clientY;
    const vx = lastX === null ? 0 : x - lastX;
    const vy = lastY === null ? 0 : y - lastY;
    lastX = x;
    lastY = y;

    const dist = Math.hypot(vx, vy);
    if (dist > 6) {
      spawnSmoke(x, y, vx, vy);
      if (!loopRunning) {
        loopRunning = true;
        requestAnimationFrame(renderSmoke);
      }
    }
  }, { passive: true });
})();

// Phone tables show each row as a card. Every cell carries its column name for
// that layout, including rows that are added later by live updates.
function labelTableCells() {
  document.querySelectorAll('table.data-table').forEach((table) => {
    const heads = Array.from(table.querySelectorAll('thead th'));
    if (!heads.length) return;
    const names = heads.map((th) => (th.querySelector('input') ? '' : th.textContent.trim()));
    let title = names.findIndex((name) => /alias|name|model|event/i.test(name));
    if (title < 0) title = names.findIndex(Boolean);
    table.querySelectorAll('tbody tr:not([data-labelled])').forEach((row) => {
      row.dataset.labelled = '';
      if (row.cells.length !== heads.length) return;
      Array.from(row.cells).forEach((cell, index) => {
        if (heads[index].querySelector('input')) cell.classList.add('cell-check');
        else if (index === title) cell.classList.add('cell-title');
        else if (!cell.classList.contains('table-cell-actions')) cell.dataset.label = names[index];
      });
    });
  });
}
let labelTablesQueued = false;
new MutationObserver(() => {
  if (labelTablesQueued) return;
  labelTablesQueued = true;
  requestAnimationFrame(() => { labelTablesQueued = false; labelTableCells(); });
}).observe(document.body, { childList: true, subtree: true });
