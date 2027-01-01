// Bansos admin view, plus the token budget and expiry fields it shares with API
// keys. Classic script: uses the globals of app.js when its functions run.

const TOKEN_UNITS = [['T', 1e12], ['B', 1e9], ['M', 1e6], ['K', 1e3]];

// "10B", "1.5m", "250,000", "" -> tokens. Returns NaN when unreadable.
function parseTokenAmount(value) {
  const match = String(value ?? '').trim().replace(/[,_\s]/g, '').match(/^(\d+(?:\.\d+)?)([kmbt]?)$/i);
  if (!match) return String(value ?? '').trim() ? NaN : 0;
  const unit = TOKEN_UNITS.find(([name]) => name === match[2].toUpperCase())?.[1] || 1;
  const tokens = Math.round(Number(match[1]) * unit);
  return Number.isSafeInteger(tokens) ? tokens : NaN;
}

// Short form that parses back to the same number, for input fields.
function tokenAmountInput(tokens) {
  const n = Number(tokens) || 0;
  const unit = TOKEN_UNITS.find(([, size]) => n >= size && Number.isInteger(n / size * 100));
  return unit ? `${n / unit[1]}${unit[0]}` : String(n);
}

function formatTokenAmount(tokens) {
  const n = Number(tokens) || 0;
  const unit = TOKEN_UNITS.find(([, size]) => n >= size);
  return unit ? `${Math.floor(n / unit[1] * 10) / 10}${unit[0]}` : String(n);
}

function formatTimeLeft(expiresAt, now = Date.now()) {
  if (!expiresAt) return 'No time limit';
  const minutes = Math.floor((Date.parse(expiresAt) - now) / 60000);
  if (!(minutes >= 0)) return 'Ended';
  if (minutes < 60) return `${Math.max(1, minutes)}m left`;
  if (minutes < 2880) return `${Math.floor(minutes / 60)}h ${minutes % 60}m left`;
  return `${Math.floor(minutes / 1440)}d ${Math.floor(minutes % 1440 / 60)}h left`;
}

const EXPIRY_PRESETS = [['1', '1 hour from now'], ['24', '24 hours from now'], ['168', '7 days from now'], ['720', '30 days from now']];

function localDateInput(iso) {
  const date = new Date(iso);
  return Number.isNaN(date.getTime()) ? '' : new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

function expiryField(expiresAt, fallback = '') {
  const choice = expiresAt ? 'date' : fallback;
  return `
    <label data-expiry data-expires-at="${escapeHtml(expiresAt || '')}">
      Active time
      <select data-expiry-choice>
        <option value="" ${choice === '' ? 'selected' : ''}>No time limit</option>
        ${EXPIRY_PRESETS.map(([hours, label]) => `<option value="${hours}" ${choice === hours ? 'selected' : ''}>${label}</option>`).join('')}
        <option value="date" ${choice === 'date' ? 'selected' : ''}>Until a date</option>
      </select>
      <input type="datetime-local" data-expiry-date aria-label="End date and time" value="${expiresAt ? localDateInput(expiresAt) : ''}" ${choice === 'date' ? '' : 'hidden'} />
    </label>`;
}

function bindExpiryField(root) {
  const field = root.querySelector('[data-expiry]');
  field.querySelector('[data-expiry-choice]').onchange = (event) => {
    const date = field.querySelector('[data-expiry-date]');
    date.hidden = event.target.value !== 'date';
    if (!date.hidden) date.focus();
  };
}

// Returns an ISO date, or '' for no limit.
function readExpiryField(root) {
  const field = root.querySelector('[data-expiry]');
  const choice = field.querySelector('[data-expiry-choice]').value;
  if (!choice) return '';
  if (choice !== 'date') return new Date(Date.now() + Number(choice) * 3600000).toISOString();
  const value = field.querySelector('[data-expiry-date]').value;
  const original = field.dataset.expiresAt;
  if (original && value === localDateInput(original)) return original; // keep the seconds
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) throw new Error('Choose an end date and time.');
  return date.toISOString();
}

function readTokenField(input, label) {
  const tokens = parseTokenAmount(input.value);
  if (Number.isNaN(tokens)) throw new Error(`${label}: write a number such as 500M or 10B. 0 means unlimited.`);
  return tokens;
}

function readCountField(input, label) {
  const count = Number(input.value || 0);
  if (!Number.isInteger(count) || count < 0) throw new Error(`${label} must be 0 or a whole number.`);
  return count;
}

