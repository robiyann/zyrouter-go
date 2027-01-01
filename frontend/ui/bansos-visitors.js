// Visitors and bans under the Bansos list. Classic script: uses the globals of
// app.js and bansos.js when its functions run.

const BAN_TIMES = [['1 hour', 1], ['24 hours', 24], ['7 days', 168], ['Until I lift it', 0]];
const VISITOR_COLUMNS = [['requests', 'Success'], ['failed', 'Failed'], ['refused', 'Over limit'], ['tokens', 'Tokens'], ['lastAt', 'Last seen']];
const VISITOR_FILTERS = [['all', 'All'], ['failed', 'Failed'], ['refused', 'Over limit'], ['banned', 'Banned']];

// Kept while the page is open, so a reload of the view does not reset them.
const visitorView = { q: '', filter: 'all', sort: 'requests', down: true };

const renderBansosVisitorsCard = () => `
  <section class="card visitors" data-bansos-visitors aria-label="Visitors">
    <div class="dense-toolbar visitors-bar">
      <h3>Visitors <small>24 hours</small></h3>
      <input type="search" data-visitor-search value="${escapeHtml(visitorView.q)}" placeholder="Search, or type an IP to ban" aria-label="Search visitors, or type an IP address to ban" autocomplete="off" spellcheck="false" />
      <div class="dense-segment" role="group" aria-label="Filter visitors" data-visitor-filters></div>
      <select class="visitors-sort" data-visitor-sort aria-label="Sort visitors">
        ${VISITOR_COLUMNS.map(([key, label]) => `<option value="${key}">${label}</option>`).join('')}
      </select>
    </div>
    <div class="visitors-table" role="table" aria-label="Visitors" tabindex="0">
      <div class="visitors-row visitors-head" role="row" data-visitor-head></div>
      <div role="rowgroup" data-visitor-rows><p class="dense-empty">Loading visitors...</p></div>
    </div>
  </section>`;

function visitorAgo(iso, now = Date.now()) {
  const minutes = Math.floor((now - Date.parse(iso)) / 60000);
  if (!(minutes >= 1)) return 'now';
  return minutes < 60 ? `${minutes}m ago` : `${Math.floor(minutes / 60)}h ago`;
}

const REFUSAL_REASONS = [['fast', 'too fast'], ['parallel', 'too many at once'], ['blocked', 'while blocked for 10 minutes'], ['resting', 'while paused after repeated errors'], ['banned', 'while banned']];
const refusalText = (why = {}) => REFUSAL_REASONS.filter(([key]) => why[key]).map(([key, label]) => `${why[key]} ${label}`).join(', ');

const looksLikeIP = (text) => /^(\d{1,3}\.){3}\d{1,3}$/.test(text) || (/^[0-9a-f:]+$/i.test(text) && text.split(':').length > 2);

// Joins visitors and bans, then applies the search, the filter, and the order.
function pickVisitors({ visitors = [], bans = [] }, { q, filter, sort, down }) {
  const byIP = new Map(visitors.map((v) => [v.ip, { ...v }]));
  for (const ban of bans) byIP.set(ban.ip, { ip: ban.ip, requests: 0, failed: 0, tokens: 0, refused: 0, lastAt: '', ...byIP.get(ban.ip), ban });
  const all = [...byIP.values()];
  const tests = { all: () => true, failed: (v) => v.failed > 0, refused: (v) => v.refused > 0, banned: (v) => Boolean(v.ban) };
  const text = q.trim().toLowerCase();
  const value = (v) => (sort === 'lastAt' ? Date.parse(v.lastAt) || 0 : v[sort]);
  return {
    counts: Object.fromEntries(Object.entries(tests).map(([key, test]) => [key, all.filter(test).length])),
    rows: all
      .filter((v) => tests[filter](v) && (!text || v.ip.includes(text) || v.ban?.reason?.toLowerCase().includes(text)))
      .sort((a, b) => (value(b) - value(a)) * (down ? 1 : -1) || a.ip.localeCompare(b.ip))
  };
}

function renderVisitorRow(v) {
  const count = (n) => Number(n || 0).toLocaleString('en-US');
  const left = v.ban && (v.ban.expiresAt ? formatTimeLeft(v.ban.expiresAt) : 'no end');
  const why = refusalText(v.refusedWhy);
  const about = v.ban ? v.ban.reason : why && `Over limit: ${why}`;
  const note = (v.ban ? `<span class="visitors-tag">Banned, ${escapeHtml(left)}</span>` : v.self ? '<span class="visitors-you">You</span>' : '')
    + (about ? `<small title="${escapeHtml(about)}">${escapeHtml(about)}</small>` : '');
  return `
    <div class="visitors-row" role="row" data-ip="${escapeHtml(v.ip)}">
      <div class="visitors-ip" role="cell"><code title="${escapeHtml(v.ip)}">${escapeHtml(v.ip)}</code>${note}</div>
      <span role="cell" data-label="ok">${count(v.requests)}</span>
      <span role="cell" data-label="fail" class="${v.failed ? 'bad' : ''}"${v.failed ? ` title="The router tried ${count(v.attempts)} accounts for these requests"` : ''}>${count(v.failed)}</span>
      <span role="cell" data-label="limit" class="${v.refused ? 'warn' : ''}"${why ? ` title="${escapeHtml(why)}"` : ''}>${count(v.refused)}</span>
      <span role="cell" data-label="tok">${formatTokenAmount(v.tokens)}</span>
      <span role="cell" data-label="">${v.lastAt ? visitorAgo(v.lastAt) : 'not seen'}</span>
      <div role="cell" class="visitors-act">${v.ban
        ? `<button type="button" class="dense-btn" data-unban aria-label="Unban ${escapeHtml(v.ip)}">Unban</button>`
        : `<button type="button" class="dense-btn" data-ban aria-haspopup="menu" aria-expanded="false" aria-label="Ban ${escapeHtml(v.ip)}">Ban</button>`}</div>
    </div>`;
}

