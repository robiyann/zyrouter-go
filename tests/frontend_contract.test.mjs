import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const app = await readFile(new URL('../frontend/app.js', import.meta.url), 'utf8');
const html = await readFile(new URL('../frontend/index.html', import.meta.url), 'utf8');
const styles = await readFile(new URL('../frontend/styles.css', import.meta.url), 'utf8');

const declaredViews = new Set([...html.matchAll(/data-view="([^"]+)"/g)].map((match) => match[1]));
for (const view of declaredViews) {
  const key = view.includes('-') ? `'${view}'` : view;
  assert.match(app, new RegExp(`${key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*:`), `missing view registry entry: ${view}`);
}

for (const endpoint of [
  '/api/providers', '/api/combos', '/api/keys', '/api/settings',
  '/api/proxy-pools', '/api/model-aliases', '/api/admin/model-policy/preview', '/api/admin/security/summary', '/admin/health/reset', '/usage/stream', '/translator/console-logs', '/translator/console-logs/stream',
  '/api/admin/account-types', '/api/topology/map',
  '/models', '/chat/completions'
]) {
  assert.match(app, new RegExp(endpoint.replace('/', '\/')), `missing frontend endpoint: ${endpoint}`);
}

assert.doesNotMatch(app, /Full Unredacted Payload Archive|\/api\/audit-logs\/files/, 'unredacted payload archive must remain disabled and removed');
assert.doesNotMatch(app, /appearance-background-file|glass-surface-opacity/, 'obsolete wallpaper and custom glass surface controls must remain removed');

assert.match(app, /Authorization: `Bearer \$\{apiKey\}`/);
assert.match(app, /async function copyText\(value\)/, 'clipboard compatibility helper is required');
assert.match(app, /document\.execCommand\('copy'\)/, 'clipboard HTTP fallback is required');
assert.match(app, /create-only secret/, 'API key list must mark legacy hash-only secrets as create-only');
assert.match(app, /function showOneTimeKeyModal\(key\)/, 'new keys must use a one-time secret flow');
assert.match(app, /function showRevealKeyModal\(item, secret\)/, 'authenticated key reveal must use a dedicated auto-clearing modal');
assert.match(app, /\/api\/keys\/\$\{encodeURIComponent\(id\)\}\/reveal`, \{ method: 'POST' \}/, 'key reveal/copy must use authenticated POST reveal endpoint');
assert.match(app, /\/api\/keys\/\$\{encodeURIComponent\(id\)\}\/rotate`, \{ method: 'POST' \}/, 'key rotation must use authenticated POST rotate endpoint');
assert.match(app, /btn-fetch-alias-models/, 'admin model alias form must keep the provider fetch helper');
assert.match(app, /alias-only/i, 'frontend contract must document alias-only model access');
assert.doesNotMatch(app, /Edit Prefix/, 'provider prefix must not be exposed as a client-facing management action');
assert.match(app, /data-key-scope/, 'API key governance must expose scope filters');
assert.match(app, /data-key-page/, 'API key table must expose pagination controls');
assert.match(app, /data-key-account-type/, 'API key table must expose account type filter');
assert.match(app, /data-key-created-from/, 'API key table must expose generated-from filter');
assert.match(app, /data-key-created-to/, 'API key table must expose generated-to filter');
assert.match(app, /accountTypeId/, 'API key request must send account type filter');
assert.match(app, /createdFrom/, 'API key request must send generated-from filter');
assert.match(app, /createdTo/, 'API key request must send generated-to filter');
assert.match(app, /Public Model Alias/, 'combo management must expose a public alias field');
assert.match(app, /published aliases or valid provider\/model targets/, 'combo builder must restrict steps to published aliases or admin-internal targets');
assert.match(app, /Internal Upstream Inventory/i, 'provider management must distinguish private inventory');
assert.match(app, /Public: alias-only/i, 'provider catalog must communicate alias-only public exposure');
assert.match(app, /btn-preview-key-policy/, 'API key policy builder must expose authorization preview');
assert.match(app, /const values = Object\.fromEntries\(new FormData\(form\)\.entries\(\)\);[\s\S]*?submitBtn\.disabled = true;/,
  'deployment form values must be captured before controls are disabled');
assert.match(app, /Public\/no-auth providers have no providerConnections row/,
  'policy builder must include active public providers without connection rows');
assert.match(html, /id="generic-content"/);
assert.match(html, /app\.js\?v=2\.\d+/, 'frontend asset version must be bumped after dashboard changes');
assert.match(html, /Issue Gateway API Key/, 'admin shortcut must describe gateway keys, not a client dashboard');
assert.doesNotMatch(html, /:3840/, 'dashboard must not show a stale hardcoded engine port');
assert.match(html, /data-view="account-types"/, 'sidebar must include Account Types navigation button');
assert.match(html, /data-view="topology"/, 'sidebar must include Topology Map navigation button');
assert.match(html, /topology-map\.js\?v=2\.\d+/, 'Topology Map Three.js module must be loaded');
assert.match(app, /renderTopologyMap/, 'frontend must include Topology Map view renderer');
assert.match(app, /renderAccountTypes/, 'frontend must include Account Types view renderer');
assert.match(app, /Tier-Based Model Governance Active/, 'API key form must document tier-based model governance');
assert.match(app, /manage-tier-models/, 'account types must support managing model permissions per tier');
assert.match(app, /name === 'account-types'[\s\S]*?openTierModal\(null\)/, 'Account Types header action must open the tier editor');
assert.match(app, /published aliases or valid provider\/model targets/, 'combo submission must validate public aliases and internal targets');
assert.match(app, /kind: 'composite'/, 'combo creation must use the unified composite alias endpoint');
assert.match(app, /members: finalModels/, 'composite alias must submit internal routing members with one public alias');
assert.match(app, /btn-fetch-combo-models/, 'combo editor must provide an admin-only upstream model fetch action');
{
  const source = (name) => app.match(new RegExp(`^function ${name}\\([\\s\\S]*?^}`, 'm'))[0];
  const { read, notice } = new Function(`${source('readCompletionChunk')}\n${source('completionNotice')}\nreturn { read: readCompletionChunk, notice: completionNotice };`)();
  assert.equal(read({ choices: [{ delta: { reasoning: 'a' } }] }).reasoning, 'a');
  assert.equal(read({ choices: [{ delta: { reasoning_content: 'b' } }] }).reasoning, 'b');
  assert.equal(read({ choices: [{ message: { content: 'c' }, finish_reason: 'stop' }] }).text, 'c');
  const parts = read({ choices: [{ delta: { content: [{ type: 'thinking', thinking: [{ type: 'text', text: 'd' }] }, { type: 'text', text: 'e' }] } }] });
  assert.deepEqual([parts.reasoning, parts.text], ['d', 'e']);
  assert.equal(read({ error: { message: 'boom' } }).error, 'boom');
  assert.equal(read({ choices: [] }).text, '');
  assert.match(notice({ text: '', reasoning: 'x', finishReason: 'length' }), /output limit while thinking/);
  assert.equal(notice({ text: 'ok', reasoning: 'x', finishReason: 'stop' }), '');
  assert.doesNotMatch(app, /stream: true, max_tokens/, 'Model Labs must not set its own output limit');
}
for (const path of ['providers/bulk-create', 'model-aliases/bulk-create', 'proxy-pools/bulk-delete', 'proxy-pools/bulk-test']) {
  assert.ok(app.includes(`'/api/${path}'`), `bulk actions must use one request: ${path}`);
}
assert.match(app, /connections\/actions`, \{ action, \.\.\.body \}/, 'account actions must use one request');
assert.match(app, /models\/bulk-delete`/, 'removing models must use one request');
assert.doesNotMatch(app, /request\('\/api\/settings'\)\.catch\(\(\) => \(\{\}\)\)/, 'settings that could not be read must never be saved back or shown as defaults');
assert.doesNotMatch(app, /<details class="routing-settings"/, 'routing and proxy settings must stay visible');
assert.match(app, /\/models\/context`/, 'the context size of a model must be editable');
// Typography: 12px is the smallest text, in every stylesheet and inline style.
const sheets = ['tokens', 'views-base', 'shell', 'overview', 'topology', 'views-polish', 'mobile'];
const cssText = (await Promise.all(sheets.map((name) => readFile(new URL(`../frontend/css/${name}.css`, import.meta.url), 'utf8')))).join('\n');
for (const source of [cssText, app]) {
  const tooSmall = [...source.matchAll(/\bfont(?:-size)?:\s*(?:\d{3}\s+)?(\d+(?:\.\d+)?)px/g)].filter((match) => Number(match[1]) < 12);
  assert.deepEqual(tooSmall.map((match) => match[0]), [], 'text must not be smaller than 12px');
}
assert.match(styles, /mobile\.css/, 'the phone layouts must be loaded');
assert.match(app, /copyText\(btn\.dataset\.copyText\)/, 'the copy button on the alias page must copy');
assert.match(app, /dataset\.label = names\[index\]/, 'table cells need their column name for the phone layout');
assert.match(app, /btn-add-combo-target/, 'combo editor must provide an explicit internal target action');
assert.match(app, /nodesPayload\.nodes/, 'combo provider picker must resolve friendly custom-node metadata');
assert.match(app, /data-test-model/, 'admin provider inventory must retain a dedicated upstream test action');
assert.match(app, /\/api\/providers\/\$\{encodeURIComponent\(provId\)\}\/test-model/, 'upstream model tests must use the admin provider test endpoint');
assert.match(app, /"id": "grok-cli"/, 'provider catalog must expose Grok CLI OAuth');
assert.match(app, /api\/oauth\/grok-cli\/device-code/, 'Grok CLI device-code login must be wired');
assert.match(app, /api\/oauth\/grok-cli\/poll/, 'Grok CLI device polling must be wired');
assert.match(app, /btn-start-cline-oauth/, 'Cline OAuth login must be wired');
assert.match(app, /data-quick-alias/, 'internal inventory must provide an explicit publish-alias action');
assert.match(app, /\['unpublished', 'Unpublished'/, 'internal provider inventory must show unpublished models before alias publication');

// Accounts: one page at a time, and never a list of every ID.
{
  const source = app.match(/const noAccounts = [\s\S]*?\nfunction selectionBody\(selection, state\) \{[\s\S]*?\n\}/)?.[0];
  assert.ok(source, 'account selection helpers must exist');
  const { accountSelected, selectionCount, selectionBody } = new Function(`${source}; return { accountSelected, selectionCount, selectionBody };`)();
  const all = { all: true, ids: new Set(['x']) };
  assert.equal(accountSelected(all, 'x'), false);
  assert.equal(accountSelected(all, 'y'), true);
  assert.equal(selectionCount(all, 100000), 99999);
  assert.deepEqual(selectionBody(all, { connQuery: ' a ', connStatus: 'all' }), { all: true, q: 'a', status: '', exclude: ['x'] });
  assert.deepEqual(selectionBody({ all: false, ids: new Set(['x']) }, { connQuery: 'a', connStatus: 'all' }), { ids: ['x'] });
}
assert.doesNotMatch(app, /providers\?summary=1['"`]/, 'no page may download every account');
// Custom providers are shown by name; their generated ID never reaches a label.
{
  const source = app.match(/const providerName = [\s\S]*?\nfunction withProviderNames\(text\) \{[\s\S]*?\n\}/)?.[0];
  assert.ok(source, 'provider labels must go through withProviderNames');
  const show = new Function('formatProviderBadge', `${source}; return withProviderNames;`)((id) => ({ label: id === 'openai-compatible-crl-56547' ? 'coral' : id }));
  assert.equal(show('openai-compatible-crl-56547/org/model'), 'coral/org/model');
  assert.equal(show('openai-compatible-crl-56547 #12'), 'coral-12');
  assert.equal(show('openai-compatible-crl-56547 account (Ab12)'), 'coral account (Ab12)');
  assert.equal(show('mistral/model'), 'mistral/model');
}
// System prompt uploads: decode text, refuse anything the API or a model cannot use.
{
  const source = app.match(/function decodePromptFile\(name, buffer\) \{[\s\S]*?\n\}/)?.[0];
  assert.ok(source, 'system prompt uploads must go through decodePromptFile');
  const cap = app.match(/const MAX_SYSTEM_PROMPT_BYTES = [^;]+;/)?.[0];
  assert.ok(cap, 'system prompt uploads must share one size cap');
  const decode = new Function(`${cap} ${source}; return decodePromptFile;`)();
  const utf8 = (text) => new TextEncoder().encode(text).buffer;
  assert.equal(decode('a.md', utf8('\uFEFF# Halo\r\nbaris 2 \u{1F600}\r\n')), '# Halo\nbaris 2 \u{1F600}');
  assert.equal(decode('A.TXT', new Uint8Array([0xff, 0xfe, 0x48, 0, 0x69, 0]).buffer), 'Hi', 'UTF-16 text from Notepad must load');
  assert.equal(decode('max.txt', utf8('a'.repeat(1048576))).length, 1048576);
  assert.throws(() => decode('big.txt', utf8('a'.repeat(1048577))), /1 MB/);
  assert.throws(() => decode('emoji.txt', utf8('\u{1F600}'.repeat(262145))), /1 MB/, 'the cap counts bytes, not characters');
  assert.throws(() => decode('a.pdf', utf8('x')), /\.md or \.txt/);
  assert.throws(() => decode('a.txt', new Uint8Array([0x89, 0x50, 0x4e, 0x47]).buffer), /readable text/);
  assert.throws(() => decode('a.txt', new Uint8Array([65, 0, 66]).buffer), /not a text file/);
  assert.throws(() => decode('a.md', utf8(' \n ')), /empty/);
}
assert.match(app, /data-filter-pool-status/, 'proxy pools must expose status filters');
assert.match(app, /pool-select-all/, 'proxy pools must expose select-all checkbox');
assert.match(app, /pool-row-checkbox/, 'proxy pools must expose row selection checkboxes');
assert.match(app, /btn-test-selected-pools/, 'proxy pools must expose bulk test selected action');
assert.match(app, /btn-delete-selected-pools/, 'proxy pools must expose bulk delete selected action');
assert.match(app, /providerFetchedModelsCache\.set/, 'provider fetch results must stay in the private admin inventory cache');
assert.match(app, /sourceCounts/, 'provider inventory UI must distinguish upstream, catalog, and custom model sources');
assert.match(app, /function formatWIBTimestamp/, 'dashboard timestamps must use explicit WIB formatting');
assert.match(app, /const\s+timeStr\s*=\s*formatWIBTimestamp\(topReq\.timestamp\);/, 'bindLogStream must format topReq timestamp without ReferenceError');
assert.match(app, /emptyRow\.remove\(\)/, 'bindLogStream must remove empty row when new live entries arrive');
assert.match(app, /ensureGlobalStream\(\)/, 'dashboard must start realtime SSE after authentication');
assert.doesNotMatch(app, /Successfully imported .* models from upstream/, 'provider fetch must not auto-create public/custom model records');
assert.doesNotMatch(html, /mesh-clients-col|data-client-id|cyber-mesh-container/, 'legacy 2D SVG cyber mesh must stay removed from index.html');
assert.doesNotMatch(app, /function drawMeshLines\(|function layoutMeshGraph\(|window\.zyLiquidScene/, 'retired 2D SVG mesh and liquid-scene dead code must stay removed from app.js');
assert.match(app, /providerPayload\.stats \|\| providerPayload\.providerStats/, 'overview must consume aggregate provider stats');
assert.match(app, /provider\.id === 'opencode' && provider\.authType === 'free'/, 'public OpenCode provider must remain visible without account rows');
assert.match(app, /window\.zyTopologyMap\?\.pulseOverviewRequest/, 'SSE ticks must pulse the 3D Overview globe in place');
assert.match(app, /window\.zyMultiverseTimeline\?\.pulseRequest/, 'SSE ticks must pulse the 3D Sacred Timeline in place');
assert.match(app, /setText\('#system-uptime-value'/, 'Overview system strip must populate gateway uptime');
assert.match(styles, /@media \(max-width: 640px\)/, 'workspace must have a mobile responsive media query');
assert.match(app, /data-setting="ponytailEnabled"/, 'settings must expose Ponytail toggle');
assert.match(app, /data-ponytail-level/, 'settings must expose Ponytail level selector');
assert.match(app, /ponytail-level-controls/, 'settings must render Ponytail level controls');
assert.doesNotMatch(html, /mac-window-chrome|liquid-scene\.js|Material\+Icons/, 'obsolete macOS window chrome, WebGL backdrop, and legacy Material Icons must stay removed');
assert.doesNotMatch(app, /glass-select\.bundle\.js/, '533KB React glass-select bundle must remain removed in favor of native Liquid Glass select');
assert.match(html, /ui\/nav-shell\.js/, 'HIG navigation shell module must be loaded');
assert.match(html, /ui\/telemetry-charts\.js/, 'interactive telemetry charts module must be loaded');
assert.match(html, /ui\/multiverse-timeline\.js/, 'Sacred Timeline braided multiverse module must be loaded');
assert.match(html, /id="overview-globe-canvas"/, 'Overview hero must mount the 3D dot-matrix globe canvas');
assert.match(html, /id="zy-subtabs"/, 'section surface must provide segmented sub-tabs');
assert.match(html, /id="zy-back-btn"/, 'push detail navigation must expose an explicit back button');
assert.match(html, /class="zy-mobile-tabbar"/, 'mobile viewport must expose a floating bottom tab bar');
{
  const source = await readFile(new URL('../frontend/ui/bansos.js', import.meta.url), 'utf8');
  const { parse, input, left } = new Function(`${source}; return { parse: parseTokenAmount, input: tokenAmountInput, left: formatTimeLeft };`)();
  assert.equal(parse('10B'), 1e10);
  assert.equal(parse('1.5m'), 1500000);
  assert.equal(parse('250,000'), 250000);
  assert.equal(parse(''), 0);
  for (const bad of ['abc', '-5', '1e9', '10 GB', '99999999T']) assert.ok(Number.isNaN(parse(bad)), `${bad} must be rejected`);
  for (const n of [0, 1, 999, 1234567, 1e10, 1550000000]) assert.equal(parse(input(n)), n, 'editing a bansos must not change its budget');
  assert.equal(left('2026-01-01T02:05:00Z', Date.parse('2026-01-01T00:00:00Z')), '2h 5m left');
  assert.equal(left('2026-01-01T00:00:00Z', Date.parse('2026-01-02T00:00:00Z')), 'Ended');
  assert.ok(html.indexOf('ui/bansos.js') < html.indexOf('app.js?v'), 'bansos helpers must load before app.js');
  const visitorsSource = await readFile(new URL('../frontend/ui/bansos-visitors.js', import.meta.url), 'utf8');
  const { pick, isIP } = new Function(`${visitorsSource}; return { pick: pickVisitors, isIP: looksLikeIP };`)();
  const data = {
    visitors: [{ ip: '1.1.1.1', requests: 5, tokens: 10, refused: 0, failed: 3, lastAt: '2027-01-01T10:00:00Z' }, { ip: '2.2.2.2', requests: 1, tokens: 90, refused: 4, lastAt: '2027-01-01T11:00:00Z' }],
    bans: [{ ip: '2.2.2.2', reason: 'Spam' }, { ip: '3.3.3.3' }]
  };
  const ips = (view) => pick(data, { q: '', filter: 'all', sort: 'requests', down: true, ...view }).rows.map((v) => v.ip).join();
  assert.equal(ips({}), '1.1.1.1,2.2.2.2,3.3.3.3', 'a banned address without visits must be listed');
  assert.equal(ips({ sort: 'tokens' }), '2.2.2.2,1.1.1.1,3.3.3.3');
  assert.equal(ips({ sort: 'lastAt', down: false }), '3.3.3.3,1.1.1.1,2.2.2.2');
  assert.equal(ips({ filter: 'banned' }), '2.2.2.2,3.3.3.3');
  assert.equal(ips({ filter: 'refused' }), '2.2.2.2');
  assert.equal(ips({ filter: 'failed' }), '1.1.1.1');
  assert.equal(ips({ q: 'spam' }), '2.2.2.2');
  assert.ok(isIP('203.0.113.7') && isIP('2001:db8::1') && !isIP('203.0') && !isIP('abc'));
  assert.match(html, /data-view="bansos"/, 'mobile navigation must reach the bansos view');
  assert.match(app, /expiresAt: obj\.expiresAt/, 'key edits must keep the expiry date');
}
console.log('frontend backend contract checks passed');
{
  const source = app.match(/function updateProvidersBadge\(payload\) \{[\s\S]*?\n\}/)[0];
  const badge = { hidden: true, textContent: '' };
  const update = new Function('document', 'KNOWN_PROVIDER_CATALOG', `${source}; return updateProvidersBadge;`)({ querySelector: () => badge }, []);
  update({ connections: [] });
  assert.equal(badge.hidden, true, 'a failed request must not show a count');
  update({ providerStats: { mistral: { total: 5 }, 'openai-compatible-a': { total: 1 } }, nodes: [{ id: 'openai-compatible-A' }, { id: 'openai-compatible-b' }] });
  assert.equal(badge.textContent, 3);
  assert.equal(badge.hidden, false);
  update(null);
  assert.equal(badge.textContent, 3, 'a later failure keeps the last known count');
}
{
  const source = app.match(/function recentErrorsMarkup[\s\S]*?\n\}\n/)[0];
  const markup = new Function('escapeHtml', `${source}; return recentErrorsMarkup;`)((v) => String(v).replace(/</g, '&lt;'));
  const html = markup([{ status: 402, text: '<b>credits', pattern: 'credits', count: 5, accounts: 3, recovered: 2, action: 'delete' }]);
  assert.match(html, /5x di 3 akun/);
  assert.match(html, /Auto-Delete Key/);
  assert.match(html, /ui-text-danger">2 dari 3 akun berhasil lagi/, 'warns that delete would remove working keys');
  assert.doesNotMatch(html, /<b>/, 'provider text is escaped');
  assert.match(markup([]), /Belum ada error/);
}
{
  // Runs the gzip switch and test clicks with fakes.
  const source = app.match(/const gzipSwitch = [\s\S]*?(?=\n  \/\/ Provider-wide proxy policy)/)[0];
  const sw = { checked: 'false', getAttribute() { return this.checked; }, setAttribute(_, v) { this.checked = v; } };
  const els = { '#prov-gzip-switch': sw, '#btn-test-gzip': {}, '#gzip-test-result': {} };
  const calls = [];
  const names = ['document', 'provId', 'meta', 'modelRows', 'state', 'request', 'postJSON', 'showToast'];
  new Function(...names, source)(
    { querySelector: (id) => els[id] }, 'p1', { name: 'Demo' },
    [{ model: 'a', aliases: [] }, { model: 'b', aliases: [], published: true }], { tests: new Map() },
    async (path, options) => {
      if (options) calls.push(JSON.parse(options.body));
      return { brandName: 'X', providerStrategies: { p1: { proxyPoolId: 'pool' }, p2: { rotateStrategy: 'random' } } };
    },
    async (path, body) => { calls.push([path, body]); return { result: 'supported', message: 'Accepts gzip.' }; },
    () => {},
  );
  await sw.onclick();
  assert.deepEqual(calls[0], { brandName: 'X', providerStrategies: { p1: { proxyPoolId: 'pool', gzipRequests: true }, p2: { rotateStrategy: 'random' } } }, 'other settings are kept');
  assert.equal(sw.checked, 'true');
  await els['#btn-test-gzip'].onclick();
  assert.deepEqual(calls[1], ['/api/providers/p1/test-gzip', { model: 'b' }]);
  assert.equal(els['#gzip-test-result'].textContent, 'Accepts gzip. Tested with b.');
}
{
  // Runs the Delete Node click: a name missing from its scope would throw before the request.
  const source = app.match(/const deleteNodeBtn = [\s\S]*?\n  \}\n(?=\})/)[0];
  const button = {};
  const calls = [];
  const names = ['document', 'provId', 'meta', 'showConfirmModal', 'fetch', 'apiBase', 'getHeaders', 'showToast', 'setView'];
  new Function(...names, source)(
    { querySelector: () => button }, 'openai-compatible-a', { name: 'Demo', alias: 'demo' },
    async ({ message }) => { calls.push(message); return true; },
    async (url, { method }) => { calls.push(`${method} ${url}`); return { ok: true }; },
    '', () => ({}), () => {}, (view) => calls.push(view),
  );
  await button.onclick();
  assert.match(calls[0], /"Demo" \(demo\/\)/);
  assert.deepEqual(calls.slice(1), ['DELETE /api/provider-nodes/openai-compatible-a', 'providers']);
  assert.doesNotMatch(app, /loadGenericView/, 'loadGenericView does not exist; use renderView');
}
