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
  document.body.append(area); area.select(); area.setSelectionRange(0, value.length);
  let ok = false; try { ok = document.execCommand('copy'); } catch { /* tetap gagal */ }
  area.remove(); return ok;
}
async function copy(target, value) {
  const label = target.querySelector('.btn') || target, before = label.dataset.t || (label.dataset.t = label.textContent);
  const ok = await put(value);
  label.textContent = ok ? 'Tersalin' : 'Gagal'; label.classList.toggle('ok', ok);
  text('#say', ok ? 'Tersalin: ' + value.slice(0, 80) : 'Gagal menyalin');
  if (ok) { const box = label.getBoundingClientRect(); splash(box.x + box.width / 2, 5); }
  clearTimeout(label._t); label._t = setTimeout(() => { label.textContent = before; label.classList.remove('ok'); }, 1500);
}

/* Key tampil tersamar biar nggak ikut ke screenshot; menyalin tetap dapat yang utuh */
let bare = false;
const cover = () => bare || !info.key ? info.key : info.key.slice(0, 7) + '•'.repeat(8) + info.key.slice(-4);
document.addEventListener('copy', (e) => {
  const picked = String(getSelection());
  if (!info?.key || bare || !picked.includes(cover())) return;
  e.clipboardData.setData('text/plain', picked.replaceAll(cover(), info.key)); e.preventDefault();
});
$('#peek').onclick = () => {
  bare = !bare; text('#key', cover()); text('#peek', bare ? 'Tutup' : 'Lihat'); $('#peek').setAttribute('aria-pressed', bare);
  showSample(); paint(1e9);
};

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
    { name: 'OpenCode', note: 'Isi file opencode.json', code: JSON.stringify(opencode, null, 2) },
    { name: 'Claude Code', note: 'Jalankan di terminal.', code: `export ANTHROPIC_BASE_URL="${baseUrl}"\nexport ANTHROPIC_AUTH_TOKEN="${key}"\nexport ANTHROPIC_MODEL="${model}"\n\nclaude` },
    { name: 'Cursor', note: 'Buka Settings > Models > OpenAI API Key.', code: `API key    ${key}\nBase URL   ${baseUrl}/v1\nModel      ${model}` },
    { name: 'Python', note: 'Butuh paket openai.', code: `from openai import OpenAI\n\nclient = OpenAI(\n    base_url="${baseUrl}/v1",\n    api_key="${key}",\n)\nr = client.chat.completions.create(\n    model="${model}",\n    messages=[{"role": "user", "content": "Halo"}],\n)\nprint(r.choices[0].message.content)` },
    { name: 'cURL', note: 'Jalankan di terminal.', code: `curl ${baseUrl}/v1/chat/completions \\\n  -H "Authorization: Bearer ${key}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"model": "${model}", "messages": [{"role": "user", "content": "Halo"}]}'` },
  ];
}
const typed = $('.typed');
let sample = null, typing = 0, seen = false;
const done = new Set(); // tiap contoh cuma diketik sekali
// Yang belum diketik tetap ada tapi tak terlihat, jadi baris nggak loncat.
function paint(n) {
  const mine = [cover(), info.baseUrl, info.models[0]?.id].filter(Boolean), out = [], rest = [];
  let left = n;
  for (let s = sample.view; s;) {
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
  if (still.matches || done.has(tab)) return paint(1e9);
  done.add(tab);
  let t = 0;
  const times = [...sample.view].map((c, i, all) => t += all[i - 1] === '\n' ? 7 : c === ' ' ? .3 : .4 + Math.random() * 1.4);
  const speed = Math.min(12, 1300 / t), from = performance.now();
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
  tab = i; sample = samples(info)[i]; sample.view = sample.code.replaceAll(info.key, cover());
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
  $('.code').replaceChildren(...all.map(({ code }) => { const g = el('pre', { className: 'ghost', textContent: code.replaceAll(info.key, cover()) }); g.setAttribute('aria-hidden', true); return g; }), typed);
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
    text('#key', cover()); text('#base', info.baseUrl + '/v1');
    // Pencarian dan salin semua cuma berguna kalau modelnya banyak.
    $('.search').hidden = info.models.length < 7; $('#all').hidden = info.models.length < 2;
    showModels(); showSample();
  }
}

