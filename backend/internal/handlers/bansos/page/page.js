'use strict';
const $ = (s) => document.querySelector(s);
const el = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };
const path = location.pathname.replace(/\/+$/, '');
const still = matchMedia('(prefers-reduced-motion: reduce)');
const POLL = 15000, SLOW = 60000, IDLE = 300000;
const TAU = Math.PI * 2, rand = (from, to) => from + Math.random() * (to - from);

let info = null, live = null, stats = null, statsAt = 0, tab = 0;
let clockSkew = 0, liveAt = 0, lastTouch = Date.now(), timer = 0, failed = false;

const num = (n, digits = 0) => n.toLocaleString('id-ID', { maximumFractionDigits: digits });
// Rounds down, so the page never promises more tokens than there are. The unit
// can follow another number, which keeps the width steady while counting.
function tokens(n, like = n) {
  for (const [size, unit] of [[1e12, 'T'], [1e9, 'B'], [1e6, 'M'], [1e3, 'rb']]) {
    if (like >= size) { const d = like / size < 100 ? 1 : 0; return (Math.floor(n / size * 10 ** d) / 10 ** d).toLocaleString('id-ID', { minimumFractionDigits: n === like ? 0 : d }) + unit; }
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
  const row = target.matches('.row'), label = row ? target.querySelector('.tip') : target, before = label.dataset.t || (label.dataset.t = label.textContent);
  const ok = await put(value);
  label.textContent = ok ? 'Tersalin' : 'Gagal'; target.classList.toggle('ok', ok);
  text('#say', ok ? 'Tersalin: ' + value.slice(0, 80) : 'Gagal menyalin');
  if (ok) { const box = label.getBoundingClientRect(); splash(box.x + box.width / 2, 5, 8); }
  clearTimeout(label._t); label._t = setTimeout(() => { label.textContent = before; target.classList.remove('ok'); }, 1500);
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
const STATES = { good: 'Lancar', shaky: 'Kadang gagal', bad: 'Sering gagal' };
function showModels() {
  const q = $('.search').value.trim().toLowerCase(), list = info.models.filter((m) => m.id.toLowerCase().includes(q));
  const facts = new Map((stats?.models || []).map((m) => [m.id, m])), most = Math.max(1, ...[...facts.values()].map((m) => m.tokens));
  const focused = document.activeElement?.dataset?.id;
  $('.models').replaceChildren(...list.map((m) => {
    const f = facts.get(m.id), state = f?.state || '';
    const bar = el('i');
    const row = el('button', { className: 'row', onclick: () => copy(row, m.id) },
      el('span', {}, el('code', { textContent: m.id }), el('small', { className: 'tip', textContent: m.context ? `${tokens(m.context).replace('rb', 'K')} konteks` : 'Salin ID' })),
      el('span', { className: 'state ' + state, textContent: STATES[state] || 'Belum ada data' }),
      el('span', { className: 'fast', textContent: f?.speed ? `${num(f.speed)} token/dtk` : '' }),
      el('span', { className: 'use' }, bar, el('b', { textContent: f?.tokens ? tokens(f.tokens) : '0' })));
    bar.style.setProperty('--part', f ? f.tokens / most * 100 : 0);
    row.dataset.id = m.id;
    row.setAttribute('aria-label', `Salin ${m.id}. Kondisi: ${STATES[state] || 'belum ada data'}. Dipakai ${f?.tokens ? tokens(f.tokens) : 0} token dalam 24 jam.`);
    return el('li', {}, row);
  }));
  if (!list.length) $('.models').append(el('li', { className: 'none', textContent: q ? 'Model itu nggak ada di bansos ini.' : 'Belum ada model yang bisa dipakai.' }));
  if (focused) [...document.querySelectorAll('.row')].find((r) => r.dataset.id === focused)?.focus({ preventScroll: true });
}
function showInfo() {
  const open = info.status === 'active';
  document.title = info.title;
  text('#title', info.title);
  text('#message', open ? info.message || 'Token gratis buat siapa aja yang punya link ini.' : ENDINGS[info.status]);
  document.body.classList.remove('loading'); document.body.classList.toggle('closed', !open);
  if (open) {
    info.models ||= [];
    text('#key', cover()); text('#base', info.baseUrl + '/v1');
    // Pencarian dan salin semua cuma berguna kalau modelnya banyak.
    $('.search').hidden = info.models.length < 7; $('#all').hidden = info.models.length < 2;
    showModels(); showSample();
  }
}

/* Statistik 24 jam: garisnya permukaan air, tiap titik tepat di nilainya */
const chart = $('#chart'), SVG = { fill: $('.fill'), edge: $('.edge'), mark: $('.mark'), dot: $('.dot') };
let at = -1, grown = 0;
const two = (n) => String(n | 0).padStart(2, '0');
const hourName = (i) => two(new Date(Date.parse(stats.hourAt) - (23 - i) * 36e5).getHours()) + '.00';
function showStats() {
  const s = stats, unit = (target, value, small) => $(target).replaceChildren(value, el('small', { textContent: small }));
  $('#day').hidden = $('#sums').hidden = false;
  $('#firstbox').hidden = !s.firstMs; if (s.firstMs) unit('#first', num(s.firstMs / 1000, 1), 'detik');
  $('#speedbox').hidden = !s.speed; if (s.speed) unit('#speed', num(s.speed), 'token/detik');
  $('#peoplebox').hidden = !s.people; if (s.people) unit('#people', '±' + num(s.people), 'orang');
  $('.figs').hidden = !s.firstMs && !s.speed && !s.people;
  text('#in', tokens(s.input)); text('#out', tokens(s.output)); text('#cache', tokens(s.cache));
  $('#okbox').hidden = s.success == null; text('#ok', num(s.success ?? 0) + '%');
  text('#oknote', `Sukses, ${num(s.successOf ?? 0)} request terakhir`);
  $('.hours').replaceChildren(...[0, 6, 12, 18, 23].map((i) => el('span', { textContent: i === 23 ? 'sekarang' : hourName(i) })));
  showModels(); drawChart(); readHour(at);
}
function points() {
  const w = chart.clientWidth, h = chart.clientHeight, most = Math.max(1, ...stats.hours);
  return stats.hours.map((v, i) => [i / 23 * w, h - 3 - v / most * (h - 16) * grown]);
}
function drawChart() {
  if (!stats || !chart.clientWidth) return;
  const p = points(), w = chart.clientWidth, h = chart.clientHeight;
  // Kurva monoton: nggak pernah melewati nilai di antara dua titik.
  const slope = p.map(([x, y], i) => {
    if (!i || i === p.length - 1) return 0;
    const a = (y - p[i - 1][1]) / (x - p[i - 1][0]), b = (p[i + 1][1] - y) / (p[i + 1][0] - x);
    return a * b <= 0 ? 0 : 2 * a * b / (a + b);
  });
  let d = `M${p[0]}`;
  for (let i = 1; i < p.length; i++) {
    const [x0, y0] = p[i - 1], [x1, y1] = p[i], k = (x1 - x0) / 3;
    d += `C${x0 + k},${y0 + slope[i - 1] * k} ${x1 - k},${y1 - slope[i] * k} ${x1},${y1}`;
  }
  chart.firstElementChild.setAttribute('viewBox', `0 0 ${w} ${h}`);
  SVG.edge.setAttribute('d', d); SVG.fill.setAttribute('d', `${d}L${w},${h}L0,${h}Z`);
  const [x, y] = p[at < 0 ? 23 : at];
  for (const [name, v] of [['x1', x], ['x2', x], ['y1', y], ['y2', h]]) SVG.mark.setAttribute(name, v);
  SVG.dot.style.transform = `translate(${x}px,${y}px)`;
}
function readHour(i) {
  at = i;
  const { hours, requests } = stats, most = Math.max(...hours), peak = hours.indexOf(most), now = i < 0 ? 23 : i;
  const range = now === 23 ? `${hourName(23)} sampai sekarang` : `${hourName(now)} sampai ${hourName(now + 1)}`;
  if (i >= 0) $('#read').replaceChildren(`${range}: `, el('b', { textContent: num(hours[i]) }), ' request');
  else if (!requests) text('#read', 'Masih tenang, belum ada request.');
  else $('#read').replaceChildren(el('b', { textContent: num(requests) }), ` request, paling rame jam ${hourName(peak)}`);
  chart.setAttribute('aria-valuenow', now); chart.setAttribute('aria-valuetext', `${range}: ${num(hours[now])} request`);
  drawChart();
}
const hourAt = (e) => { const b = chart.getBoundingClientRect(); return Math.max(0, Math.min(23, Math.round((e.clientX - b.x) / b.width * 23))); };
for (const kind of ['pointermove', 'pointerdown']) chart.addEventListener(kind, (e) => stats && readHour(hourAt(e)));
chart.addEventListener('pointerleave', (e) => { if (stats && e.pointerType === 'mouse' && document.activeElement !== chart) readHour(-1); });
chart.addEventListener('blur', () => stats && readHour(-1));
chart.addEventListener('keydown', (e) => {
  const from = at < 0 ? 23 : at, to = { ArrowLeft: from - 1, ArrowDown: from - 1, ArrowRight: from + 1, ArrowUp: from + 1, Home: 0, End: 23 }[e.key];
  if (to === undefined || !stats) return;
  e.preventDefault(); readHour(Math.max(0, Math.min(23, to)));
});
async function loadStats() {
  if (info?.status !== 'active' || Date.now() - statsAt < SLOW - 2000) return;
  statsAt = Date.now();
  try {
    const next = await get('/stats');
    if (!next.hours) return;
    stats = next; $('#nostats').hidden = true; showStats();
  } catch { statsAt -= SLOW - POLL; $('#nostats').hidden = false; }
}
new ResizeObserver(drawChart).observe(chart);

const phone = matchMedia('(max-width: 640px)');
phone.addEventListener('change', dress);
addEventListener('resize', markTab);
document.fonts?.ready.then(markTab);

/* Tiap bagian muncul waktu masuk layar */
const smooth = window.gsap && !still.matches;
const grow = () => { if (grown) return; if (!smooth) { grown = 1; drawChart(); } else gsap.to({ v: .001 }, { v: 1, duration: 1.5, ease: 'elastic.out(1,.55)', onUpdate() { grown = this.targets()[0].v; drawChart(); } }); };
const arrive = new IntersectionObserver((all) => all.forEach(({ target, isIntersecting }) => {
  if (!isIntersecting) return;
  arrive.unobserve(target);
  if (target.id === 'day') grow();
  if (smooth) gsap.to(target, { opacity: 1, y: 0, duration: .9, ease: 'power3.out', clearProps: 'all' });
}), { rootMargin: '0px 0px -12% 0px' });
for (const s of document.querySelectorAll('.reveal')) { if (smooth) gsap.set(s, { opacity: 0, y: 44 }); arrive.observe(s); }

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
  roll(open && info.budget ? left : live.used);
  text('#line', open ? (info.budget ? live.used ? `token tersisa dari ${tokens(info.budget)}` : 'token, belum ada yang kepakai' : 'token udah terpakai, budgetnya tanpa batas') : 'token udah terpakai');
  $('#reqbox').hidden = open && !live.requests; text('#requests', num(live.requests));
  const minutes = info.budget && live.perMinute ? left / live.perMinute : 0;
  $('#etabox').hidden = !open || !minutes || minutes > 60 * 24 * 60;
  text('#eta', minutes < 60 ? `${Math.max(1, Math.round(minutes))} menit lagi` : minutes < 2880 ? `${num(minutes / 60, 1)} jam lagi` : `${num(minutes / 1440)} hari lagi`);
  if (!open) $('#okbox').hidden = true;
  showFeed(fresh);
  if (!phase) for (let i = 0; i < Math.min(fresh, 3); i++) setTimeout(() => drip(box.x + box.w * rand(.12, .88), -20, rand(4, 6)), i * 320);
}
function ago(s) { return s < 5 ? 'barusan' : s < 60 ? `${s} dtk lalu` : s < 3600 ? `${s / 60 | 0} mnt lalu` : `${s / 3600 | 0} jam lalu`; }
function showFeed(fresh) {
  $('.feed ul').replaceChildren(...(live.recent.length ? live.recent.map((r, i) => {
    const li = el('li', {}, el('code', { textContent: r.m }), el('b', { textContent: tokens(r.t) + ' token' }), el('span', { className: 'ago' }));
    return li;
  }) : [el('li', { className: 'none' }, 'Belum ada request. Yang masuk bakal muncul di sini.')]));
  if (smooth && fresh) gsap.from([...document.querySelectorAll('.feed li')].slice(0, fresh), { opacity: 0, y: -18, duration: .6, stagger: .07, ease: 'power3.out', clearProps: 'all' });
  showAges();
}
function showAges() {
  const passed = (Date.now() - liveAt) / 1000 | 0;
  document.querySelectorAll('.ago').forEach((e, i) => { e.textContent = ago(live.recent[i].s + passed); });
}
function showClock() {
  $('#timebox').hidden = info.status !== 'active' && info.status !== 'paused';
  if (!info.expiresAt) { text('#timenote', 'Masa aktif'); text('#time', 'Sampai habis'); return; }
  const s = Math.max(0, (Date.parse(info.expiresAt) - Date.now() - clockSkew) / 1000 | 0), days = s / 86400 | 0;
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
    failed = false; loadStats();
  } catch (err) {
    if (err.message === 'missing') return missing();
    failed = true;
    if (!info) { finish(); document.body.className = 'closed gone'; text('#line', 'Belum bisa ambil data bansosnya. Dicoba lagi otomatis.'); }
  }
  $('#stale').hidden = !failed || !info;
  if (document.hidden) return;
  const slow = failed || !info || ['expired', 'exhausted'].includes(info.status) || Date.now() - lastTouch > IDLE;
  clearTimeout(timer); timer = setTimeout(refresh, slow && info ? SLOW : POLL);
}
function missing() {
  finish();
  info = stats = null; pct = 0; count = null; document.body.className = 'closed gone';
  text('#title', 'Bansos nggak ketemu'); text('#message', ''); write(''); for (const e of document.querySelectorAll('.facts div')) e.hidden = true;
  text('#line', 'Link ini salah ketik atau bansosnya udah dihapus. Coba minta link barunya ke yang ngasih.');
}

