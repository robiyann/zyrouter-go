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
assert.match(app, /PUBLIC: ALIAS-ONLY/, 'provider catalog must communicate alias-only public exposure');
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
assert.match(app, /btn-add-combo-target/, 'combo editor must provide an explicit internal target action');
assert.match(app, /nodesPayload\.nodes/, 'combo provider picker must resolve friendly custom-node metadata');
assert.match(app, /data-test-model/, 'admin provider inventory must retain a dedicated upstream test action');
assert.match(app, /\/api\/providers\/\$\{encodeURIComponent\(provId\)\}\/test-model/, 'upstream model tests must use the admin provider test endpoint');
assert.match(app, /"id": "grok-cli"/, 'provider catalog must expose Grok CLI OAuth');
assert.match(app, /api\/oauth\/grok-cli\/device-code/, 'Grok CLI device-code login must be wired');
assert.match(app, /api\/oauth\/grok-cli\/poll/, 'Grok CLI device polling must be wired');
assert.match(app, /btn-start-cline-oauth/, 'Cline OAuth login must be wired');
assert.match(app, /data-quick-alias/, 'internal inventory must provide an explicit publish-alias action');
assert.match(app, /UNPUBLISHED/, 'internal provider inventory must show unpublished models before alias publication');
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
assert.doesNotMatch(html, /mesh-clients-col|data-client-id/, 'dynamic mesh must not contain hardcoded client nodes');
assert.match(app, /querySelectorAll\('\.mesh-providers-col \.mesh-node'\)/, 'mesh routing must target provider nodes only');
assert.match(app, /providerPayload\.stats \|\| providerPayload\.providerStats/, 'overview must consume aggregate provider stats');
assert.match(app, /data-provider-name/, 'provider mesh nodes must expose friendly matching metadata');
assert.match(app, /data-provider-prefix/, 'provider mesh nodes must expose prefix matching metadata');
assert.match(app, /node\.dataset\.providerName/, 'mesh matcher must compare friendly provider names');
assert.match(app, /node\.dataset\.providerPrefix/, 'mesh matcher must compare provider prefixes');
assert.match(app, /const activeProviders = Array\.from\(provMap\.values\(\)\)\.filter/, 'mesh must hide providers with no active connections');
assert.match(app, /mesh-packet-out/, 'mesh must render outbound request packets');
assert.match(app, /mesh-packet-in/, 'mesh must render inbound response packets');
assert.match(app, /function meshRequestMatchesNode/, 'mesh must centralize strict provider matching');
assert.match(app, /provider\.id === 'opencode' && provider\.authType === 'free'/, 'public OpenCode provider must remain visible without account rows');
assert.match(app, /Public \/ Free/, 'public providers must have an explicit mesh status');
assert.match(app, /data-path-provider-id/, 'mesh paths must retain provider identity');
const realtimeStart = app.indexOf('function updateMeshRealtimeState(');
const realtimeEnd = app.indexOf('let meshZoom', realtimeStart);
assert.ok(realtimeStart >= 0 && realtimeEnd > realtimeStart, 'mesh realtime state function must be present');
assert.doesNotMatch(app.slice(realtimeStart, realtimeEnd), /svg\.innerHTML|drawMeshLines\(\)/, 'SSE ticks must not rebuild SVG topology');
assert.match(app, /const isMobile = width < 640/, 'mesh layout must have a mobile portrait geometry mode');
assert.match(app, /Math\.max\(420, 320 \+ Math\.ceil\(nodes\.length \/ 2\) \* 28\)/, 'mobile mesh canvas must reserve vertical space');
assert.match(app, /friendlyName = friendlyName\.split\('\('\)\[0\]\.trim\(\)/, 'provider labels must strip email suffixes');
assert.match(styles, /@media \(max-width: 640px\)/, 'mesh must have a mobile responsive media query');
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
console.log('frontend backend contract checks passed');
