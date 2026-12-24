'use strict';
const $ = (s) => document.querySelector(s);
const el = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const path = location.pathname.replace(/\/+$/, '');
const still = matchMedia('(prefers-reduced-motion: reduce)');
const POLL = 15000, SLOW = 60000, IDLE = 300000;

let info = null, live = null, tab = 0;
let clockSkew = 0, liveAt = 0, lastTouch = Date.now(), timer = 0, failed = false;

const num = (n, digits = 0) => n.toLocaleString('id-ID', { maximumFractionDigits: digits });
// Rounds down, so the page never promises more tokens than there are.
function tokens(n) {
  for (const [size, unit] of [[1e12, 'T'], [1e9, 'B'], [1e6, 'M'], [1e3, 'rb']]) {
    if (n >= size) { const v = n / size, d = v < 100 ? 1 : 0; return num(Math.floor(v * 10 ** d) / 10 ** d, d) + unit; }
  }
  return num(Math.max(0, Math.floor(n)));
}
const text = (s, v) => { $(s).textContent = v; };

/* Salin */
async function put(value) {
  try { await navigator.clipboard.writeText(value); return true; } catch { /* browser bawaan aplikasi */ }
  const area = el('textarea', { value, readOnly: true });
  area.style.cssText = 'position:fixed;top:0;opacity:0;font-size:16px';
  ($('dialog[open]') || document.body).append(area); area.select(); area.setSelectionRange(0, value.length);
  let ok = false; try { ok = document.execCommand('copy'); } catch { /* tetap gagal */ }
  area.remove(); return ok;
}
async function copy(target, value) {
  const label = target.querySelector('.btn') || target, before = label.dataset.t || (label.dataset.t = label.textContent);
  const ok = await put(value);
  label.textContent = ok ? 'Tersalin' : 'Gagal'; label.classList.toggle('ok', ok);
  text('#say', ok ? 'Tersalin: ' + value.slice(0, 80) : 'Gagal menyalin');
  if (ok) { const box = label.getBoundingClientRect(); splash(box.x + box.width / 2, 7); }
  clearTimeout(label._t); label._t = setTimeout(() => { label.textContent = before; label.classList.remove('ok'); }, 1500);
}