const BANSOS_STATUS = {
  active: ['Active', 'ok'], paused: ['Paused', 'warn'], expired: ['Time is up', 'off'], exhausted: ['Used up', 'off']
};

// Visitors use the API address, not the dashboard: panel.example.com has its
// API at api.example.com.
const defaultBansosAddress = () => window.location.origin.replace('//panel.', '//api.');
const bansosLink = (item) => `${item.publicBaseUrl}/bansos/${item.id}`;

function renderBansos(payload) {
  const items = payload.bansos || [];
  if (!items.length) {
    return `
      <div class="card bansos-empty">
        <h3>No bansos yet</h3>
        <p>A bansos is a public link where anyone can copy one shared API key and use your models until the budget or the time runs out.</p>
        <ol>
          <li>Choose the models under <a href="#account-types">Account Types</a>, in Bansos Creator, Manage Models.</li>
          <li>Create a bansos with a token budget, an end time, or both.</li>
          <li>Share the link.</li>
        </ol>
        <button type="button" class="solid-button" data-create-bansos>Create bansos</button>
      </div>`;
  }
  return `
    <div class="card bansos-list">
      ${items.map((item) => {
        const [label, tone] = BANSOS_STATUS[item.status] || [item.status, 'off'];
        const used = item.tokenBudget ? Math.min(100, item.tokensUsed / item.tokenBudget * 100) : 0;
        return `
          <div class="dense-row bansos-row" data-bansos="${escapeHtml(item.id)}">
            <div class="bansos-name">
              <strong>${escapeHtml(item.title)}</strong>
              <small><span class="bansos-status ${tone}">${escapeHtml(label)}</span> ${escapeHtml(formatTimeLeft(item.expiresAt))}</small>
            </div>
            <div class="bansos-usage">
              <span><b>${formatTokenAmount(item.tokensUsed)}</b> of ${item.tokenBudget ? formatTokenAmount(item.tokenBudget) : 'unlimited'} tokens</span>
              ${item.tokenBudget ? `<div class="bansos-bar" role="img" aria-label="${Math.round(used)}% used"><i style="width:${used}%"></i></div>` : ''}
              <small>${Number(item.requestCount).toLocaleString('en-US')} requests</small>
            </div>
            <div class="dense-actions">
              <button type="button" class="dense-btn" data-bansos-copy>Copy link</button>
              <button type="button" class="dense-switch" role="switch" aria-checked="${!item.isPaused}" aria-label="${escapeHtml(item.title)} is open" title="${item.isPaused ? 'Resume' : 'Pause'}" data-bansos-switch></button>
              <button type="button" class="dense-menu-btn" aria-label="More actions for ${escapeHtml(item.title)}" aria-haspopup="menu" aria-expanded="false" data-bansos-menu>&#8943;</button>
            </div>
          </div>`;
      }).join('')}
    </div>
    ${renderBansosVisitorsCard()}`;
}

const bansosInput = (item) => Object.fromEntries(
  ['title', 'message', 'publicBaseUrl', 'accountTypeId', 'tokenBudget', 'expiresAt', 'requestsPerMinute', 'tokensPerDay', 'ipPerMinute', 'ipConcurrent', 'isPaused', 'autoBan', 'autoBanPercent', 'autoBanHours'].map((key) => [key, item[key]])
);

const sendJSON = (path, method, body) => request(path, {
  method, headers: { 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body)
});

