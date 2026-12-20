import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';

const appSource = await readFile(new URL('../frontend/app.js', import.meta.url), 'utf8');

const startMarker = '// === BENTO_HELPERS_START ===';
const endMarker = '// === BENTO_HELPERS_END ===';
const startIdx = appSource.indexOf(startMarker);
const endIdx = appSource.indexOf(endMarker);

assert.ok(startIdx >= 0 && endIdx > startIdx, 'bento helper block markers missing in frontend/app.js');

const helperSlice = appSource.slice(startIdx, endIdx + endMarker.length);
const sandbox = {
  KNOWN_PROVIDER_CATALOG: [
    { id: 'openai', name: 'OpenAI', alias: 'openai', authType: 'apikey' },
    { id: 'anthropic', name: 'Anthropic', alias: 'anthropic', authType: 'apikey' },
    { id: 'antigravity', name: 'Antigravity', alias: 'antigravity', authType: 'oauth' },
    { id: 'opencode', name: 'OpenCode', alias: 'opencode', authType: 'free' },
  ],
  isItemActive(item) {
    if (!item) return false;
    return item.isActive === 1 || item.isActive === true || item.isActive === '1';
  },
  Intl,
  Date,
  Math,
  Number,
  String,
  Array,
  Object,
  Map,
  Set,
  Boolean,
  JSON,
};

vm.createContext(sandbox);
vm.runInContext(
  `${helperSlice}\nthis.__exports = { buildSmoothCurvePath, buildOverviewTrendSeries, buildOverviewBarSeries, sortOverviewProviders, summarizeOverviewDailySlo };`,
  sandbox
);

const wrap = (fn) => (...args) => JSON.parse(JSON.stringify(fn(...args)));
const buildSmoothCurvePath = wrap(sandbox.__exports.buildSmoothCurvePath);
const buildOverviewTrendSeries = wrap(sandbox.__exports.buildOverviewTrendSeries);
const buildOverviewBarSeries = wrap(sandbox.__exports.buildOverviewBarSeries);
const sortOverviewProviders = wrap(sandbox.__exports.sortOverviewProviders);
const summarizeOverviewDailySlo = wrap(sandbox.__exports.summarizeOverviewDailySlo);

assert.equal(typeof sandbox.__exports.buildSmoothCurvePath, 'function', 'buildSmoothCurvePath must be defined');
assert.equal(typeof sandbox.__exports.buildOverviewTrendSeries, 'function', 'buildOverviewTrendSeries must be defined');
assert.equal(typeof sandbox.__exports.buildOverviewBarSeries, 'function', 'buildOverviewBarSeries must be defined');
assert.equal(typeof sandbox.__exports.sortOverviewProviders, 'function', 'sortOverviewProviders must be defined');
assert.equal(typeof sandbox.__exports.summarizeOverviewDailySlo, 'function', 'summarizeOverviewDailySlo must be defined');

// 1. Empty points -> flat baseline, zero NaN
{
  const res = buildSmoothCurvePath([], 400, 120);
  assert.ok(res.linePath.startsWith('M '), 'empty linePath should start with M');
  assert.doesNotMatch(res.linePath, /NaN/, 'empty linePath must not contain NaN');
  assert.doesNotMatch(res.areaPath, /NaN/, 'empty areaPath must not contain NaN');
  assert.deepEqual(res.coords, []);
  assert.equal(res.peakIndex, -1);
}

// 2. Single point (zero and non-zero) -> no division by zero
{
  const zeroRes = buildSmoothCurvePath([0], 400, 120);
  assert.equal(zeroRes.peakIndex, 0);
  assert.equal(zeroRes.coords.length, 1);
  assert.equal(zeroRes.coords[0].x, 200);
  assert.ok(Number.isFinite(zeroRes.coords[0].y));
  assert.doesNotMatch(zeroRes.linePath, /NaN/);
  assert.doesNotMatch(zeroRes.areaPath, /NaN/);

  const singleRes = buildSmoothCurvePath([5], 400, 120);
  assert.equal(singleRes.peakIndex, 0);
  assert.equal(singleRes.coords.length, 1);
  assert.equal(singleRes.coords[0].x, 200);
  assert.equal(singleRes.coords[0].value, 5);
  assert.ok(singleRes.coords[0].y < zeroRes.coords[0].y, 'non-zero single point should sit above baseline');
  assert.doesNotMatch(singleRes.linePath, /NaN/);
}

// 3. Multi-point all-zero series -> no division by zero
{
  const flatZeros = buildSmoothCurvePath([0, 0, 0, 0], 400, 120);
  assert.equal(flatZeros.coords.length, 4);
  assert.doesNotMatch(flatZeros.linePath, /NaN/);
  assert.doesNotMatch(flatZeros.areaPath, /NaN/);
}

// 4. Multi-point curve -> peakIndex and valid M ... C ... SVG commands
{
  const curve = buildSmoothCurvePath([10, 40, 20, 80, 30], 400, 120);
  assert.equal(curve.peakIndex, 3);
  assert.equal(curve.coords[3].value, 80);
  assert.match(curve.linePath, /^M [\d.]+ [\d.]+ C /, 'curve linePath must use smooth cubic Bezier commands');
  assert.match(curve.areaPath, /Z$/, 'curve areaPath must close with Z');
  assert.doesNotMatch(curve.linePath, /NaN/);
  assert.doesNotMatch(curve.areaPath, /NaN/);
}

