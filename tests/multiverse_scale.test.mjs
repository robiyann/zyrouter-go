import assert from 'node:assert/strict';
import {
  MAX_VISIBLE_BRANCHES,
  MAX_VISIBLE_INGRESS,
  buildDynamicBranchModel,
  computeTimelineLodBudget,
} from '../frontend/ui/multiverse-timeline.js';

// 1. Scale test: 2,000 API keys + 50 providers + 10 combos + 5 custom nodes (65 routes)
const providers = [];
const providerActivity = {};
for (let i = 1; i <= 50; i += 1) {
  const id = `prov-${String(i).padStart(2, '0')}`;
  providers.push({ id, name: `Provider ${i}`, active: 2, total: 3 });
  if (i <= 5) {
    providerActivity[id] = { requests15m: 500 - i * 40, errors15m: 0, tokens15m: 50000 };
  }
}
// Bury two failing providers near the end to ensure error-priority forces them visible.
providerActivity['prov-48'] = { requests15m: 12, errors15m: 10, tokens15m: 1200 };
providerActivity['prov-49'] = { requests15m: 6, errors15m: 6, tokens15m: 600 };

const combos = Array.from({ length: 10 }, (_, idx) => ({
  name: `combo-${idx + 1}`,
  strategy: 'fallback',
  models: ['prov-01/m1', 'prov-02/m2'],
}));
const customNodes = Array.from({ length: 5 }, (_, idx) => ({
  id: `custom-${idx + 1}`,
  name: `Custom Node ${idx + 1}`,
  prefix: `cn${idx + 1}`,
}));

const topKeys = Array.from({ length: 7 }, (_, idx) => ({
  id: `hot-key-${idx + 1}`,
  name: `Hot Client ${idx + 1}`,
  keyPrefix: `zy_hot${idx + 1}...abcd`,
  isActive: true,
  requests15m: 900 - idx * 100,
  errors15m: idx === 0 ? 2 : 0,
}));

const model = buildDynamicBranchModel({
  events: [
    { provider: 'prov-48', model: 'm-err', status: '502', clientIdentity: 'hot-key-1', durationMs: 320 },
    { provider: 'prov-49', model: 'm-err', status: '429', clientIdentity: 'unlisted-key-999', durationMs: 140 },
    { provider: 'prov-01', model: 'm-fast', status: '200', clientIdentity: 'hot-key-1', durationMs: 180 },
  ],
  providers,
  combos,
  customNodes,
  providerActivity,
  ingressSummary: {
    totalKeys: 2150,
    totalActiveKeys: 2000,
    windowMinutes: 15,
    topKeys,
  },
});

// Left-side ingress: 7 top active keys + 1 overflow node (+1,993 keys)
assert.equal(model.ingressNodes.length, MAX_VISIBLE_INGRESS + 1, 'ingress must cap at MAX_VISIBLE_INGRESS + 1 overflow');
assert.equal(model.totalKeys, 2000, 'totalKeys must preserve exact server count');
assert.equal(model.ingressNodes[0].rawId, 'hot-key-1', 'hottest key must be first');
assert.equal(model.ingressNodes[0].count, 900, 'server 15m request count must be preserved without double-counting');
const ingOverflow = model.ingressNodes.find((n) => n.isOverflow);
assert.ok(ingOverflow, 'overflow ingress node must exist for 2,000 keys');
assert.equal(ingOverflow.overflowCount, 2000 - MAX_VISIBLE_INGRESS);
assert.equal(ingOverflow.count, 1, 'unmatched event key must route to overflow ingress, not key #1');

// Right-side branches: 14 top branches + 1 overflow branch (+51 more routes)
assert.equal(model.totalBranches, 65, 'totalBranches must report all 65 routes');
assert.equal(model.hiddenBranchesCount, 65 - MAX_VISIBLE_BRANCHES);
assert.equal(model.branches.length, MAX_VISIBLE_BRANCHES + 1, 'visible branches must cap at MAX_VISIBLE_BRANCHES + 1 overflow');

const visibleIds = new Set(model.branches.map((b) => b.providerKey));
assert.ok(visibleIds.has('prov-48'), 'errored prov-48 must be forced visible');
assert.ok(visibleIds.has('prov-49'), 'errored prov-49 must be forced visible');
assert.ok(visibleIds.has('prov-01'), 'top-traffic prov-01 must be visible');
assert.ok(visibleIds.has('prov-05'), 'top-traffic prov-05 must be visible');

const brOverflow = model.branches.find((b) => b.isOverflow);
assert.ok(brOverflow, 'right-side overflow branch must exist');
assert.equal(brOverflow.overflowBranches.length, 65 - MAX_VISIBLE_BRANCHES);
assert.match(brOverflow.providerLabel, /^\+51 more routes$/);

// 2. Fallback mode (without server ingressSummary): activity scoring from events still beats insertion order
const fallbackKeys = Array.from({ length: 30 }, (_, i) => ({
  id: `k-${i + 1}`,
  name: `Key ${i + 1}`,
  isActive: 1,
}));
const fallbackModel = buildDynamicBranchModel({
  events: [
    { provider: 'mistral', model: 'devstral', status: '200', clientIdentity: 'k-25' },
    { provider: 'mistral', model: 'devstral', status: '200', clientIdentity: 'k-25' },
    { provider: 'mistral', model: 'devstral', status: '200', clientIdentity: 'k-18' },
  ],
  providers: [{ id: 'mistral', name: 'Mistral', active: 1, total: 1 }],
  apiKeys: fallbackKeys,
  totalApiKeys: 1500,
});
assert.equal(fallbackModel.ingressNodes[0].rawId, 'k-25', 'fallback mode must rank active key k-25 first');
assert.equal(fallbackModel.ingressNodes[1].rawId, 'k-18', 'fallback mode must rank active key k-18 second');
const fbOverflow = fallbackModel.ingressNodes.find((n) => n.isOverflow);
assert.equal(fbOverflow.overflowCount, 1500 - MAX_VISIBLE_INGRESS, 'fallback overflow must use totalApiKeys');

// 3. LOD budget tightens at high density (>8 and >12 branches)
const lodLow = computeTimelineLodBudget(4, 2);
const lodHigh = computeTimelineLodBudget(15, 8);
assert.equal(lodLow.isHighDensity, false);
assert.equal(lodHigh.isHighDensity, true);
assert.equal(lodHigh.isVeryHighDensity, true);
assert.ok(lodHigh.auraBranchSegments < lodLow.auraBranchSegments, 'LOD must reduce aura tube segments');
assert.ok(lodHigh.strandSegments < lodLow.strandSegments, 'LOD must reduce strand segments');
assert.ok(lodHigh.branchStrands < lodLow.branchStrands, 'LOD must reduce strands per branch');
assert.ok(lodHigh.branchTendrils < lodLow.branchTendrils, 'LOD must reduce tendrils per branch');
assert.ok(lodHigh.maxTotalSparks < lodLow.maxTotalSparks, 'LOD must cap total sparks tighter at high density');

console.log('multiverse scale & LOD tests passed');