function bindBansos(payload) {
  const items = payload.bansos || [];
  const create = document.querySelector('[data-create-bansos]');
  if (create) create.onclick = () => openBansosModal(null, items);
  bindBansosVisitors();

  document.querySelectorAll('[data-bansos]').forEach((row) => {
    const item = items.find((entry) => entry.id === row.dataset.bansos);
    const path = `/api/admin/bansos/${encodeURIComponent(item.id)}`;
    const act = async (run, message) => {
      try {
        await run();
        showToast(message, 'success');
      } catch (error) {
        showToast(error.message, 'error');
      }
      await renderView('bansos');
    };
    row.querySelector('[data-bansos-copy]').onclick = async () => {
      try {
        await copyText(bansosLink(item));
        showToast('Bansos link copied', 'success');
      } catch (error) {
        showToast(error.message, 'error');
      }
    };
    row.querySelector('[data-bansos-switch]').onclick = (event) => {
      event.currentTarget.disabled = true;
      act(() => sendJSON(path, 'PUT', { ...bansosInput(item), isPaused: !item.isPaused }),
        item.isPaused ? 'Bansos resumed' : 'Bansos paused. The clock keeps running.');
    };
    const menu = row.querySelector('[data-bansos-menu]');
    menu.onclick = () => openRowMenu(menu, [
      { label: 'Edit', run: () => openBansosModal(item, items) },
      { label: 'Open public page', run: () => window.open(bansosLink(item), '_blank', 'noopener') },
      {
        label: 'Replace key', run: async () => {
          const ok = await showConfirmModal({
            title: 'Replace this key?', kicker: 'BANSOS', confirmText: 'Replace key', danger: true,
            message: 'The current key stops working right away. The page shows the new key at the same link, and the budget stays as it is.'
          });
          if (ok) act(() => sendJSON(`${path}/rotate`, 'POST'), 'Key replaced');
        }
      },
      {
        label: 'Delete', danger: true, run: async () => {
          const ok = await showConfirmModal({
            title: `Delete "${item.title}"?`, kicker: 'BANSOS', confirmText: 'Delete bansos', danger: true,
            message: 'The link and its key stop working for everyone. This cannot be undone.'
          });
          if (ok) act(() => sendJSON(path, 'DELETE'), 'Bansos deleted');
        }
      }
    ]);
  });
}

// The API accepts any number of hours, so keep a value this list lacks.
const autoBanTimes = (hours) => (BAN_TIMES.some(([, h]) => h === hours) ? BAN_TIMES : [[`${hours} hours`, hours], ...BAN_TIMES])
  .map(([label, h]) => `<option value="${h}" ${h === hours ? 'selected' : ''}>${label}</option>`).join('');

function bansosForm(item, accountTypes, defaultBase) {
  const selected = item?.accountTypeId || 'bansos_creator';
  return `
    <form class="prov-modal-card" id="bansos-form" role="dialog" aria-modal="true" aria-labelledby="bansos-form-title" novalidate>
      <div class="prov-modal-head">
        <h2 id="bansos-form-title">${item ? 'Edit bansos' : 'Create bansos'}</h2>
        <button class="alias-modal-close" type="button" data-close aria-label="Close">&times;</button>
      </div>
      <div class="prov-modal-body">
        <label>Title
          <input name="title" maxlength="80" value="${escapeHtml(item?.title || '')}" placeholder="Bansos Akhir Tahun" />
        </label>
        <label>Message for visitors (optional)
          <textarea name="message" rows="2" maxlength="280">${escapeHtml(item?.message || '')}</textarea>
        </label>
        <div class="prov-modal-grid-2">
          <label>Total token budget
            <input name="tokenBudget" autocomplete="off" value="${item ? tokenAmountInput(item.tokenBudget) : '10B'}" />
            <small>Write 500M or 10B. 0 means unlimited. Cached tokens count too.</small>
          </label>
          ${expiryField(item?.expiresAt, item ? '' : '24')}
          <label>Requests per minute
            <input name="requestsPerMinute" type="number" min="0" value="${item?.requestsPerMinute || 0}" />
            <small>For everyone together. 0 means unlimited.</small>
          </label>
          <label>Tokens per day
            <input name="tokensPerDay" autocomplete="off" value="${tokenAmountInput(item?.tokensPerDay)}" />
            <small>For everyone together. 0 means unlimited.</small>
          </label>
          <label>Requests per minute, per IP address
            <input name="ipPerMinute" type="number" min="0" value="${item ? item.ipPerMinute || 0 : 20}" />
            <small>For each visitor. 0 means unlimited.</small>
          </label>
          <label>Requests at the same time, per IP address
            <input name="ipConcurrent" type="number" min="0" value="${item ? item.ipConcurrent || 0 : 3}" />
            <small>For each visitor. 0 means unlimited.</small>
          </label>
        </div>
        <div class="bansos-auto">
          <label><input name="autoBan" type="checkbox" ${item?.autoBan ? 'checked' : ''} /> Ban misbehaving IP addresses automatically</label>
          <div data-auto-ban>
            <p>Checks how many of the last 100 requests of an address kept to your limits per IP address. It starts after more than 100 requests. Provider errors do not count, but retrying during a pause does.</p>
            <div class="prov-modal-grid-2">
              <label>Ban at or below (%)
                <input name="autoBanPercent" type="number" min="1" max="99" value="${item?.autoBanPercent || 50}" />
              </label>
              <label>Ban for
                <select name="autoBanHours">${autoBanTimes(item?.autoBanHours ?? 24)}</select>
              </label>
            </div>
          </div>
        </div>
        <label>Models come from this account type
          <select name="accountTypeId">
            ${accountTypes.filter((type) => type.id !== 'administrator').map((type) => `<option value="${escapeHtml(type.id)}" ${type.id === selected ? 'selected' : ''}>${escapeHtml(type.name)}</option>`).join('')}
          </select>
          <small data-models aria-live="polite"></small>
        </label>
        <label>Public address of this router
          <input name="publicBaseUrl" inputmode="url" autocomplete="off" value="${escapeHtml(item?.publicBaseUrl || defaultBase)}" placeholder="https://example.com" />
          <small>Used in the link and as the base URL that visitors copy.</small>
        </label>
      </div>
      <div class="prov-modal-footer">
        <p class="form-error" role="alert"></p>
        <div class="ui-row">
          <button class="cancel-button" type="button" data-close>Cancel</button>
          <button class="solid-button" type="submit">${item ? 'Save changes' : 'Create bansos'}</button>
        </div>
      </div>
    </form>`;
}