// 5. Trend series: daily extraction + fallback to recentRequests hourly buckets
{
  const dailyTrend = buildOverviewTrendSeries(
    { daily: [{ date: '2026-11-24', requests: 10, tokens: 1200 }] },
    'tokens'
  );
  assert.equal(dailyTrend.metric, 'tokens');
  assert.equal(dailyTrend.items.length, 1);
  assert.equal(dailyTrend.items[0].value, 1200);
  assert.equal(dailyTrend.total, 1200);

  const multiDaily = buildOverviewTrendSeries(
    {
      daily: [
        { date: '2026-11-25', requests: 20, tokens: 5000 },
        { date: '2026-11-23', requests: 5, tokens: 800 },
        { date: '2026-11-24', requests: 12, tokens: 2400 },
      ],
    },
    'requests'
  );
  assert.deepEqual(multiDaily.items.map((i) => i.value), [5, 12, 20], 'daily trend must sort chronologically');
  assert.equal(multiDaily.total, 37);

  const hourlyFallback = buildOverviewTrendSeries(
    {
      daily: [],
      recentRequests: [
        { timestamp: '2026-11-25T08:10:00Z', promptTokens: 100, completionTokens: 50 },
        { timestamp: '2026-11-25T08:40:00Z', promptTokens: 200, completionTokens: 50 },
        { timestamp: '2026-11-25T09:15:00Z', promptTokens: 300, completionTokens: 100 },
      ],
    },
    'tokens'
  );
  assert.equal(hourlyFallback.items.length, 2);
  assert.deepEqual(hourlyFallback.items.map((i) => i.value), [400, 400]);
  assert.equal(hourlyFallback.total, 800);

  const emptyTrend = buildOverviewTrendSeries({ daily: [], recentRequests: [] }, 'tokens');
  assert.deepEqual(emptyTrend.items, []);
  assert.equal(emptyTrend.total, 0);
}

// 6. Bar series: daily vs top-models fallback vs empty
{
  const modelBars = buildOverviewBarSeries({
    daily: [],
    recentRequests: [
      { model: 'gpt-5', status: 200 },
      { model: 'gpt-5', status: 200 },
      { model: 'claude-4', status: 200 },
    ],
  });
  assert.equal(modelBars.mode, 'models');
  assert.equal(modelBars.items.length, 2);
  assert.equal(modelBars.items[0].fullLabel, 'gpt-5');
  assert.equal(modelBars.items[0].value, 2);
  assert.equal(modelBars.items[1].fullLabel, 'claude-4');
  assert.equal(modelBars.items[1].value, 1);

  const dailyBars = buildOverviewBarSeries({
    daily: [
      { date: '2026-11-24', requests: 14 },
      { date: '2026-11-25', requests: 28 },
    ],
    recentRequests: [{ model: 'gpt-5', status: 200 }],
  });
  assert.equal(dailyBars.mode, 'daily');
  assert.equal(dailyBars.items.length, 2);
  assert.deepEqual(dailyBars.items.map((i) => i.value), [14, 28]);

  const emptyBars = buildOverviewBarSeries({ daily: [], recentRequests: [] });
  assert.equal(emptyBars.mode, 'empty');
  assert.deepEqual(emptyBars.items, []);
}

// 7. Provider sorting + public node retention
{
  const sorted = sortOverviewProviders(
    {
      connections: [
        { provider: 'openai', name: 'OpenAI (work@example.com)', isActive: 1 },
        { provider: 'anthropic', name: 'Anthropic', isActive: 0 },
        { provider: 'antigravity', name: 'Antigravity', isActive: 1 },
        { provider: 'antigravity', name: 'Antigravity 2', isActive: 1 },
      ],
      stats: {
        antigravity: { active: 2, total: 2 },
        openai: { active: 1, total: 1 },
        anthropic: { active: 0, total: 1 },
      },
    },
    {
      nodes: [{ id: 'openai-compatible-demo', name: 'Local vLLM (gpu)', prefix: 'vllm' }],
    }
  );
  assert.equal(sorted[0].provId, 'antigravity');
  assert.equal(sorted[0].active, 2);
  assert.equal(sorted[1].provId, 'openai');
  assert.equal(sorted[1].name, 'OpenAI');
  const openCode = sorted.find((p) => p.provId === 'opencode');
  assert.ok(openCode && openCode.isPublic === true, 'public OpenCode node must be included');
  const customNode = sorted.find((p) => p.provId === 'openai-compatible-demo');
  assert.ok(customNode && customNode.name === 'Local vLLM', 'custom node name must strip parenthetical suffix');
}

// 8. Daily 24h Overview SLO summary (uncapped beyond 20 recent requests)
{
  const daily = summarizeOverviewDailySlo({ successfulRequests: 145, errorRequests: 5 });
  assert.equal(daily.successful, 145);
  assert.equal(daily.errorCount, 5);
  assert.equal(daily.known, 150);
  assert.ok(Math.abs(daily.successRate - (14500 / 150)) < 0.001);

  const emptyDaily = summarizeOverviewDailySlo({ successfulRequests: 0, errorRequests: 0 });
  assert.equal(emptyDaily.known, 0);
  assert.equal(emptyDaily.successRate, null);
}

console.log('bento helper unit tests passed');
