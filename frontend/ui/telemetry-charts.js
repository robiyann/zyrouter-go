// ==========================================================================
// Zyrouter Interactive Telemetry Visualizations
// - Smooth Cubic-Bezier Gradient Area Chart with Vertical Crosshair & Frosted Tooltip
// - Proportional Model & Provider Share Bar + 2-Column Legend (Monochrome Azure Ramp)
// - Floating Glass Live Routes Ticker for Overview Globe Hero
// ==========================================================================

function esc(str) {
  return String(str ?? '').replace(/[&<>'"]/g, (ch) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;'
  }[ch]));
}

function fmtCompact(num) {
  const n = Number(num) || 0;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 10_000) return `${Math.round(n / 1_000)}K`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return n.toLocaleString('en-US');
}

function buildCubicPaths(values, plotLeft, plotTop, plotW, plotH) {
  const n = values.length;
  const maxVal = Math.max(1, ...values);
  const baseY = plotTop + plotH;

  if (n === 0) {
    return { linePath: '', areaPath: '', coords: [], maxVal };
  }

  const coords = values.map((val, idx) => {
    const x = n === 1 ? plotLeft + plotW / 2 : plotLeft + (idx / (n - 1)) * plotW;
    const norm = Math.max(0, Number(val) || 0) / maxVal;
    const y = baseY - norm * (plotH - 8);
    return { x, y, value: Number(val) || 0 };
  });

  if (n === 1) {
    const p = coords[0];
    const linePath = `M ${plotLeft.toFixed(1)} ${p.y.toFixed(1)} L ${(plotLeft + plotW).toFixed(1)} ${p.y.toFixed(1)}`;
    const areaPath = `${linePath} L ${(plotLeft + plotW).toFixed(1)} ${baseY.toFixed(1)} L ${plotLeft.toFixed(1)} ${baseY.toFixed(1)} Z`;
    return { linePath, areaPath, coords, maxVal };
  }

  let linePath = `M ${coords[0].x.toFixed(2)} ${coords[0].y.toFixed(2)}`;
  for (let i = 0; i < coords.length - 1; i += 1) {
    const p0 = coords[Math.max(0, i - 1)];
    const p1 = coords[i];
    const p2 = coords[i + 1];
    const p3 = coords[Math.min(coords.length - 1, i + 2)];
    const cp1x = p1.x + (p2.x - p0.x) / 6;
    const cp1y = Math.min(baseY, Math.max(plotTop, p1.y + (p2.y - p0.y) / 6));
    const cp2x = p2.x - (p3.x - p1.x) / 6;
    const cp2y = Math.min(baseY, Math.max(plotTop, p2.y - (p3.y - p1.y) / 6));
    linePath += ` C ${cp1x.toFixed(2)} ${cp1y.toFixed(2)}, ${cp2x.toFixed(2)} ${cp2y.toFixed(2)}, ${p2.x.toFixed(2)} ${p2.y.toFixed(2)}`;
  }

  const last = coords[coords.length - 1];
  const areaPath = `${linePath} L ${last.x.toFixed(2)} ${baseY.toFixed(2)} L ${coords[0].x.toFixed(2)} ${baseY.toFixed(2)} Z`;
  return { linePath, areaPath, coords, maxVal };
}