function bindBansosVisitors() {
  const card = document.querySelector('[data-bansos-visitors]');
  if (!card) return;
  const part = (name) => card.querySelector(`[data-visitor-${name}]`);
  const head = part('head'), rows = part('rows'), filters = part('filters'), search = part('search'), sort = part('sort');
  let data = null;

  const draw = () => {
    const { counts, rows: list } = pickVisitors(data, visitorView);
    const typed = visitorView.q.trim();
    filters.innerHTML = VISITOR_FILTERS.map(([key, label]) => `<button type="button" data-filter="${key}" aria-pressed="${visitorView.filter === key}">${label} <span>${counts[key]}</span></button>`).join('');
    head.innerHTML = `<span role="columnheader">IP address</span>${VISITOR_COLUMNS.map(([key, label]) => {
      const on = visitorView.sort === key;
      const notes = {
        requests: 'Requests that got an answer',
        failed: 'Requests the provider could not answer, after trying several accounts. One request counts once',
        refused: `Requests the router stopped because of a limit or a ban. They never reached a provider. Counted since ${new Date(data.refusedSince).toLocaleString()}`
      };
      const note = notes[key] ? ` title="${escapeHtml(notes[key])}"` : '';
      return `<span role="columnheader" aria-sort="${on ? (visitorView.down ? 'descending' : 'ascending') : 'none'}"><button type="button" data-sort="${key}"${note}>${on ? `<i aria-hidden="true">${visitorView.down ? '↓' : '↑'}</i> ` : ''}${label}</button></span>`;
    }).join('')}<span role="columnheader" aria-label="Action"></span>`;
    sort.value = visitorView.sort;
    let empty = 'Nobody used a bansos in the last 24 hours.';
    if (typed) empty = 'No visitor matches.';
    else if (visitorView.filter === 'banned') empty = 'No address is banned.';
    else if (visitorView.filter === 'failed') empty = 'No request failed.';
    else if (visitorView.filter === 'refused') empty = 'Nobody went over your limits.';
    rows.innerHTML = list.map(renderVisitorRow).join('') || (looksLikeIP(typed)
      ? `<div class="dense-empty" data-ip="${escapeHtml(typed)}">${escapeHtml(typed)} is not in this list. <button type="button" class="dense-btn" data-ban aria-haspopup="menu" aria-expanded="false">Ban it anyway</button></div>`
      : `<p class="dense-empty">${empty}</p>`);
  };
  const load = async () => {
    try {
      data = await request('/api/admin/bansos-visitors');
      draw();
    } catch (error) {
      rows.innerHTML = `<p class="dense-empty">Could not load the visitors: ${escapeHtml(error.message)}</p>`;
    }
  };
  const change = async (run, message) => {
    try {
      await run();
      showToast(message, 'success');
    } catch (error) {
      showToast(error.message, 'error');
      return;
    }
    await load();
  };
  search.oninput = () => { visitorView.q = search.value; if (data) draw(); };
  sort.onchange = () => { Object.assign(visitorView, { sort: sort.value, down: true }); if (data) draw(); };
  card.onclick = (event) => {
    const button = event.target.closest('button');
    if (!button || !data) return;
    const { filter, sort: key } = button.dataset;
    if (filter) {
      visitorView.filter = filter;
      draw();
      filters.querySelector(`[data-filter="${filter}"]`).focus();
    } else if (key) {
      visitorView.down = visitorView.sort === key ? !visitorView.down : true;
      visitorView.sort = key;
      draw();
      head.querySelector(`[data-sort="${key}"]`).focus();
    } else if (button.closest('[data-ip]')) {
      const { ip } = button.closest('[data-ip]').dataset;
      if (button.matches('[data-unban]')) {
        change(() => sendJSON(`/api/admin/bansos-bans?ip=${encodeURIComponent(ip)}`, 'DELETE'), `${ip} can use the bansos again`);
      } else {
        openRowMenu(button, BAN_TIMES.map(([label, hours]) => ({
          label, run: () => change(() => sendJSON('/api/admin/bansos-bans', 'POST', { ip, hours }), `${ip} is banned`)
        })));
      }
    }
  };
  load();
}
