// ==========================================================================
// Zyrouter HIG Navigation Shell Controller
// - Maps 14 views + drill-down routes into 7 peer top-level sections
// - Renders segmented Liquid Glass sub-tabs per section
// - Manages Push-Detail Back navigation (< Providers)
// - Controls Mobile HIG Floating Bottom Tab Bar + More Sheet
// ==========================================================================

const SECTION_CONFIG = {
  overview: {
    defaultView: 'overview',
    tabs: [],
  },
  topology: {
    defaultView: 'topology',
    tabs: [],
  },
  routing: {
    defaultView: 'providers',
    tabs: [
      { view: 'providers', label: 'Providers', icon: 'hub' },
      { view: 'orchestrator', label: 'Combos', icon: 'alt_route' },
      { view: 'aliases', label: 'Aliases', icon: 'label' },
    ],
  },
  access: {
    defaultView: 'keys',
    tabs: [
      { view: 'keys', label: 'API Keys', icon: 'key' },
      { view: 'account-types', label: 'Account Types', icon: 'badge' },
      { view: 'bansos', label: 'Bansos', icon: 'redeem' },
      { view: 'authlogs', label: 'Auth Log', icon: 'security' },
    ],
  },
  telemetry: {
    defaultView: 'usage',
    tabs: [
      { view: 'usage', label: 'Usage Ledger', icon: 'analytics' },
      { view: 'logs', label: 'Console Stream', icon: 'terminal' },
    ],
  },
  labs: {
    defaultView: 'labs',
    tabs: [],
  },
  system: {
    defaultView: 'pools',
    tabs: [
      { view: 'pools', label: 'Proxy Pools', icon: 'language' },
      { view: 'settings', label: 'Settings', icon: 'settings' },
    ],
  },
};

const VIEW_TO_GROUP = {
  overview: 'overview',
  topology: 'topology',
  providers: 'routing',
  orchestrator: 'routing',
  aliases: 'routing',
  keys: 'access',
  'account-types': 'access',
  bansos: 'access',
  authlogs: 'access',
  usage: 'telemetry',
  logs: 'telemetry',
  labs: 'labs',
  pools: 'system',
  settings: 'system',
};

const MORE_VIEWS = new Set(['keys', 'account-types', 'bansos', 'authlogs', 'labs', 'pools', 'settings']);

const lastSubViewByGroup = new Map();

function resolveGroup(viewName) {
  const clean = String(viewName || 'overview').trim();
  if (clean.startsWith('provider/')) return 'routing';
  return VIEW_TO_GROUP[clean] || 'overview';
}

function closeMobileSheet() {
  const sheet = document.querySelector('#zy-mobile-sheet');
  const btn = document.querySelector('#btn-mobile-more');
  if (sheet) sheet.hidden = true;
  if (btn) btn.setAttribute('aria-expanded', 'false');
}

function openMobileSheet() {
  const sheet = document.querySelector('#zy-mobile-sheet');
  const btn = document.querySelector('#btn-mobile-more');
  if (sheet) sheet.hidden = false;
  if (btn) btn.setAttribute('aria-expanded', 'true');
}

function syncNavigation(viewName) {
  const clean = String(viewName || 'overview').trim();
  const isProviderDetail = clean.startsWith('provider/');
  const baseView = isProviderDetail ? 'providers' : clean;
  const group = resolveGroup(clean);
  lastSubViewByGroup.set(group, baseView);

  // 1. Highlight top peer tabs & mobile bottom tabs
  document.querySelectorAll('[data-nav-group]').forEach((el) => {
    const active = el.dataset.navGroup === group;
    el.classList.toggle('active', active);
    el.setAttribute('aria-current', active ? 'page' : 'false');
  });

  // Highlight Mobile More tab when viewing Access / Labs / System
  const moreBtn = document.querySelector('#btn-mobile-more');
  if (moreBtn) {
    moreBtn.classList.toggle('active', MORE_VIEWS.has(baseView));
  }
  document.querySelectorAll('.zy-mobile-sheet-item[data-view]').forEach((el) => {
    el.classList.toggle('active', el.dataset.view === baseView);
  });

  // 2. Render in-page segmented sub-tabs (hidden on push-detail or single-view sections)
  const subtabsEl = document.querySelector('#zy-subtabs');
  const sectionCfg = SECTION_CONFIG[group];
  if (subtabsEl) {
    if (!isProviderDetail && sectionCfg && sectionCfg.tabs.length > 1) {
      subtabsEl.hidden = false;
      subtabsEl.innerHTML = sectionCfg.tabs.map((tab) => {
        const isActive = tab.view === baseView;
        return `<button type="button" class="zy-subtab-btn${isActive ? ' active' : ''}" data-view="${tab.view}" aria-current="${isActive ? 'page' : 'false'}">
          <span class="material-symbols-outlined" aria-hidden="true">${tab.icon}</span>
          <span>${tab.label}</span>
        </button>`;
      }).join('');
      const current = subtabsEl.querySelector('.active');
      if (current) subtabsEl.scrollLeft = current.offsetLeft - (subtabsEl.clientWidth - current.offsetWidth) / 2;
    } else {
      subtabsEl.hidden = true;
      subtabsEl.innerHTML = '';
    }
  }

  // 3. Push-detail Back button for #provider/<id>
  const backBtn = document.querySelector('#zy-back-btn');
  const backLabel = document.querySelector('#zy-back-label');
  if (backBtn) {
    backBtn.hidden = !isProviderDetail;
    if (backLabel && isProviderDetail) {
      backLabel.textContent = 'Providers';
    }
  }

  // 4. Pause Overview Globe GPU work when leaving Overview
  if (baseView !== 'overview') {
    window.zyTopologyMap?.pauseOverview?.();
  } else {
    window.zyTopologyMap?.resumeOverview?.();
  }

  closeMobileSheet();
}

function initNavShell() {
  const moreBtn = document.querySelector('#btn-mobile-more');
  const sheetBackdrop = document.querySelector('#zy-mobile-sheet');
  const backBtn = document.querySelector('#zy-back-btn');

  moreBtn?.addEventListener('click', () => {
    if (sheetBackdrop?.hidden) openMobileSheet();
    else closeMobileSheet();
  });

  sheetBackdrop?.addEventListener('click', (e) => {
    if (e.target === sheetBackdrop) closeMobileSheet();
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && sheetBackdrop && !sheetBackdrop.hidden) {
      closeMobileSheet();
    }
  });

  backBtn?.addEventListener('click', () => {
    if (typeof window.zyNavigateToView === 'function') {
      window.zyNavigateToView('providers');
    } else {
      window.location.hash = 'providers';
    }
  });
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initNavShell);
} else {
  initNavShell();
}

window.zyNavShell = {
  sync: syncNavigation,
  resolveGroup,
  closeMobileSheet,
  getSectionConfig: (group) => SECTION_CONFIG[group] || null,
  getLastSubView: (group) => lastSubViewByGroup.get(group) || SECTION_CONFIG[group]?.defaultView || 'overview',
};