export function renderInteractiveTrendChart(container, series) {
  if (!container) return;
  const items = Array.isArray(series?.items) ? series.items : [];
  const noun = series?.metric === 'requests' ? 'requests' : 'tokens';

  if (!items.length) {
    container.innerHTML = `<div class="zy-chart-empty">Traffic will appear here after the first request.</div>`;
    return;
  }

  const W = 720;
  const H = 196;
  const padL = 44;
  const padR = 14;
  const padT = 14;
  const padB = 26;
  const plotW = W - padL - padR;
  const plotH = H - padT - padB;
  const baseY = padT + plotH;

  const values = items.map((i) => Number(i.value) || 0);
  const { linePath, areaPath, coords, maxVal } = buildCubicPaths(values, padL, padT, plotW, plotH);

  // 4 clean horizontal gridlines (0%, 33%, 66%, 100%)
  const gridSteps = [0, 0.33, 0.66, 1];
  const gridMarkup = gridSteps.map((frac) => {
    const y = baseY - frac * (plotH - 8);
    const label = fmtCompact(Math.round(maxVal * frac));
    return `
      <line class="zy-area-gridline" x1="${padL}" y1="${y.toFixed(1)}" x2="${W - padR}" y2="${y.toFixed(1)}" />
      <text class="zy-area-axis-label" x="${padL - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end">${esc(label)}</text>
    `;
  }).join('');

  // Up to 6 evenly spaced X-axis labels
  const labelCount = Math.min(items.length, 6);
  const xLabels = [];
  for (let i = 0; i < labelCount; i += 1) {
    const idx = labelCount === 1 ? 0 : Math.round((i / (labelCount - 1)) * (items.length - 1));
    const item = items[idx];
    const cx = coords[idx]?.x ?? padL;
    const anchor = i === 0 ? 'start' : i === labelCount - 1 ? 'end' : 'middle';
    xLabels.push(`<text class="zy-area-axis-label" x="${cx.toFixed(1)}" y="${H - 6}" text-anchor="${anchor}">${esc(item.label || item.detail || '')}</text>`);
  }

  const gradId = `zy-area-grad-${Math.random().toString(36).slice(2, 8)}`;

  container.innerHTML = `
    <svg class="zy-area-chart-svg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="Traffic and token trend">
      <defs>
        <linearGradient id="${gradId}" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="var(--chart-fill)" stop-opacity="0.24" />
          <stop offset="85%" stop-color="var(--chart-fill)" stop-opacity="0.02" />
          <stop offset="100%" stop-color="var(--chart-fill)" stop-opacity="0" />
        </linearGradient>
      </defs>
      ${gridMarkup}
      ${xLabels.join('')}
      <path d="${areaPath}" fill="url(#${gradId})" />
      <path class="zy-area-line" d="${linePath}" />
      <line class="zy-area-crosshair" x1="0" y1="${padT}" x2="0" y2="${baseY}" />
      <circle class="zy-area-dot" cx="0" cy="0" r="5" />
      <rect class="zy-area-hit" x="${padL}" y="${padT}" width="${plotW}" height="${plotH}" fill="transparent" style="cursor:crosshair;" />
    </svg>
    <div class="zy-area-tooltip" aria-live="polite"></div>
  `;

  const svg = container.querySelector('.zy-area-chart-svg');
  const hit = container.querySelector('.zy-area-hit');
  const crosshair = container.querySelector('.zy-area-crosshair');
  const dot = container.querySelector('.zy-area-dot');
  const tooltip = container.querySelector('.zy-area-tooltip');

  const showAtIndex = (idx) => {
    const pt = coords[idx];
    const item = items[idx];
    if (!pt || !item) return;

    crosshair.setAttribute('x1', pt.x.toFixed(1));
    crosshair.setAttribute('x2', pt.x.toFixed(1));
    crosshair.classList.add('is-visible');

    dot.setAttribute('cx', pt.x.toFixed(1));
    dot.setAttribute('cy', pt.y.toFixed(1));
    dot.classList.add('is-visible');

    const exactVal = Number(item.value || 0).toLocaleString('en-US');
    tooltip.innerHTML = `
      <div class="zy-area-tooltip-time">${esc(item.detail || item.label || '')}</div>
      <div class="zy-area-tooltip-val">${esc(exactVal)} ${esc(noun)}</div>
    `;

    const box = container.getBoundingClientRect();
    const fracX = pt.x / W;
    const px = fracX * box.width;
    const tipX = px > box.width * 0.62 ? Math.max(8, px - 156) : Math.min(box.width - 156, px + 14);
    tooltip.style.left = `${tipX.toFixed(0)}px`;
    tooltip.classList.add('is-visible');
  };

  const hide = () => {
    crosshair.classList.remove('is-visible');
    dot.classList.remove('is-visible');
    tooltip.classList.remove('is-visible');
  };

  hit.addEventListener('pointermove', (e) => {
    const rect = svg.getBoundingClientRect();
    if (!rect.width) return;
    const relX = ((e.clientX - rect.left) / rect.width) * W;
    let bestIdx = 0;
    let bestDist = Infinity;
    coords.forEach((pt, idx) => {
      const d = Math.abs(pt.x - relX);
      if (d < bestDist) {
        bestDist = d;
        bestIdx = idx;
      }
    });
    showAtIndex(bestIdx);
  });

  hit.addEventListener('pointerleave', hide);
}

// Refined Monochrome Silver-Slate Luminance Ramp (Zero Neon Blue Glare)
const SHARE_PALETTE = [
  '#d8e0ec',
  '#9eb2cc',
  '#6f839f',
  '#4e5d75',
  '#3a4557',
  '#2b3340',
];