/* Contoh pemasangan */
function samples({ baseUrl, key, models }) {
  const model = models[0]?.id || 'nama-model';
  // Format ini dibaca OpenCode V1 dan V2.
  const opencode = {
    $schema: 'https://opencode.ai/config.json',
    model: 'bansos/' + model,
    provider: { bansos: { npm: '@ai-sdk/openai-compatible', name: 'Bansos', options: { baseURL: baseUrl + '/v1', apiKey: key }, models: { [model]: {} } } },
  };
  return [
    { name: 'OpenCode', note: 'opencode.json di folder project', code: JSON.stringify(opencode, null, 2) },
    { name: 'Claude Code', note: 'Jalankan di terminal.', code: `export ANTHROPIC_BASE_URL="${baseUrl}"\nexport ANTHROPIC_AUTH_TOKEN="${key}"\nexport ANTHROPIC_MODEL="${model}"\n\nclaude` },
    { name: 'Cursor', note: 'Buka Settings > Models > OpenAI API Key.', code: `API key    ${key}\nBase URL   ${baseUrl}/v1\nModel      ${model}` },
    { name: 'Python', note: 'Butuh paket openai.', code: `from openai import OpenAI\n\nclient = OpenAI(\n    base_url="${baseUrl}/v1",\n    api_key="${key}",\n)\nr = client.chat.completions.create(\n    model="${model}",\n    messages=[{"role": "user", "content": "Halo"}],\n)\nprint(r.choices[0].message.content)` },
    { name: 'cURL', note: 'Jalankan di terminal.', code: `curl ${baseUrl}/v1/chat/completions \\\n  -H "Authorization: Bearer ${key}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model": "${model}", "messages": [{"role": "user", "content": "Halo"}]}'` },
  ];
}
const typed = $('.typed');
let sample = null, typing = 0, seen = false;
// Yang belum diketik tetap ada tapi tak terlihat, jadi baris nggak loncat.
function paint(n) {
  const mine = [info.key, info.baseUrl, info.models[0]?.id].filter(Boolean), out = [], rest = [];
  let left = n;
  for (let s = sample.code; s;) {
    let at = s.length, hit = '';
    for (const word of mine) { const i = s.indexOf(word); if (i >= 0 && (i < at || (i === at && word.length > hit.length))) { at = i; hit = word; } }
    for (const [part, tag] of [[s.slice(0, at), 'span'], [hit, 'b']]) {
      if (!part) continue;
      if (left > 0) out.push(el(tag, { textContent: part.slice(0, left) }));
      if (left < part.length) rest.push(part.slice(Math.max(0, left)));
      left -= part.length;
    }
    s = s.slice(at + hit.length);
  }
  typed.replaceChildren(...out, el('i'), el('s', { textContent: rest.join('') }));
  typed.classList.toggle('done', !rest.length);
}
function type() {
  cancelAnimationFrame(typing);
  if (still.matches) return paint(1e9);
  let t = 0;
  const times = [...sample.code].map((c, i, all) => t += all[i - 1] === '\n' ? 7 : c === ' ' ? .3 : .4 + Math.random() * 1.4);
  const speed = Math.min(26, 2900 / t), from = performance.now();
  const step = (now) => {
    const at = (now - from) / speed, n = times.findIndex((x) => x > at);
    paint(n < 0 ? 1e9 : n);
    if (n >= 0) typing = requestAnimationFrame(step);
  };
  paint(0); typing = requestAnimationFrame(step);
}
// Di HP contohnya terbuka tepat di bawah tombolnya; di layar lebar jadi tab.
function dress() {
  const list = $('.tabs'), wide = !phone.matches;
  if (wide) list.setAttribute('role', 'tablist'); else list.removeAttribute('role');
  wide ? list.after($('.snip')) : list.querySelectorAll('.tool')[tab]?.after($('.snip'));
  list.querySelectorAll('.tool').forEach((b, i) => {
    for (const [name, on, value] of [['role', wide, 'tab'], ['aria-selected', wide, i === tab], ['aria-expanded', !wide, i === tab]]) on ? b.setAttribute(name, value) : b.removeAttribute(name);
    b.classList.toggle('on', i === tab); b.tabIndex = wide && i !== tab ? -1 : 0;
  });
  markTab();
}
function pick(i, focus) {
  const buttons = [...document.querySelectorAll('.tool')], b = buttons[i], before = b.getBoundingClientRect().top;
  tab = i; sample = samples(info)[i];
  text('#note', sample.note); text('#full', sample.code);
  $('.code').scrollLeft = 0;
  dress();
  if (phone.matches && seen) scrollBy(0, b.getBoundingClientRect().top - before);
  if (focus) b.focus({ preventScroll: true });
}
function markTab() {
  const b = $('.tool.on'), mark = $('.tabs i');
  if (b) { mark.style.width = b.offsetWidth + 'px'; mark.style.translate = b.offsetLeft + 'px'; }
}
function showSample() {
  const all = samples(info);
  $('.tabs').after($('.snip'));
  $('.tabs').replaceChildren(el('i'), ...all.map(({ name }, i) => {
    const b = el('button', { className: 'tool', textContent: name, onclick: () => { pick(i); type(); } });
    b.setAttribute('aria-controls', 'snip'); return b;
  }));
  // Semua contoh ditumpuk tak terlihat, jadi tinggi kotak sama di tiap tab.
  $('.code').replaceChildren(...all.map(({ code }) => { const g = el('pre', { className: 'ghost', textContent: code }); g.setAttribute('aria-hidden', true); return g; }), typed);
  cancelAnimationFrame(typing);
  pick(tab); paint(seen || still.matches ? 1e9 : 0);
}
new IntersectionObserver(([e], self) => {
  if (!e.isIntersecting || !sample) return;
  self.disconnect(); seen = true; type();
}, { threshold: .25 }).observe($('.snip'));