async function openBansosModal(item, items = []) {
  let accountTypes;
  try {
    accountTypes = (await request('/api/admin/account-types')).accountTypes || [];
  } catch (error) {
    showToast(`Could not load account types: ${error.message}`, 'error');
    return;
  }
  let saving = false;
  const { backdrop, close } = mountModalBackdrop('bansos-modal-overlay',
    bansosForm(item, accountTypes, items[0]?.publicBaseUrl || defaultBansosAddress()), () => !saving);
  const form = backdrop.querySelector('form');
  const field = (name) => form.elements.namedItem(name);
  form.querySelectorAll('[data-close]').forEach((button) => { button.onclick = () => { if (!saving) close(); }; });
  bindExpiryField(form);

  const showModels = async () => {
    const id = field('accountTypeId').value;
    const note = form.querySelector('[data-models]');
    note.textContent = 'Loading models...';
    let text;
    try {
      const aliases = (await request(`/api/admin/account-types/${encodeURIComponent(id)}/models`)).aliases || [];
      text = aliases.length
        ? `${aliases.length} ${aliases.length === 1 ? 'model' : 'models'}: ${aliases.slice(0, 4).join(', ')}${aliases.length > 4 ? ', ...' : ''}`
        : 'No models yet. Add some under Account Types, Manage Models.';
    } catch (error) {
      text = `Could not load its models: ${error.message}`;
    }
    if (field('accountTypeId').value === id) note.textContent = text;
  };
  const showAutoBan = () => { form.querySelector('[data-auto-ban]').hidden = !field('autoBan').checked; };
  field('autoBan').onchange = showAutoBan;
  showAutoBan();
  field('accountTypeId').onchange = showModels;
  showModels();
  field('title').focus();

  form.onsubmit = async (event) => {
    event.preventDefault();
    if (saving) return;
    const errorEl = form.querySelector('.form-error');
    const submit = form.querySelector('[type="submit"]');
    errorEl.textContent = '';
    try {
      const body = {
        title: field('title').value, message: field('message').value, publicBaseUrl: field('publicBaseUrl').value,
        accountTypeId: field('accountTypeId').value,
        tokenBudget: readTokenField(field('tokenBudget'), 'Total token budget'),
        tokensPerDay: readTokenField(field('tokensPerDay'), 'Tokens per day'),
        requestsPerMinute: readCountField(field('requestsPerMinute'), 'Requests per minute'),
        ipPerMinute: readCountField(field('ipPerMinute'), 'Requests per minute, per IP address'),
        ipConcurrent: readCountField(field('ipConcurrent'), 'Requests at the same time, per IP address'),
        expiresAt: readExpiryField(form),
        autoBan: field('autoBan').checked,
        autoBanPercent: readCountField(field('autoBanPercent'), 'Auto ban percentage'),
        autoBanHours: Number(field('autoBanHours').value),
        isPaused: Boolean(item?.isPaused)
      };
      saving = true;
      submit.disabled = true;
      const saved = await sendJSON(item ? `/api/admin/bansos/${encodeURIComponent(item.id)}` : '/api/admin/bansos', item ? 'PUT' : 'POST', body);
      close();
      if (item) showToast('Bansos saved', 'success');
      else await copyText(bansosLink(saved)).then(() => showToast('Bansos created and link copied', 'success'), () => showToast('Bansos created', 'success'));
      await renderView('bansos');
    } catch (error) {
      errorEl.textContent = error.message;
    } finally {
      saving = false;
      submit.disabled = false;
    }
  };
}
