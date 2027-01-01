// Visitors and bans under the Bansos list. Classic script: uses the globals of
// app.js and bansos.js when its functions run.

const BAN_TIMES = [['1 hour', 1], ['24 hours', 24], ['7 days', 168], ['Until I lift it', 0]];

const renderBansosVisitorsCard = () => `
  <div class="card bansos-visitors" data-bansos-visitors>
    <div class="bansos-visitors-head">
      <div>
        <h3>Visitors</h3>
        <p>Busiest IP addresses of the last 24 hours. Refused requests were over your limits and never reached a provider.</p>
      </div>
      <form data-ban-form>
        <input name="ip" autocomplete="off" spellcheck="false" placeholder="203.0.113.7" aria-label="IP address to ban" required />
        <button type="submit" class="dense-btn" aria-haspopup="menu" aria-expanded="false">Ban address</button>
      </form>
    </div>
    <div data-visitor-rows aria-live="polite"><p class="bansos-note">Loading visitors...</p></div>
  </div>`;

function visitorAgo(iso, now = Date.now()) {
  const minutes = Math.floor((now - Date.parse(iso)) / 60000);
  if (!(minutes >= 1)) return 'just now';
  return minutes < 60 ? `${minutes}m ago` : `${Math.floor(minutes / 60)}h ago`;
}

function renderBansosVisitors({ visitors = [], bans = [], total = 0, refusedSince }) {
  const count = (n) => Number(n || 0).toLocaleString('en-US');
  const banned = new Map(bans.map((ban) => [ban.ip, ban]));
  const row = (ip, details, self) => {
    const ban = banned.get(ip);
    return `
      <div class="dense-row bansos-visitor" data-ip="${escapeHtml(ip)}">
        <div class="bansos-visitor-ip">
          <strong>${escapeHtml(ip)}</strong>
          <small>${ban ? `<span class="bansos-status warn">Banned</span> ${ban.expiresAt ? escapeHtml(formatTimeLeft(ban.expiresAt)) : 'until you lift it'}${ban.reason ? `, ${escapeHtml(ban.reason)}` : ''}` : self ? 'Your own address' : ''}</small>
        </div>
        <div class="bansos-visitor-use">${details}</div>
        <div class="dense-actions">
          ${ban ? '<button type="button" class="dense-btn" data-unban>Unban</button>' : `<button type="button" class="dense-btn" data-ban aria-haspopup="menu" aria-expanded="false" aria-label="Ban ${escapeHtml(ip)}">Ban</button>`}
        </div>
      </div>`;
  };
  const seen = new Set(visitors.map((v) => v.ip));
  const rows = [
    ...bans.filter((ban) => !seen.has(ban.ip)).map((ban) => row(ban.ip, '<span>No requests in the last 24 hours</span>')),
    ...[...visitors].sort((a, b) => banned.has(b.ip) - banned.has(a.ip)).map((v) => row(v.ip, `
      <span><b>${count(v.requests)}</b> answered</span>
      <span><b>${formatTokenAmount(v.tokens)}</b> tokens</span>
      <span><b>${count(v.refused)}</b> refused</span>
      <span>${visitorAgo(v.lastAt)}</span>`, v.self))
  ];
  if (!rows.length) return '<p class="bansos-note">Nobody has used a bansos in the last 24 hours.</p>';
  const notes = [];
  if (total > visitors.length) notes.push(`Showing ${visitors.length} of ${count(total)} addresses.`);
  if (refusedSince && Date.now() - Date.parse(refusedSince) < 86000000) notes.push(`Refused requests are counted since the router started, ${visitorAgo(refusedSince)}.`);
  return rows.join('') + (notes.length ? `<p class="bansos-note">${notes.join(' ')}</p>` : '');
}

function bindBansosVisitors() {
  const card = document.querySelector('[data-bansos-visitors]');
  if (!card) return;
  const rows = card.querySelector('[data-visitor-rows]');
  const form = card.querySelector('[data-ban-form]');
  const load = async () => {
    try {
      rows.innerHTML = renderBansosVisitors(await request('/api/admin/bansos-visitors'));
    } catch (error) {
      rows.innerHTML = `<p class="bansos-note">Could not load the visitors: ${escapeHtml(error.message)}</p>`;
    }
  };
  const change = async (run, message) => {
    try {
      await run();
      showToast(message, 'success');
    } catch (error) {
      showToast(error.message, 'error');
      return false;
    }
    await load();
    return true;
  };
  const chooseTime = (button, ip, done) => openRowMenu(button, BAN_TIMES.map(([label, hours]) => ({
    label, run: async () => {
      if (await change(() => sendJSON('/api/admin/bansos-bans', 'POST', { ip, hours }), `${ip} is banned`)) done?.();
    }
  })));
  rows.onclick = (event) => {
    const button = event.target.closest('button');
    if (!button) return;
    const { ip } = button.closest('[data-ip]').dataset;
    if (button.matches('[data-ban]')) chooseTime(button, ip);
    else change(() => sendJSON(`/api/admin/bansos-bans?ip=${encodeURIComponent(ip)}`, 'DELETE'), `${ip} can use the bansos again`);
  };
  form.onsubmit = (event) => {
    event.preventDefault();
    chooseTime(form.querySelector('button'), form.elements.ip.value.trim(), () => form.reset());
  };
  load();
}