/* Isi yang jarang berubah */
function showModels() {
  const q = $('.search').value.trim().toLowerCase(), list = info.models.filter((m) => m.id.toLowerCase().includes(q));
  $('.models').replaceChildren(...list.map((m, i) => {
    const row = el('button', { className: 'row', onclick: () => copy(row, m.id) },
      el('code', { textContent: m.id }), el('small', { textContent: m.context ? `${tokens(m.context).replace('rb', 'K')} konteks` : '' }), el('span', { className: 'btn', textContent: 'Salin' }));
    row.setAttribute('aria-label', 'Salin ' + m.id);
    const li = el('li', {}, row); li.style.setProperty('--i', Math.min(i, 14)); return li;
  }));
  if (!list.length) $('.models').append(el('li', { className: 'none', textContent: q ? 'Model itu nggak ada di bansos ini.' : 'Belum ada model yang bisa dipakai.' }));
}
function showInfo() {
  const open = info.status === 'active';
  document.title = info.title;
  text('#title', info.title);
  text('#message', info.message || (open ? 'Token gratis buat siapa aja yang punya link ini. Salin key, pasang di tools lu, langsung jalan.' : ''));
  document.body.classList.remove('loading'); document.body.classList.toggle('closed', !open);
  if (open) {
    info.models ||= [];
    text('#key', info.key); text('#base', info.baseUrl + '/v1'); text('#count', info.models.length + ' model');
    showModels(); showSample();
  } else if (sheet.open) sheet.close();
  $('.ruler').replaceChildren(...(info.budget && open ? Array.from({ length: 21 }, (_, i) => {
    const major = i % 5 === 0, line = el('i', { className: major ? 'maj' : '' }), top = yOf(i * 5) + '%';
    line.style.top = top;
    if (!major) return [line];
    const label = el('span', { textContent: tokens(info.budget * i / 20) }); label.style.top = top; label._p = i * 5;
    return [line, label];
  }).flat() : []));
}

/* Lembaran model di HP */
const sheet = $('#sheet'), grip = $('#closesheet'), panel = $('.panel'), phone = matchMedia('(max-width: 640px)');
function place() {
  if (phone.matches) sheet.append(panel); else { if (sheet.open) sheet.close(); $('.stage').append(panel); }
  dress();
}
phone.addEventListener('change', place); place();
addEventListener('resize', markTab);
document.fonts?.ready.then(markTab);
$('#opensheet').onclick = () => sheet.showModal();
sheet.onclick = (e) => { if (e.target === sheet && e.clientY < sheet.getBoundingClientRect().top) sheet.close(); };
let grab = null;
grip.onclick = () => { if (!grip._moved) sheet.close(); };
grip.onpointerdown = (e) => { grab = { y: e.clientY, t: e.timeStamp }; grip._moved = false; grip.setPointerCapture(e.pointerId); };
grip.onpointermove = (e) => {
  if (!grab) return;
  const dy = Math.max(0, e.clientY - grab.y);
  if (dy > 6) { grip._moved = true; sheet.classList.add('drag'); sheet.style.translate = `0 ${dy}px`; }
};
grip.onpointerup = grip.onpointercancel = (e) => {
  if (!grab) return;
  const dy = e.clientY - grab.y, fast = dy / (e.timeStamp - grab.t) > .5; grab = null;
  sheet.classList.remove('drag'); sheet.style.translate = '';
  if (e.type === 'pointerup' && (dy > 110 || (dy > 24 && fast))) sheet.close();
};