const phone = matchMedia('(max-width: 640px)');
phone.addEventListener('change', dress);
addEventListener('resize', markTab);
document.fonts?.ready.then(markTab);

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
  text('#line', ENDINGS[info.status] || (info.budget ? live.used ? `token tersisa dari ${tokens(info.budget)}` : 'token, belum ada yang kepakai' : 'token udah terpakai, budgetnya tanpa batas'));
  $('#ratebox').hidden = !open || !live.perMinute; $('#reqbox').hidden = !open || !live.requests;
  text('#rate', tokens(live.perMinute));
  const minutes = info.budget && live.perMinute ? left / live.perMinute : 0;
  $('#etabox').hidden = !open || !minutes || minutes > 60 * 24 * 60;
  text('#eta', minutes < 60 ? `${Math.max(1, Math.round(minutes))} menit lagi` : minutes < 2880 ? `${num(minutes / 60, 1)} jam lagi` : `${num(minutes / 1440)} hari lagi`);
  text('#requests', num(live.requests));
  showFeed(fresh);
  if (!phase) for (let i = 0; i < Math.min(fresh, 3); i++) setTimeout(() => drip(box.x + box.w * (.1 + Math.random() * .8), -20, 4), i * 260);
}
function ago(s) { return s < 5 ? 'barusan' : s < 60 ? `${s} dtk lalu` : s < 3600 ? `${s / 60 | 0} mnt lalu` : `${s / 3600 | 0} jam lalu`; }
function showFeed(fresh) {
  $('.feed ul').replaceChildren(...(live.recent.length ? live.recent.map((r, i) => {
    const li = el('li', { className: i < fresh ? 'in' : '' }, el('code', { textContent: r.m }), el('b', {}, tokens(r.t), el('small', { textContent: 'token' })), el('span', { className: 'ago' }));
    li.style.setProperty('--i', i); return li;
  }) : [el('li', { className: 'none' }, 'Belum ada request. Yang masuk bakal muncul di sini.')]));
  showAges();
}
function showAges() {
  const passed = (Date.now() - liveAt) / 1000 | 0;
  document.querySelectorAll('.ago').forEach((e, i) => { e.textContent = ago(live.recent[i].s + passed); });
}
function showClock() {
  $('#timebox').hidden = info.status !== 'active' && info.status !== 'paused';
  if (!info.expiresAt) { text('#timenote', 'Masa aktif'); text('#time', 'Sampai habis'); return; }
  const s = Math.max(0, (Date.parse(info.expiresAt) - Date.now() - clockSkew) / 1000 | 0), days = s / 86400 | 0, two = (n) => String(n | 0).padStart(2, '0');
  text('#time', (days ? `${days} hari ` : '') + `${two(s % 86400 / 3600)}:${two(s % 3600 / 60)}:${two(s % 60)}`);
  text('#timenote', 'Ditutup dalam');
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
  finish();
  info = null; pct = 0; count = null; document.body.className = 'closed';
  text('#title', 'Bansos nggak ketemu'); text('#message', ''); write(''); for (const e of document.querySelectorAll('.facts div')) e.hidden = true;
  text('#line', 'Link ini salah ketik atau bansosnya udah dihapus. Coba minta link barunya ke yang ngasih.');
}

/* Angka adalah tangkinya: air digambar di dalam bentuk angka */
const CELL = 6, TRACK = -.045, FACE = "'Plus Jakarta Sans',system-ui,sans-serif";
const canvas = $('canvas'), ctx = canvas.getContext('2d'), numeral = $('#left');
const WAVES = [[.55, .03, 2.2, .0011, '#5b9bff', '#2458c8'], [1, .02, 3.4, -.0016, '#a8d0ff', '#2f6cf0']];
let pct = 0, lv = 0, lvSpeed = 0, life = 1, label = '';
let high = [], speed = [], beads = [], rings = [], count = null, shown = 0;
let phase = '', phaseAt = 0, clock = 0, last = 0, frame = 0, visible = true, sized = '', drawn = '';
let box = { x: 0, w: 0, top: 0, base: 0, size: 0 };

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
  if (count) { shown = count.to; write(tokens(shown)); count = null; }
}
function write(v) { if (v !== label) numeral.textContent = label = v; }
function roll(to) {
  if (still.matches || (!phase && !shown) || !visible) { count = null; shown = to; write(tokens(to)); return; }
  if (to !== (count ? count.to : shown)) count = { from: shown, to, at: phase === 'hang' || phase === 'fall' ? 0 : clock, ms: phase ? 1500 : 900 };
}

