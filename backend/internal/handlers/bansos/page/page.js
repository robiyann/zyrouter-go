'use strict';
const $ = (s) => document.querySelector(s);
const el = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const path = location.pathname.replace(/\/+$/, '');
const still = matchMedia('(prefers-reduced-motion: reduce)');
const POLL = 15000, SLOW = 60000, IDLE = 300000;

let info = null, live = null, tab = 0, openAll = false, pct = 0, lv = 0;
let clockSkew = 0, liveAt = 0, lastTouch = Date.now(), timer = 0, failed = false;

const num = (n, digits = 0) => n.toLocaleString('id-ID', { maximumFractionDigits: digits });
// Rounds down, so the page never promises more tokens than there are.
function tokens(n) {
  for (const [size, unit] of [[1e12, 'T'], [1e9, 'B'], [1e6, 'M'], [1e3, 'rb']]) {
    if (n >= size) { const v = n / size, d = v < 100 ? 1 : 0; return num(Math.floor(v * 10 ** d) / 10 ** d, d) + unit; }
  }
  return num(Math.max(0, n));
}
const text = (s, v) => { $(s).textContent = v; };

/* Salin */
async function put(value) {
  try { await navigator.clipboard.writeText(value); return true; } catch { /* browser bawaan aplikasi */ }
  const area = el('textarea', { value, readOnly: true });
  area.style.cssText = 'position:fixed;top:0;opacity:0;font-size:16px';
  document.body.append(area); area.select(); area.setSelectionRange(0, value.length);
  let ok = false; try { ok = document.execCommand('copy'); } catch { /* tetap gagal */ }
  area.remove(); return ok;
}
async function copy(target, value) {
  const label = target.querySelector('.btn') || target, before = label.dataset.t || (label.dataset.t = label.textContent);
  const ok = await put(value);
  label.textContent = ok ? 'Tersalin' : 'Gagal';
  text('#say', ok ? 'Tersalin: ' + value.slice(0, 80) : 'Gagal menyalin');
  clearTimeout(label._t); label._t = setTimeout(() => { label.textContent = before; }, 1400);
}

/* Isi yang jarang berubah */
function samples() {
  const { baseUrl, key } = info, model = info.models[0]?.id || 'nama-model';
  return {
    'Claude Code': `export ANTHROPIC_BASE_URL="${baseUrl}"\nexport ANTHROPIC_AUTH_TOKEN="${key}"\nexport ANTHROPIC_MODEL="${model}"\n\nclaude`,
    Cursor: `Settings > Models > OpenAI API Key\n\nAPI key    ${key}\nBase URL   ${baseUrl}/v1\nModel      ${model}`,
    Python: `from openai import OpenAI\n\nclient = OpenAI(\n    base_url="${baseUrl}/v1",\n    api_key="${key}",\n)\nr = client.chat.completions.create(\n    model="${model}",\n    messages=[{"role": "user", "content": "Halo"}],\n)\nprint(r.choices[0].message.content)`,
    cURL: `curl ${baseUrl}/v1/chat/completions \\\n  -H "Authorization: Bearer ${key}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model": "${model}", "messages": [{"role": "user", "content": "Halo"}]}'`,
  };
}
function showSample() {
  const all = samples();
  $('.snip pre').textContent = Object.values(all)[tab];
  $('.tabs').replaceChildren(...Object.keys(all).map((name, i) => {
    const b = el('button', { textContent: name, onclick: () => { tab = i; showSample(); $('.tabs').children[i].focus(); } });
    b.setAttribute('role', 'tab'); b.setAttribute('aria-selected', i === tab); return b;
  }));
}
function showModels() {
  const q = $('.search').value.trim().toLowerCase(), list = info.models.filter((m) => m.id.toLowerCase().includes(q));
  $('.models').replaceChildren(...list.map((m) => {
    const row = el('button', { className: 'row', onclick: () => copy(row, m.id) },
      el('code', { textContent: m.id }), el('small', { textContent: m.context ? `${tokens(m.context).replace('rb', 'K')} konteks` : '' }), el('span', { className: 'btn', textContent: 'Salin' }));
    row.setAttribute('aria-label', 'Salin ' + m.id);
    return el('li', {}, row);
  }));
  if (!list.length) $('.models').append(el('li', { className: 'none', textContent: q ? 'Model itu nggak ada di bansos ini.' : 'Belum ada model yang bisa dipakai.' }));
  const cut = !q && !openAll && list.length > 8;
  $('.models').classList.toggle('cut', cut); $('.more').hidden = !cut; text('.more', `Lihat semua ${list.length} model`);
}
function showInfo() {
  document.title = info.title;
  text('#title', info.title);
  text('#message', info.message || (info.status === 'active' ? 'Token gratis buat siapa aja yang punya link ini. Salin key, pasang di tools lu, langsung jalan.' : ''));
  document.body.className = info.status === 'active' ? '' : 'closed';
  if (info.status === 'active') {
    text('#key', info.key); text('#base', info.baseUrl + '/v1');
    showModels(); showSample();
  }
  $('.ruler').replaceChildren(...(info.budget && info.status === 'active' ? Array.from({ length: 21 }, (_, i) => {
    const major = i % 5 === 0, line = el('i', { className: major ? 'maj' : '' }), top = yOf(i * 5) + '%';
    line.style.top = top;
    if (!major) return [line];
    const label = el('span', { textContent: tokens(info.budget * i / 20) }); label.style.top = top;
    return [line, label];
  }).flat() : []));
}