/* Angka yang bergerak */
const ENDINGS = {
  exhausted: 'Tangkinya kering. Makasih udah ikut, sampai ketemu di bansos berikutnya.',
  expired: 'Waktunya udah lewat. Makasih udah ikut, sampai ketemu di bansos berikutnya.',
  paused: 'Bansosnya lagi dijeda. Coba buka lagi nanti, link ini tetap sama.',
};
function showLive(fresh = 0) {
  const left = Math.max(0, info.budget - live.used), open = info.status === 'active';
  pct = info.budget ? left / info.budget * 100 : 100;
  if (info.status === 'expired' && !info.budget) pct = 0;
  life = open ? 1 + Math.min(.7, Math.log10(1 + live.perMinute) / 10) : 1;
  roll(info.budget ? left : live.used);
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
  for (const label of document.querySelectorAll('.ruler span')) label.classList.toggle('off', !was.hidden && Math.abs(label._p - before) < 4);
  showFeed(fresh);
  if (!phase) for (let i = 0; i < Math.min(fresh, 3); i++) setTimeout(() => drip(W * (.1 + Math.random() * .8), -20, 4), i * 260);
}
function ago(s) { return s < 5 ? 'barusan' : s < 60 ? `${s} dtk lalu` : s < 3600 ? `${s / 60 | 0} mnt lalu` : `${s / 3600 | 0} jam lalu`; }
function showFeed(fresh) {
  $('.feed ul').replaceChildren(...(live.recent.length ? live.recent.map((r, i) => {
    const li = el('li', { className: i < fresh ? 'in' : '' }, el('code', { textContent: r.m }), el('b', {}, tokens(r.t), el('small', { textContent: 'token' })), el('span', { className: 'ago' }));
    li.style.setProperty('--i', i); return li;
  }) : [el('li', { className: 'none', textContent: 'Belum ada pemakaian baru.' })]));
  showAges();
}
function showAges() {
  const passed = (Date.now() - liveAt) / 1000 | 0;
  document.querySelectorAll('.ago').forEach((e, i) => { e.textContent = ago(live.recent[i].s + passed); });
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
  const first = !info;
  info = await get('/data');
  const fresh = use(info.live);
  if (first && info.status !== 'active') finish();
  showInfo(); showLive(fresh); showClock();
  if (!first) return;
  if (info.status !== 'active') lv = still.matches ? pct : Math.min(100, pct + 14);
  else if (!phase) lv = pct;
}
function use(next) {
  const fresh = live ? Math.max(0, next.requests - live.requests) : 0;
  live = next; liveAt = Date.now(); clockSkew = Date.parse(next.now) - liveAt; return fresh;
}
async function refresh() {
  clearTimeout(timer);
  try {
    if (!info) await load();
    else {
      const next = await get('/live');
      if (next.rev !== info.live.rev) await load(); else showLive(use(next));
    }
    failed = false;
  } catch (err) {
    if (err.message === 'missing') return missing();
    failed = true;
    if (!info) { finish(); document.body.className = 'closed'; text('#line', 'Belum bisa ambil data bansosnya. Dicoba lagi otomatis.'); }
  }
  $('#stale').hidden = !failed || !info;
  if (document.hidden) return;
  const slow = failed || !info || ['expired', 'exhausted'].includes(info.status) || Date.now() - lastTouch > IDLE;
  clearTimeout(timer); timer = setTimeout(refresh, slow && info ? SLOW : POLL);
}
function missing() {
  finish(); if (sheet.open) sheet.close();
  info = null; pct = 0; count = null; document.body.className = 'closed';
  text('#title', 'Bansos nggak ketemu'); text('#message', ''); text('#left', ''); $('#stats').hidden = $('#timebox').hidden = $('.was').hidden = true;
  text('#line', 'Link ini salah ketik atau bansosnya udah dihapus. Coba minta link barunya ke yang ngasih.');
}

/* Air: permukaan pegas, tetes, dan pembuka */
const TOP = 16, BOTTOM = 98.5, yOf = (p) => TOP + (BOTTOM - TOP) * (1 - p / 100), CELL = 8;
const canvas = $('canvas'), ctx = canvas.getContext('2d'), numeral = $('#left');
const WAVES = [[.5, 15, .004, .00045, '#1346a0'], [.75, 11, .0058, -.0006, '#184fb4'], [1, 8, .0076, .0008, '#1c5dd0']];
let pct = 0, lv = 0, lvSpeed = 0, life = 1, W = innerWidth, H = innerHeight;
let high = [], speed = [], beads = [], rings = [], count = null, shown = 0;
let phase = '', phaseAt = 0, clock = 0, last = 0, frame = 0, visible = true, drawn = '';