/* Angka adalah tangkinya: air digambar di dalam bentuk angka */
const CELL = 6, TRACK = -.05, FACE = "'Plus Jakarta Sans',system-ui,sans-serif";
const canvas = $('canvas'), ctx = canvas.getContext('2d'), numeral = $('#left');
const WAVES = [[.55, .03, 2.2, .0011, '#6aa6ff', '#2458c8'], [1, .02, 3.4, -.0016, '#b4d7ff', '#2a66ea']];
const MOST = phone.matches ? 46 : 90; // butiran air sekaligus
let pct = 0, lv = 0, lvSpeed = 0, life = 1, label = '';
let high = [], speed = [], beads = [], rings = [], crown = null, count = null, shown = 0;
let phase = '', phaseAt = 0, clock = 0, last = 0, frame = 0, visible = true, sized = '', drawn = '';
let box = { x: 0, w: 0, top: 0, base: 0, size: 0, mid: 0 };

// Refresh selalu mulai dari atas dengan pembukanya.
history.scrollRestoration = 'manual';
if (!still.matches) { phase = 'hang'; document.body.classList.add('intro'); }
function finish(gentle) {
  if (!phase) return;
  phase = ''; beads = beads.filter((b) => !b.main);
  document.body.classList.remove('intro');
  if (gentle) return;
  if (smooth) gsap.killTweensOf('.from'), gsap.set('.from', { clearProps: 'all' });
  if (!info) return;
  lv = pct; lvSpeed = 0; high.fill(0); speed.fill(0); crown = null;
  settle();
}
function settle() { if (count) { count.tween?.kill(); shown = count.to; count = null; write(tokens(shown)); } }
function write(v) { if (v !== label) numeral.textContent = label = v; }
function roll(to) {
  if (!smooth || (!phase && !shown) || !visible) { count?.tween?.kill(); count = null; shown = to; write(tokens(to)); return; }
  if (to === (count ? count.to : shown)) return;
  count?.tween?.kill();
  count = { to, v: shown };
  if (phase !== 'hang' && phase !== 'fall') countUp(phase ? 1.5 : .9);
}
function countUp(seconds) {
  const c = count;
  c.tween = gsap.to(c, { v: c.to, duration: seconds, ease: 'power3.out', onUpdate: () => write(tokens(shown = c.v, c.to)), onComplete: settle });
}