/* Angka yang bergerak */
const ENDINGS = {
  exhausted: 'Tangkinya kering. Makasih udah ikut, sampai ketemu di bansos berikutnya.',
  expired: 'Waktunya udah lewat. Makasih udah ikut, sampai ketemu di bansos berikutnya.',
  paused: 'Bansosnya lagi dijeda. Coba buka lagi nanti, link ini tetap sama.',
};
function showLive() {
  const left = Math.max(0, info.budget - live.used), open = info.status === 'active';
  pct = info.budget ? left / info.budget * 100 : 100;
  if (info.status === 'expired' && !info.budget) pct = 0;
  text('#left', info.budget ? tokens(left) : tokens(live.used));
  text('#line', ENDINGS[info.status] || (info.budget ? `token tersisa dari ${tokens(info.budget)}` : 'token udah terpakai, budgetnya tanpa batas'));
  $('#stats').hidden = !open;
  $('#ratebox').hidden = !live.perMinute;
  text('#rate', tokens(live.perMinute));
  const minutes = info.budget && live.perMinute ? left / live.perMinute : 0;
  $('#etabox').hidden = !minutes || minutes > 60 * 24 * 60;
  text('#eta', minutes < 60 ? `${Math.max(1, Math.round(minutes))} menit lagi` : minutes < 2880 ? `${num(minutes / 60, 1)} jam lagi` : `${num(minutes / 1440)} hari lagi`);
  text('#requests', num(live.requests));
  const was = $('.was'), before = info.budget && live.hourAgo != null ? Math.max(0, info.budget - live.hourAgo) / info.budget * 100 : 0;
  was.hidden = !open || before - pct < 2;
  was.style.top = yOf(before) + '%';
  showFeed();
}
function ago(s) { return s < 5 ? 'barusan' : s < 60 ? `${s} dtk lalu` : s < 3600 ? `${s / 60 | 0} mnt lalu` : `${s / 3600 | 0} jam lalu`; }
function showFeed() {
  const passed = (Date.now() - liveAt) / 1000 | 0;
  $('.feed ul').replaceChildren(...(live.recent.length ? live.recent.map((r) => el('li', {},
    el('code', { textContent: r.m }), el('span', { textContent: `${tokens(r.t)} token` }), el('span', { textContent: ago(r.s + passed) })))
    : [el('li', { className: 'none', textContent: 'Belum ada pemakaian baru.' })]));
}
function showClock() {
  $('#timebox').hidden = info.status !== 'active' && info.status !== 'paused';
  if (!info.expiresAt) { text('#time', 'Sampai habis'); text('#timenote', 'tanpa batas waktu'); return; }
  const s = Math.max(0, (Date.parse(info.expiresAt) - Date.now() - clockSkew) / 1000 | 0), days = s / 86400 | 0, two = (n) => String(n | 0).padStart(2, '0');
  text('#time', (days ? `${days} hari ` : '') + `${two(s % 86400 / 3600)}:${two(s % 3600 / 60)}:${two(s % 60)}`);
  text('#timenote', 'lagi selesai');
  if (!s && info.status === 'active' && !failed && Date.now() - liveAt > 3000) refresh();
}