// Refresh selalu mulai dari atas dengan pembukanya.
history.scrollRestoration = 'manual';
if (!still.matches) { phase = 'hang'; document.body.classList.add('intro'); }
function finish(gentle) {
  if (!phase) return;
  phase = ''; beads = beads.filter((b) => !b.main);
  document.body.classList.remove('intro');
  if (gentle) { document.body.classList.add('opened'); setTimeout(() => document.body.classList.remove('opened'), 2600); return; }
  if (!info) return;
  lv = pct; lvSpeed = 0; high.fill(0); speed.fill(0);
  if (count) { numeral.textContent = tokens(count.to); shown = count.to; count = null; }
}
function roll(to) {
  if (still.matches || (!phase && !shown) || !visible) { count = null; shown = to; numeral.textContent = tokens(to); return; }
  if (to !== (count ? count.to : shown)) count = { from: shown, to, at: phase === 'hang' || phase === 'fall' ? 0 : clock, ms: phase ? 1500 : 900 };
}

const surface = (x) => yOf(lv) / 100 * H + (high[Math.round(x / CELL)] || 0);
// Dorongan yang jumlahnya nol, jadi riak nggak menambah isi air.
function disturb(x, force, wide = 3) {
  const c = Math.round(x / CELL);
  for (let i = -wide * 3; i <= wide * 3; i++) if (c + i >= 0 && c + i < speed.length) { const u = i * i / (wide * wide); speed[c + i] += force * (1 - 2 * u) * Math.exp(-u); }
}
function drip(x, y, r) { if (!still.matches && visible && beads.length < 60) beads.push({ x, y, vx: 0, vy: 0, r }); }
function splash(x, force, drops = 5) {
  if (still.matches || !visible) return;
  disturb(x, force);
  const y = surface(x);
  for (let i = 0; i < drops; i++) beads.push({ x, y: y - 4, vx: (Math.random() - .5) * force * 45, vy: -force * (22 + Math.random() * 34), r: 1.5 + Math.random() * 2.5, spray: true });
}
function step(dt) {
  // Permukaan
  for (let pass = 0; pass < 2; pass++) {
    const n = high.length;
    for (let i = 0; i < n; i++) speed[i] = (speed[i] + ((high[i - 1] ?? high[i]) + (high[i + 1] ?? high[i]) - 2 * high[i]) * .3 - high[i] * .0012) * .988;
    for (let i = 0; i < n; i++) high[i] = (high[i] + speed[i]) * .997;
  }
  // Tinggi air
  if (phase !== 'hang' && phase !== 'fall') {
    lvSpeed += ((pct - lv) * 16 - lvSpeed * 5.6) * dt; lv = Math.max(0, lv + lvSpeed * dt);
    if (Math.abs(pct - lv) < .02 && Math.abs(lvSpeed) < .02) { lv = pct; lvSpeed = 0; }
  }
  // Tetes
  beads = beads.filter((b) => {
    if (b.main && phase === 'hang') return true;
    b.vy += (b.main ? 5200 : 1500) * dt; b.x += b.vx * dt; b.y += b.vy * dt;
    if (b.main) { if (b.y < H - 6) return true; land(b.x); return false; }
    if (b.vy < 0 || b.y < surface(b.x)) return b.y < H + 20;
    disturb(b.x, b.spray ? b.r * .25 : b.r * .8, b.spray ? 1 : 2);
    if (!b.spray) rings.push({ x: b.x, at: clock, size: 60 });
    return false;
  });
  rings = rings.filter((r) => clock - r.at < 1100);
}
function land(x) {
  phase = 'rise'; phaseAt = clock; lv = 0; lvSpeed = 0;
  if (count) count.at = clock;
  disturb(x, 30, 9); splash(x, 13, 14);
  rings.push({ x, at: clock, size: W * .5 });
}
function open() {
  if (phase === 'hang') {
    let main = beads.find((b) => b.main);
    if (!main) { phaseAt = clock; beads.push(main = { x: W / 2, y: H * .3, vx: 0, vy: 0, r: 0, main: true }); }
    const age = clock - phaseAt, grow = Math.min(1, age / 450);
    main.x = W / 2; main.y = H * .3;
    main.r = 12 * (1 - (1 - grow) ** 3) + Math.sin(age / 260) * 1.2 * grow;
    if (info && age > 650) phase = 'fall';
  } else if (phase === 'rise' && clock - phaseAt > 700) finish(true);
}
function bead({ x, y, vy, r, main }) {
  const s = Math.min(1.6, Math.abs(vy) / 900) + (main ? .5 : 0), top = vy < 0 ? 1 : -1;
  ctx.beginPath(); ctx.moveTo(x, y + top * r * (1 + s * 1.3));
  ctx.bezierCurveTo(x + r * .5, y + top * r * .8, x + r, y + top * r * .5, x + r, y);
  ctx.arc(x, y, r, 0, Math.PI, top > 0);
  ctx.bezierCurveTo(x - r, y + top * r * .5, x - r * .5, y + top * r * .8, x, y + top * r * (1 + s * 1.3));
  const g = ctx.createLinearGradient(x, y - r * 2, x, y + r);
  g.addColorStop(0, '#d8e8ff'); g.addColorStop(1, '#2f78ee'); ctx.fillStyle = g; ctx.fill();
}
function draw(t) {
  frame = visible ? requestAnimationFrame(draw) : 0;
  const w = canvas.clientWidth, h = canvas.clientHeight, d = Math.min(devicePixelRatio, 2), size = `${w} ${h} ${d}`, resized = drawn !== size;
  const calm = !phase && !count && !beads.length && !rings.length && lv === pct && !speed.some((v) => Math.abs(v) > .02);
  if (!resized && (still.matches ? lv === pct : calm && t - last < 32)) return;
  const passed = Math.min(64, t - last); last = t; W = w; H = h;
  if (resized) {
    drawn = size; canvas.width = Math.round(w * d); canvas.height = Math.round(h * d);
    const n = Math.ceil(w / CELL) + 2; high = Array.from({ length: n }, (_, i) => high[i] || 0); speed = Array.from({ length: n }, (_, i) => speed[i] || 0);
  }
  if (still.matches) lv = pct;
  else {
    clock += passed; open();
    const parts = Math.max(1, Math.round(passed / 16.7)); for (let i = 0; i < parts; i++) step(passed / parts / 1000);
  }
  if (count?.at) {
    const p = Math.min(1, (clock - count.at) / count.ms), ease = 1 - (1 - p) ** 4;
    shown = p < 1 ? count.from + (count.to - count.from) * ease : count.to; numeral.textContent = tokens(shown);
    if (p === 1) count = null;
  }
  ctx.setTransform(d, 0, 0, d, 0, 0); ctx.clearRect(0, 0, w, h);
  const base = yOf(lv) / 100 * h + (pct ? 0 : (1 - Math.min(1, lv / 2)) * h * .05), wet = phase !== 'hang' && phase !== 'fall' && info && base < h + 12;
  if (wet) WAVES.forEach(([alpha, amp, k, pace, color], i) => {
    const rough = amp * life * Math.min(1, lv / 8), edge = (x) => base + (i - 2) * 9 + Math.sin(x * k + clock * pace) * rough + Math.sin(x * k * 2.4 + clock * pace * 1.8) * rough * .35 + (high[x / CELL] || 0) * (.4 + i * .3);
    const g = ctx.createLinearGradient(0, base - 20, 0, h);
    g.addColorStop(0, color); g.addColorStop(.45, '#0f3c92'); g.addColorStop(1, '#050b1f');
    ctx.globalAlpha = alpha; ctx.fillStyle = g; ctx.beginPath(); ctx.moveTo(0, h);
    for (let x = 0; x <= w + CELL; x += CELL) ctx.lineTo(x, edge(x));
    ctx.lineTo(w + CELL, h); ctx.fill();
    if (i < 2) return;
    ctx.globalAlpha = .7; ctx.strokeStyle = '#b9d7ff'; ctx.lineWidth = 1.5; ctx.beginPath();
    for (let x = 0; x <= w + CELL; x += CELL) ctx.lineTo(x, edge(x));
    ctx.stroke();
  });
  for (const r of rings) {
    const p = (clock - r.at) / 1100, wide = r.size * (1 - (1 - p) ** 3);
    ctx.globalAlpha = (1 - p) * .5; ctx.strokeStyle = '#b9d7ff'; ctx.lineWidth = 1.5;
    for (const k of [1, .6]) { ctx.beginPath(); ctx.ellipse(r.x, surface(r.x) + 6, wide * k, wide * k * .09, 0, 0, Math.PI * 2); ctx.stroke(); }
  }
  ctx.globalAlpha = 1; beads.forEach(bead);
  const bob = high[Math.round(w * .2 / CELL)] || 0;
  numeral.style.translate = Math.abs(bob) > .3 ? `0 ${Math.max(-14, Math.min(14, bob * .5)).toFixed(1)}px` : '';
}
new IntersectionObserver(([e]) => {
  visible = e.isIntersecting;
  if (!visible) { finish(); if (count) { shown = count.to; numeral.textContent = tokens(shown); count = null; } }
  else if (!frame) { last = performance.now(); frame = requestAnimationFrame(draw); }
}).observe($('.tank'));