export function renderModelShareBreakdown(container, usagePayload = {}) {
  if (!container) return;
  const recent = Array.isArray(usagePayload.recentRequests) ? usagePayload.recentRequests : [];
  const byModel = new Map();

  for (const r of recent) {
    const name = String(r.model || r.alias || '').trim();
    if (!name) continue;
    const tokens = (Number(r.promptTokens) || 0) + (Number(r.completionTokens) || 0);
    const cur = byModel.get(name) || { name, tokens: 0, requests: 0 };
    cur.tokens += tokens;
    cur.requests += 1;
    byModel.set(name, cur);
  }

  let items = [...byModel.values()];
  const useTokens = items.some((i) => i.tokens > 0);
  items.sort((a, b) => (useTokens ? b.tokens - a.tokens : b.requests - a.requests));

  if (!items.length) {
    // Fallback to daily request distribution if no per-model recentRequests yet
    const daily = Array.isArray(usagePayload.daily) ? usagePayload.daily.slice(-6) : [];
    if (!daily.length) {
      container.innerHTML = `<div class="zy-chart-empty">Model volume will appear after traffic arrives.</div>`;
      return;
    }
    const total = daily.reduce((s, d) => s + (Number(d.requests) || 0), 0) || 1;
    items = daily.map((d) => ({
      name: d.date || 'Day',
      val: Number(d.requests) || 0,
      unit: 'req',
      pct: Math.round(((Number(d.requests) || 0) / total) * 1000) / 10,
    }));
  } else {
    const top = items.slice(0, 5);
    const rest = items.slice(5);
    if (rest.length) {
      top.push({
        name: `Other (${rest.length})`,
        tokens: rest.reduce((s, i) => s + i.tokens, 0),
        requests: rest.reduce((s, i) => s + i.requests, 0),
      });
    }
    const total = top.reduce((s, i) => s + (useTokens ? i.tokens : i.requests), 0) || 1;
    items = top.map((i) => {
      const val = useTokens ? i.tokens : i.requests;
      return {
        name: i.name,
        val,
        unit: useTokens ? 'tokens' : 'req',
        pct: Math.round((val / total) * 1000) / 10,
      };
    });
  }

  const barHtml = items.map((item, idx) => {
    const color = SHARE_PALETTE[idx % SHARE_PALETTE.length];
    return `<span class="zy-share-segment" style="flex:${Math.max(1, item.pct)} 1 0%;background:${color};" title="${esc(`${item.name}: ${item.pct}% (${fmtCompact(item.val)} ${item.unit})`)}"></span>`;
  }).join('');

  const legendHtml = items.map((item, idx) => {
    const color = SHARE_PALETTE[idx % SHARE_PALETTE.length];
    return `
      <div class="zy-share-item">
        <span class="zy-share-item-left">
          <span class="zy-share-swatch" style="background:${color};"></span>
          <span class="zy-share-name" title="${esc(item.name)}">${esc(item.name)}</span>
        </span>
        <span class="zy-share-vals">
          <span class="zy-share-pct">${item.pct.toFixed(1)}%</span>
          <span class="zy-share-count">${esc(fmtCompact(item.val))} ${esc(item.unit)}</span>
        </span>
      </div>
    `;
  }).join('');

  container.innerHTML = `
    <div class="zy-share-bar" role="img" aria-label="Proportional model share">${barHtml}</div>
    <div class="zy-share-legend">${legendHtml}</div>
  `;
}

export function renderHeroLiveRoutes(container, recentRequests = [], onClickRoute) {
  if (!container) return;
  const rows = Array.isArray(recentRequests) ? recentRequests.slice(0, 4) : [];
  if (!rows.length) {
    container.innerHTML = `<div class="zy-hero-routes-empty">Waiting for recent requests</div>`;
    return;
  }

  container.innerHTML = rows.map((req, idx) => {
    const model = String(req.model || req.alias || 'Unknown model');
    const provider = String(req.provider || 'Gateway');
    const rawStatus = String(req.status ?? '200').trim();
    const isErr = rawStatus === 'error' || rawStatus.startsWith('4') || rawStatus.startsWith('5');
    const codeLabel = (rawStatus === 'ok' || rawStatus === 'success') ? '200' : rawStatus;
    const ms = Number(req.durationMs);
    const msText = Number.isFinite(ms) && ms > 0 ? (ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${Math.round(ms)}ms`) : '—';

    return `
      <button type="button" class="zy-hero-route-row" data-hero-route-idx="${idx}">
        <span class="zy-hero-route-model">
          <strong title="${esc(model)}">${esc(model)}</strong>
          <small>${esc(provider)}</small>
        </span>
        <span class="zy-hero-route-ms">${esc(msText)}</span>
        <span class="zy-hero-route-code${isErr ? ' is-error' : ''}">${esc(codeLabel)}</span>
      </button>
    `;
  }).join('');

  if (typeof onClickRoute === 'function') {
    container.querySelectorAll('[data-hero-route-idx]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const req = rows[Number(btn.dataset.heroRouteIdx)];
        if (req) onClickRoute(req);
      });
    });
  }
}

window.zyTelemetryCharts = {
  renderTrend: renderInteractiveTrendChart,
  renderShare: renderModelShareBreakdown,
  renderHeroRoutes: renderHeroLiveRoutes,
};