/* Ambil data: lengkap sekali, lalu cuma angka kecil */
async function get(suffix) {
  const res = await fetch(path + suffix, { credentials: 'omit' });
  if (res.status === 404) throw new Error('missing');
  if (!res.ok) throw new Error('offline');
  return res.json();
}
async function load() {
  info = await get('/data');
  use(info.live);
  showInfo(); showLive(); showClock();
}
function use(next) { live = next; liveAt = Date.now(); clockSkew = Date.parse(next.now) - liveAt; }
async function refresh() {
  clearTimeout(timer);
  try {
    if (!info) await load();
    else {
      const next = await get('/live');
      if (next.rev !== info.live.rev) await load(); else { use(next); showLive(); }
    }
    failed = false;
  } catch (err) {
    if (err.message === 'missing') return missing();
    failed = true;
    if (!info) { document.body.className = 'closed'; text('#line', 'Belum bisa ambil data bansosnya. Dicoba lagi otomatis.'); }
  }
  $('#stale').hidden = !failed || !info;
  if (document.hidden) return;
  const slow = failed || !info || ['expired', 'exhausted'].includes(info.status) || Date.now() - lastTouch > IDLE;
  clearTimeout(timer); timer = setTimeout(refresh, slow && info ? SLOW : POLL);
}
function missing() {
  info = null; pct = 0; document.body.className = 'closed';
  text('#title', 'Bansos nggak ketemu'); text('#message', ''); text('#left', ''); $('#stats').hidden = $('#timebox').hidden = true;
  text('#line', 'Link ini salah ketik atau bansosnya udah dihapus. Coba minta link barunya ke yang ngasih.');
}

/* Air */
const TOP = 16, BOTTOM = 98.5, yOf = (p) => TOP + (BOTTOM - TOP) * (1 - p / 100);
const canvas = $('canvas'), ctx = canvas.getContext('2d');
const WAVES = [[.5, 15, .004, .00045, '#1346a0'], [.75, 11, .0058, -.0006, '#1a58c4'], [1, 8, .0076, .0008, '#1f66dc']];
let painted = 0;
function draw(t) {
  requestAnimationFrame(draw);
  if (t - painted < 32) return; // 30 fps cukup buat air
  painted = t;
  const d = Math.min(devicePixelRatio, 2), w = canvas.clientWidth, h = canvas.clientHeight, resized = canvas.width !== Math.round(w * d) || canvas.height !== Math.round(h * d);
  if (still.matches && !resized && lv === pct) return;
  if (resized) { canvas.width = Math.round(w * d); canvas.height = Math.round(h * d); }
  ctx.setTransform(d, 0, 0, d, 0, 0); ctx.clearRect(0, 0, w, h);
  lv = still.matches || Math.abs(pct - lv) < .05 ? pct : lv + (pct - lv) * .1;
  if (lv <= 0) return;
  const y = yOf(lv) / 100 * h, time = still.matches ? 0 : t;
  WAVES.forEach(([alpha, amp, k, speed, color], i) => {
    const edge = (x) => y + (i - 2) * 9 + Math.sin(x * k + time * speed) * amp + Math.sin(x * k * 2.4 + time * speed * 1.8) * amp * .35;
    const g = ctx.createLinearGradient(0, y - 20, 0, h);
    g.addColorStop(0, color); g.addColorStop(.45, '#0f3c92'); g.addColorStop(1, '#050b1f');
    ctx.globalAlpha = alpha; ctx.fillStyle = g; ctx.beginPath(); ctx.moveTo(0, h);
    for (let x = 0; x <= w + 8; x += 8) ctx.lineTo(x, edge(x));
    ctx.lineTo(w + 8, h); ctx.fill();
    if (i < 2) return;
    ctx.globalAlpha = .55; ctx.strokeStyle = '#a9ceff'; ctx.lineWidth = 1.5; ctx.beginPath();
    for (let x = 0; x <= w + 8; x += 8) ctx.lineTo(x, edge(x));
    ctx.stroke();
  });
  ctx.globalAlpha = 1;
}

$('.search').oninput = showModels;
$('.more').onclick = () => { openAll = true; showModels(); document.querySelectorAll('.row')[8].focus(); };
$('#copykey').onclick = (e) => copy(e.currentTarget, info.key);
$('#copybase').onclick = (e) => copy(e.currentTarget, info.baseUrl + '/v1');
$('#all').onclick = (e) => copy(e.currentTarget, info.models.map((m) => m.id).join('\n'));
$('#snipcopy').onclick = (e) => copy(e.currentTarget, $('.snip pre').textContent);
for (const type of ['pointerdown', 'keydown', 'scroll']) addEventListener(type, () => { lastTouch = Date.now(); }, { passive: true });
document.addEventListener('visibilitychange', () => {
  if (document.hidden) { clearTimeout(timer); return; }
  lastTouch = Date.now();
  clearTimeout(timer); timer = setTimeout(refresh, Math.max(0, POLL - (Date.now() - liveAt)));
});
setInterval(() => { if (info && !document.hidden) { showClock(); if (info.status === 'active') showFeed(); } }, 1000);
requestAnimationFrame(draw);
refresh();