function glyphs(word, size) {
  ctx.font = `700 ${size}px ${FACE}`;
  let x = 0; const out = [...word].map((c) => { const at = x; x += ctx.measureText(c).width + TRACK * size; return [c, at]; });
  return [out, Math.max(0, x - TRACK * size)];
}
// Ukuran dipas sekali untuk angka terlebar, jadi nggak berubah selama menghitung.
function measure(tank) {
  const at = numeral.getBoundingClientRect(), wide = Math.max(glyphs('888M', 100)[1], glyphs(count ? tokens(count.to) : label, 100)[1]);
  const size = Math.min(parseFloat(getComputedStyle(numeral).height) / .8, at.width / wide * 100), top = at.top - tank.top + (at.height - size * .8) / 2;
  box = { x: at.left - tank.left - size * .04, w: glyphs(label || '888M', size)[1], top: top + size * .04, base: top + size * .76, size };
}
const inside = (x) => x > box.x && x < box.x + box.w;
const surface = (x) => box.base - (box.base - box.top) * (pct ? Math.max(lv, 4) : lv) / 100 * 1.07 + (high[Math.round(x / CELL)] || 0);
// Dorongan yang jumlahnya nol, jadi riak nggak menambah isi air.
function disturb(x, force, wide = 3) {
  const c = Math.round(x / CELL);
  for (let i = -wide * 3; i <= wide * 3; i++) if (c + i >= 0 && c + i < speed.length) { const u = i * i / (wide * wide); speed[c + i] += force * (1 - 2 * u) * Math.exp(-u); }
}
function drip(x, y, r) { if (!still.matches && visible && beads.length < 60) beads.push({ x, y, vx: 0, vy: 0, r }); }
function splash(at, force, drops = 5) {
  if (still.matches || !visible || !pct) return;
  const x = Math.min(box.x + box.w * .9, Math.max(box.x + box.w * .1, at)), y = surface(x);
  disturb(x, force);
  for (let i = 0; i < drops; i++) beads.push({ x, y: y - 4, vx: (Math.random() - .5) * force * 55, vy: -force * (30 + Math.random() * 45), r: 1.5 + Math.random() * 2.5, spray: true });
}
function step(dt) {
  for (let pass = 0; pass < 2; pass++) {
    const n = high.length;
    for (let i = 0; i < n; i++) speed[i] = (speed[i] + ((high[i - 1] ?? high[i]) + (high[i + 1] ?? high[i]) - 2 * high[i]) * .3 - high[i] * .002) * .986;
    for (let i = 0; i < n; i++) high[i] = (high[i] + speed[i]) * .997;
  }
  if (phase !== 'hang' && phase !== 'fall') {
    lvSpeed += ((pct - lv) * 16 - lvSpeed * 5.6) * dt; lv = Math.max(0, lv + lvSpeed * dt);
    if (Math.abs(pct - lv) < .02 && Math.abs(lvSpeed) < .02) { lv = pct; lvSpeed = 0; }
  }
  beads = beads.filter((b) => {
    if (b.main && phase === 'hang') return true;
    b.vy += (b.main ? 4200 : 1500) * dt; b.x += b.vx * dt; b.y += b.vy * dt;
    if (b.main) { if (b.y < box.base) return true; land(b.x); return false; }
    if (b.vy < 0 || !inside(b.x) || b.y < surface(b.x)) return b.y < canvas.clientHeight + 20;
    disturb(b.x, b.spray ? b.r * .15 : b.r * .5, b.spray ? 1 : 2);
    return false;
  });
  rings = rings.filter((r) => clock - r.at < 1200);
}
function land(x) {
  phase = 'rise'; phaseAt = clock; lv = 0; lvSpeed = 0;
  if (count) { count.at = clock; write('0'); }
  disturb(x, box.size * .05, 7); splash(x, 11, 16);
  rings.push({ x, at: clock, size: box.size * 1.9 });
}
function open() {
  if (phase === 'hang') {
    let main = beads.find((b) => b.main);
    if (!main) { phaseAt = clock; beads.push(main = { vx: 0, vy: 0, r: 0, main: true }); }
    const age = clock - phaseAt, grow = Math.min(1, age / 450);
    main.x = box.x + box.w / 2; main.y = Math.max(40, box.top - box.size * .35);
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
const mask = document.createElement('canvas');
let masked = '';
// Bentuk angka digambar sekali per nilai; destination-in lalu membuang air di luar bentuknya.
function shape(d) {
  const key = [label, box.size, d, document.fonts?.status].join(), pad = box.size * .1, w = box.w + pad * 2, h = box.size * 1.1;
  if (key !== masked) {
    masked = key; mask.width = Math.ceil(w * d); mask.height = Math.ceil(h * d);
    const m = mask.getContext('2d'); m.scale(d, d); m.font = `700 ${box.size}px ${FACE}`;
    for (const [c, x] of glyphs(label, box.size)[0]) m.fillText(c, pad + x, box.size * .8);
  }
  ctx.globalCompositeOperation = 'destination-in';
  ctx.drawImage(mask, box.x - pad, box.base - box.size * .8, mask.width / d, mask.height / d);
  ctx.globalCompositeOperation = 'destination-over'; ctx.fillStyle = '#465b92';
  for (const [c, x] of glyphs(label, box.size)[0]) ctx.fillText(c, box.x + x, box.base);
  ctx.globalCompositeOperation = 'source-over';
}
function draw(t) {
  frame = visible ? requestAnimationFrame(draw) : 0;
  const tank = canvas.getBoundingClientRect(), w = canvas.clientWidth, h = canvas.clientHeight, d = Math.min(devicePixelRatio, 2);
  const calm = !phase && !count && !beads.length && !rings.length && lv === pct && !speed.some((v) => Math.abs(v) > .02);
  if (calm && t - last < 32) return;
  const passed = Math.min(64, t - last); last = t;
  measure(tank);
  const now = [w, h, d, label, pct, box.x, box.top, box.size, document.fonts?.status].join();
  if (still.matches && now === drawn) return;
  drawn = now;
  if (sized !== `${w} ${h} ${d}`) {
    sized = `${w} ${h} ${d}`; canvas.width = Math.round(w * d); canvas.height = Math.round(h * d);
    const n = Math.ceil(w / CELL) + 2; high = Array.from({ length: n }, (_, i) => high[i] || 0); speed = Array.from({ length: n }, (_, i) => speed[i] || 0);
  }
  if (still.matches) lv = pct;
  else {
    clock += passed; open();
    const parts = Math.max(1, Math.round(passed / 16.7)); for (let i = 0; i < parts; i++) step(passed / parts / 1000);
  }
  if (count?.at) {
    const p = Math.min(1, (clock - count.at) / count.ms), ease = 1 - (1 - p) ** 4;
    shown = p < 1 ? count.from + (count.to - count.from) * ease : count.to; write(tokens(shown));
    if (p === 1) count = null;
    box.w = glyphs(label, box.size)[1];
  }
  ctx.setTransform(d, 0, 0, d, 0, 0); ctx.clearRect(0, 0, w, h);
  if (label && phase !== 'hang' && phase !== 'fall') {
    const from = Math.floor(box.x / CELL - 1) * CELL, to = box.x + box.w + CELL * 2, { size } = box;
    if (pct || lv > .05) for (const [alpha, amp, k, pace, light, deep] of WAVES) {
      const g = ctx.createLinearGradient(0, surface(0) - high[0], 0, box.base + size * .1);
      g.addColorStop(0, light); g.addColorStop(.3, '#4d8dfb'); g.addColorStop(1, deep);
      ctx.globalAlpha = alpha; ctx.fillStyle = g; ctx.beginPath(); ctx.moveTo(from, h);
      for (let x = from; x <= to; x += CELL) ctx.lineTo(x, surface(x) - (alpha < 1 ? size * .035 : 0) + Math.sin(x / size * k + clock * pace) * size * amp * life);
      ctx.lineTo(to, h); ctx.fill();
    }
    ctx.globalAlpha = 1;
    shape(d);
  }
  for (const r of rings) {
    const p = (clock - r.at) / 1200, wide = r.size * (1 - (1 - p) ** 3);
    ctx.globalAlpha = (1 - p) * .6; ctx.strokeStyle = '#8cbcff'; ctx.lineWidth = 1.5;
    for (const k of [1, .6]) { ctx.beginPath(); ctx.ellipse(r.x, box.base + box.size * .05, wide * k, wide * k * .08, 0, 0, Math.PI * 2); ctx.stroke(); }
  }
  ctx.globalAlpha = 1; beads.forEach(bead);
}
new IntersectionObserver(([e]) => {
  visible = e.isIntersecting;
  if (!visible) { finish(); if (count) { shown = count.to; write(tokens(shown)); count = null; } }
  else if (!frame) { last = performance.now(); frame = requestAnimationFrame(draw); }
}).observe($('.tank'));

let pointer = null;
const spot = (e) => { const at = canvas.getBoundingClientRect(); return { x: e.clientX - at.x, y: e.clientY - at.y }; };
$('.tank').addEventListener('pointermove', (e) => {
  if (e.pointerType !== 'mouse' || still.matches || phase) return;
  const { x, y } = spot(e);
  if (pointer && inside(x) && y > box.top - 40 && y < box.base + 40) disturb(x, (y >= pointer.y ? 1 : -1) * Math.min(40, Math.hypot(x - pointer.x, y - pointer.y)) * .035, 2);
  pointer = { x, y };
});
$('.tank').addEventListener('click', (e) => {
  const { x, y } = spot(e);
  if (e.target.closest('.card') || phase || !info || !inside(x)) return;
  if (y < surface(x) - 10) drip(x, y, 7); else splash(x, 4, 4);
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