let pointer = null;
$('.tank').addEventListener('pointermove', (e) => {
  if (e.pointerType !== 'mouse' || still.matches || phase) return;
  const box = canvas.getBoundingClientRect(), x = e.clientX - box.x, y = e.clientY - box.y;
  if (pointer) {
    const near = Math.exp(-Math.abs(y - surface(x)) / 110), push = Math.min(40, Math.hypot(x - pointer.x, y - pointer.y));
    if (near > .05) disturb(x, (y >= pointer.y ? 1 : -1) * push * near * .045, 2);
  }
  pointer = { x, y };
});
$('.tank').addEventListener('click', (e) => {
  if (e.target.closest('button,input,code,.panel') || phase || !info || !pct) return;
  const box = canvas.getBoundingClientRect(), x = e.clientX - box.x, y = e.clientY - box.y;
  if (y < surface(x) - 10) drip(x, y, 7); else splash(x, 5, 4);
});

$('.search').oninput = showModels;
$('#copykey').onclick = (e) => copy(e.currentTarget, info.key);
$('#copybase').onclick = (e) => copy(e.currentTarget, info.baseUrl + '/v1');
$('#all').onclick = (e) => copy(e.currentTarget, info.models.map((m) => m.id).join('\n'));
$('#snipcopy').onclick = (e) => copy(e.currentTarget, sample.code);
$('.code').onclick = () => { cancelAnimationFrame(typing); paint(1e9); };
$('.tabs').onkeydown = (e) => {
  const move = { ArrowRight: 1, ArrowLeft: -1 }[e.key], n = document.querySelectorAll('.tool').length;
  if (move && !phone.matches) { e.preventDefault(); pick((tab + move + n) % n, true); type(); }
};
for (const kind of ['pointerdown', 'keydown', 'scroll', 'wheel']) addEventListener(kind, () => { lastTouch = Date.now(); if (info) finish(); }, { passive: true });
document.addEventListener('visibilitychange', () => {
  if (document.hidden) { clearTimeout(timer); return; }
  lastTouch = Date.now();
  clearTimeout(timer); timer = setTimeout(refresh, info ? Math.max(0, POLL - (Date.now() - liveAt)) : 0);
});
setInterval(() => { if (info && !document.hidden) { showClock(); if (info.status === 'active') showAges(); } }, 1000);
refresh();