function glyphs(word, size) {
  ctx.font = `700 ${size}px ${FACE}`;
  let x = 0; const out = [...word].map((c) => { const from = x; x += ctx.measureText(c).width + TRACK * size; return [c, from]; });
  return [out, Math.max(0, x - TRACK * size)];
}
// Ukuran mengikuti nilai akhirnya, jadi nggak berubah selama menghitung.
function measure(hero) {
  const place = numeral.getBoundingClientRect(), goal = tokens(count ? count.to : shown) || '0';
  const wide = Math.max(glyphs(goal, 100)[1], glyphs(label || '0', 100)[1], 150);
  const size = Math.min(place.height / .76, place.width / wide * 100), mid = canvas.clientWidth / 2, w = glyphs(label || goal, size)[1];
  const base = place.bottom - hero.top - (place.height - size * .76) / 2;
  box = { x: mid - w / 2, w, top: base - size * .72, base, size, mid };
}
const inside = (x) => x > box.x && x < box.x + box.w;
const floor = () => box.base + box.size * .045;
const surface = (x) => box.base - (box.base - box.top) * (pct ? Math.max(lv, 4) : lv) / 100 * 1.07 + (high[Math.round(x / CELL)] || 0);
// Dorongan yang jumlahnya nol, jadi riak nggak menambah isi air.
function disturb(x, force, wide = 3) {
  const c = Math.round(x / CELL);
  for (let i = -wide * 3; i <= wide * 3; i++) if (c + i >= 0 && c + i < speed.length) { const u = i * i / (wide * wide); speed[c + i] += force * (1 - 2 * u) * Math.exp(-u); }
}
function throwBead(b) { if (!still.matches && visible && beads.length < MOST) beads.push({ vx: 0, vy: 0, ...b }); }
function drip(x, y, r) { throwBead({ x, y, r, drop: true }); }
function splash(where, force, drops = 5) {
  if (still.matches || !visible || !pct) return;
  const x = Math.min(box.x + box.w * .9, Math.max(box.x + box.w * .1, where)), y = surface(x);
  disturb(x, force);
  for (let i = 0; i < drops; i++) throwBead({ x, y: y - 4, vx: rand(-.5, .5) * force * 60, vy: -force * rand(34, 84), r: rand(1.2, 4) });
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
  // Butiran baru lahir di tengah putaran ini, jadi daftarnya dikosongkan dulu.
  const falling = beads; beads = [];
  const stays = falling.filter((b) => {
    if (b.main && phase === 'hang') return true;
    b.vy += (b.main ? 4200 : 1700) * dt; b.x += b.vx * dt; b.y += b.vy * dt;
    if (b.main) { if (b.y < floor()) return true; land(b.x); return false; }
    if (b.vy < 0) return true;
    if (inside(b.x) && lv > 3 && b.y >= surface(b.x) && b.y < box.base) {
      disturb(b.x, b.r * (b.drop ? .6 : .16), b.drop ? 2 : 1);
      if (b.drop) splash(b.x, 3.4, 6);
      return false;
    }
    if (b.y < floor() + (b.deep || 0)) return true;
    if (rings.length < 26) rings.push({ x: b.x, y: b.y, at: clock, size: b.r * 9, ms: 700 });
    return false;
  });
  beads.push(...stays);
  rings = rings.filter((r) => clock - r.at < r.ms);
}
// Lembaran air naik jadi mahkota, ujungnya pecah jadi butiran.
function land(x) {
  phase = 'rise'; phaseAt = clock; lv = 0; lvSpeed = 0;
  const { size } = box, tips = 11, turn = rand(0, TAU), y = floor();
  crown = { x, y, at: clock, tips, turn, tall: Array.from({ length: tips }, () => rand(.72, 1.25)) };
  for (let i = 0; i < 3; i++) rings.push({ x, y, at: clock + i * 130, size: size * (2.1 - i * .45), ms: 1500 });
  for (let i = 0; i < MOST * .6; i++) {
    const a = rand(0, TAU), up = rand(.45, 1.2) * Math.sqrt(size) * 37, r = Math.random() ** 2.4 * size * .026 + 1.3;
    throwBead({ x: x + Math.cos(a) * size * .1, y: y - 4, vx: Math.cos(a) * rand(.5, 1.5) * size * 1.15, vy: -up, r, deep: Math.sin(a) * size * .09 });
  }
  throwBead({ x, y, vy: -Math.sqrt(size) * 52, r: size * .034 }); // semburan tengah
  disturb(x, size * .05, 7);
  if (count) countUp(1.5);
  if (smooth) {
    document.body.classList.remove('intro');
    gsap.fromTo('header.from', { opacity: 0, y: 40 }, { opacity: 1, y: 0, delay: .25, duration: 1, ease: 'power3.out', clearProps: 'all' });
    gsap.fromTo('.under .from', { opacity: 0, y: -34 }, { opacity: 1, y: 0, delay: .35, duration: 1, stagger: .1, ease: 'power3.out', clearProps: 'all' });
  }
}
function open() {
  if (phase === 'hang') {
    let main = beads.find((b) => b.main);
    if (!main) { phaseAt = clock; beads.push(main = { vx: 0, vy: 0, r: 0, main: true }); }
    const age = clock - phaseAt, ready = Math.min(1, age / 450), full = Math.max(10, box.size * .05);
    main.x = box.mid; main.y = Math.max(48, box.top - box.size * .2);
    main.r = full * (1 - (1 - ready) ** 3) * (1 + Math.sin(age / 260) * .07);
    if (info && age > 620) phase = 'fall';
  } else if (phase === 'rise' && clock - phaseAt > 1450) finish(true);
}
function bead({ x, y, vy, r, main }) {
  const s = Math.min(1.5, Math.abs(vy) / 1100) + (main ? .5 : 0), top = vy < 0 ? 1 : -1, tip = y + top * r * (1 + s * 1.3);
  ctx.beginPath(); ctx.moveTo(x, tip);
  ctx.bezierCurveTo(x + r * .5, y + top * r * .8, x + r, y + top * r * .5, x + r, y);
  ctx.arc(x, y, r, 0, Math.PI, top > 0);
  ctx.bezierCurveTo(x - r, y + top * r * .5, x - r * .5, y + top * r * .8, x, tip);
  if (r > 3) { const g = ctx.createLinearGradient(x, y - r * 2, x, y + r); g.addColorStop(0, '#e2eeff'); g.addColorStop(1, '#3a82f2'); ctx.fillStyle = g; } else ctx.fillStyle = '#a9ceff';
  ctx.fill();
  if (r > 7) { ctx.fillStyle = 'rgba(255,255,255,.75)'; ctx.beginPath(); ctx.ellipse(x - r * .36, y - r * .1, r * .13, r * .3, .4, 0, TAU); ctx.fill(); }
}
function drawCrown() {
  const t = (clock - crown.at) / 620;
  if (t >= 1) { crown = null; return; }
  const { x, y, tips, turn, tall } = crown, { size } = box, wide = size * (.1 + .36 * (1 - (1 - t) ** 2)), rise = size * .4 * 4 * t * (1 - t) ** 1.15, flat = .2, N = 66;
  const rim = (i) => {
    const a = i / N * TAU, k = ((a + turn) / TAU * tips) % tips, near = Math.abs(k - Math.round(k)), tip = tall[Math.round(k) % tips];
    return [x + Math.cos(a) * wide * 1.16, y + Math.sin(a) * wide * flat - rise * (.52 + .48 * tip * (1 - near * 2) ** 2)];
  };
  const foot = (i) => { const a = i / N * TAU; return [x + Math.cos(a) * wide * .82, y + Math.sin(a) * wide * .82 * flat]; };
  const g = ctx.createLinearGradient(0, y - rise, 0, y + wide * flat);
  g.addColorStop(0, '#dcebff'); g.addColorStop(.45, '#6fa8ff'); g.addColorStop(1, '#2a66ea');
  ctx.fillStyle = g; ctx.strokeStyle = '#e8f2ff'; ctx.lineWidth = Math.max(1, size * .005);
  // Sisi belakang dulu, lalu sisi depan.
  for (const [from, to, alpha] of [[N / 2, N, .38], [0, N / 2, .72]]) {
    ctx.globalAlpha = alpha * (1 - t ** 3); ctx.beginPath();
    for (let i = from; i <= to; i++) ctx.lineTo(...rim(i));
    for (let i = to; i >= from; i--) ctx.lineTo(...foot(i));
    ctx.fill(); ctx.beginPath();
    for (let i = from; i <= to; i++) ctx.lineTo(...rim(i));
    ctx.stroke();
  }
  ctx.globalAlpha = 1;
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
  ctx.globalCompositeOperation = 'destination-over'; ctx.fillStyle = '#2b3f74';
  for (const [c, x] of glyphs(label, box.size)[0]) ctx.fillText(c, box.x + x, box.base);
  ctx.globalCompositeOperation = 'source-over';
}
// Pantulan di lantai air, dipotong tipis-tipis biar bisa bergoyang.
// Angkanya disalin sekali per frame; kanvas yang membaca dirinya sendiri itu lambat.
const glass = document.createElement('canvas'), copyCtx = glass.getContext('2d');
function mirror(d) {
  const { size, base } = box, cut = Math.max(1.5, size * .005), x = box.x - size * .1, w = box.w + size * .2, tall = size * .22;
  const top = base - tall * 1.5 - cut, W = Math.ceil(w * d), H = Math.ceil((base - top) * d);
  if (glass.width !== W || glass.height !== H) { glass.width = W; glass.height = H; } else copyCtx.clearRect(0, 0, W, H);
  copyCtx.drawImage(canvas, -x * d, -top * d);
  for (let y = 0; y < tall; y += cut) {
    const sway = Math.sin(y / size * 60 - clock * .0024) * size * .005 * (1 + y / tall * 2);
    ctx.globalAlpha = .34 * (1 - y / tall) ** 1.6;
    ctx.drawImage(glass, 0, (base - y * 1.5 - cut - top) * d, W, cut * d, x + sway, base + size * .03 + y, w, cut);
  }
  ctx.globalAlpha = 1;
}
function draw(t) {
  frame = visible ? requestAnimationFrame(draw) : 0;
  const hero = canvas.getBoundingClientRect(), w = canvas.clientWidth, h = canvas.clientHeight, d = Math.min(devicePixelRatio, 2);
  const calm = !phase && !count && !crown && !beads.length && !rings.length && lv === pct && !speed.some((v) => Math.abs(v) > .02);
  if (calm && t - last < 32) return;
  const passed = Math.min(64, t - last); last = t;
  measure(hero);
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
  ctx.setTransform(d, 0, 0, d, 0, 0); ctx.clearRect(0, 0, w, h);
  if (label && phase !== 'hang' && phase !== 'fall') {
    const from = Math.floor(box.x / CELL - 1) * CELL, to = box.x + box.w + CELL * 2, { size } = box;
    // Angkanya ikut muncul dari titik jatuh.
    const born = phase === 'rise' ? Math.min(1, (clock - phaseAt) / 420) : 1;
    if (pct || lv > .05) for (const [alpha, amp, k, pace, light, deep] of WAVES) {
      const g = ctx.createLinearGradient(0, surface(0) - high[0], 0, box.base + size * .1);
      g.addColorStop(0, light); g.addColorStop(.28, '#4d8dfb'); g.addColorStop(1, deep);
      ctx.globalAlpha = alpha; ctx.fillStyle = g; ctx.beginPath(); ctx.moveTo(from, h);
      for (let x = from; x <= to; x += CELL) ctx.lineTo(x, surface(x) - (alpha < 1 ? size * .035 : 0) + Math.sin(x / size * k + clock * pace) * size * amp * life);
      ctx.lineTo(to, h); ctx.fill();
    }
    ctx.globalAlpha = 1;
    shape(d);
    if (born < 1) {
      const g = ctx.createRadialGradient(box.mid, box.base, 0, box.mid, box.base, Math.max(1, box.w * .9 * born));
      g.addColorStop(.6, '#000'); g.addColorStop(1, 'transparent');
      ctx.globalCompositeOperation = 'destination-in'; ctx.fillStyle = g; ctx.fillRect(0, 0, w, h); ctx.globalCompositeOperation = 'source-over';
    }
    mirror(d);
  }
  ctx.strokeStyle = '#8cbcff';
  for (const r of rings) {
    const p = (clock - r.at) / r.ms; if (p < 0) continue;
    const wide = r.size * (1 - (1 - p) ** 3);
    ctx.globalAlpha = (1 - p) ** 1.5 * .65; ctx.lineWidth = 1 + (1 - p) * .8;
    ctx.beginPath(); ctx.ellipse(r.x, r.y, wide, wide * .13, 0, 0, TAU); ctx.stroke();
  }
  ctx.globalAlpha = 1;
  if (crown) drawCrown();
  beads.forEach(bead);
}
new IntersectionObserver(([e]) => {
  visible = e.isIntersecting;
  if (!visible) { finish(); settle(); }
  else if (!frame) { last = performance.now(); frame = requestAnimationFrame(draw); }
}).observe($('.hero'));

let pointer = null;
const spot = (e) => { const b = canvas.getBoundingClientRect(); return { x: e.clientX - b.x, y: e.clientY - b.y }; };
$('.hero').addEventListener('pointermove', (e) => {
  if (e.pointerType !== 'mouse' || still.matches || phase) return;
  const { x, y } = spot(e);
  if (pointer && inside(x) && y > box.top - 40 && y < box.base + 40) disturb(x, (y >= pointer.y ? 1 : -1) * Math.min(40, Math.hypot(x - pointer.x, y - pointer.y)) * .035, 2);
  pointer = { x, y };
});
$('.hero').addEventListener('click', (e) => {
  const { x, y } = spot(e);
  if (e.target.closest('button,a') || phase || !info || !inside(x) || y > box.base) return;
  if (y < surface(x) - 10) drip(x, y, 7); else splash(x, 4, 6);
});

$('.search').oninput = showModels;
$('#copykey').onclick = $('#copykey2').onclick = (e) => copy(e.currentTarget, info.key);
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
