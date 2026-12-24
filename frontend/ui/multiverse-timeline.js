import * as THREE from '../vendor/three.module.min.js';

// ==========================================================================
// Zyrouter 3D Sacred Timeline — Obsidian Avengers Multiverse Engine (Three.js)
// - Volumetric Fresnel-faded TubeGeometry plasma ribbons with animated GLSL
//   energy flow, organic vertex undulation, and lightning surge on SSE traffic
// - 100% Dynamic N-branch 3D helical procedural layout (1 to 50+ providers,
//   custom compatible nodes, and combos — zero hardcoded slots)
// - Recursive gossamer micro-tendrils + 1,800+ GPU-driven cosmic river sparks
// - True Obsidian void depth (#030407) with silver-pearl, celestial violet,
//   Loki champagne-gold failover, and fractured crimson-rose pruned timelines
// ==========================================================================

function esc(str) {
  return String(str ?? '').replace(/[&<>'"]/g, (ch) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;'
  }[ch]));
}

function prefersReducedMotion() {
  return Boolean(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
}

function isErrorStatus(status) {
  const s = String(status ?? '').trim().toLowerCase();
  return s === 'error' || s === 'failed' || s === 'timeout' || s.startsWith('4') || s.startsWith('5');
}

function formatMs(ms) {
  const n = Number(ms);
  if (!Number.isFinite(n) || n <= 0) return '—';
  return n >= 1000 ? `${(n / 1000).toFixed(1)}s` : `${Math.round(n)}ms`;
}

// High-dynamic-range radial glow sprite with hot pinpoint core & silk falloff
function createGlowSpriteTexture(coreColor = '255,255,255', midColor = '210,228,255', outerColor = '128,158,255') {
  const size = 128;
  const c = document.createElement('canvas');
  c.width = size;
  c.height = size;
  const ctx = c.getContext('2d');
  const half = size / 2;
  const g = ctx.createRadialGradient(half, half, 0, half, half, half);
  g.addColorStop(0.0, `rgba(${coreColor}, 1.0)`);
  g.addColorStop(0.14, `rgba(${coreColor}, 0.92)`);
  g.addColorStop(0.32, `rgba(${midColor}, 0.56)`);
  g.addColorStop(0.62, `rgba(${outerColor}, 0.14)`);
  g.addColorStop(1.0, 'rgba(0, 0, 0, 0)');
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(c);
  tex.needsUpdate = true;
  return tex;
}

// Obsidian Multiverse Palette: rich celestial sapphire, royal violet, Loki gold,
// and crimson-rose calibrated for additive blending so strands never clip to white.
const BRANCH_PALETTES = {
  main: {
    core: 0xdce8ff,
    mid: 0x588ae8,
    outer: 0x223d8a,
    accent: 0x7b5ce0,
    dot: '#9ec5ff',
  },
  failover: {
    core: 0xffebc2,
    mid: 0xd99a38,
    outer: 0x6e4312,
    accent: 0x6286d8,
    dot: '#f5c469',
  },
  pruned: {
    core: 0xffc8d8,
    mid: 0xde466e,
    outer: 0x681734,
    accent: 0x8f4fd4,
    dot: '#fb7185',
  },
  branch: {
    core: 0xd0e2ff,
    mid: 0x4b7ede,
    outer: 0x1e3575,
    accent: 0x6c56c8,
    dot: '#8eb8ff',
  },
  standby: {
    core: 0x7a89a0,
    mid: 0x3e4b61,
    outer: 0x19202e,
    accent: 0x2f3a4f,
    dot: '#7d8a9e',
  },
};

// Custom GLSL Volumetric Energy Ribbon Material (Fresnel core-to-mist glow + flowing plasma)
const RIBBON_VERT = /* glsl */ `
  uniform float uTime;
  uniform float uPhase;
  uniform float uWaveAmp;
  uniform float uReducedMotion;

  varying vec2 vUv;
  varying vec3 vNormalView;
  varying vec3 vViewDir;

  void main() {
    vUv = uv;
    vec3 pos = position;

    // Subtle organic breathing undulation along the ribbon in 3D space
    float env = sin(uv.x * 3.14159265);
    float motion = (1.0 - uReducedMotion);
    float w1 = sin(uv.x * 11.0 - uTime * 1.9 + uPhase);
    float w2 = cos(uv.x * 19.0 - uTime * 2.7 + uPhase * 1.7);
    pos += normal * ((w1 * 0.65 + w2 * 0.35) * uWaveAmp * env * motion);

    vec4 mvPos = modelViewMatrix * vec4(pos, 1.0);
    vNormalView = normalize(normalMatrix * normal);
    vViewDir = normalize(-mvPos.xyz);
    gl_Position = projectionMatrix * mvPos;
  }
`;

const RIBBON_FRAG = /* glsl */ `
  uniform float uTime;
  uniform float uPhase;
  uniform float uFlowSpeed;
  uniform float uOpacity;
  uniform float uHighlight;
  uniform float uSurge;
  uniform float uCorePower;
  uniform float uHaloPower;
  uniform float uFadeStart;
  uniform float uFadeEnd;
  uniform float uReducedMotion;
  uniform vec3 uColorCore;
  uniform vec3 uColorMid;
  uniform vec3 uColorOuter;

  varying vec2 vUv;
  varying vec3 vNormalView;
  varying vec3 vViewDir;

  void main() {
    float ndv = clamp(abs(dot(normalize(vNormalView), normalize(vViewDir))), 0.0, 1.0);
    float core = pow(ndv, uCorePower);
    float halo = pow(ndv, uHaloPower);

    float tAnim = uTime * (1.0 - uReducedMotion);

    // Multi-layered cosmic energy shimmer flowing smoothly along u (length) and spiraling in v
    float waveA = 0.5 + 0.5 * sin(vUv.x * 18.0 - tAnim * uFlowSpeed + uPhase + vUv.y * 6.28318);
    float waveB = 0.5 + 0.5 * sin(vUv.x * 39.0 - tAnim * (uFlowSpeed * 1.6) + uPhase * 2.3);
    float shimmer = 0.66 + 0.22 * waveA + 0.18 * pow(waveB, 3.0);

    // Traveling luminous plasma packet racing down the timeline
    float packetPos = fract(tAnim * (0.14 + uFlowSpeed * 0.045) + uPhase * 0.17);
    float packet = exp(-pow((vUv.x - packetPos) * 5.2, 2.0));

    // Smooth taper at root & tip so filaments dissolve seamlessly into obsidian void
    float startFade = uFadeStart > 0.001 ? smoothstep(0.0, uFadeStart, vUv.x) : 1.0;
    float endFade = uFadeEnd > 0.001 ? smoothstep(1.0, 1.0 - uFadeEnd, vUv.x) : 1.0;
    float edgeMask = startFade * endFade;

    vec3 col = mix(uColorOuter, uColorMid, smoothstep(0.06, 0.72, halo));
    float specCore = pow(ndv, uCorePower + 1.8);
    col = mix(col, uColorCore, clamp(specCore * 0.72 + packet * 0.34 + uSurge * 0.42, 0.0, 0.86));

    float energy = (halo * 0.46 + core * 0.68) * shimmer + packet * core * 0.52;
    energy *= (1.0 + uSurge * 1.1);

    float alpha = clamp(energy * uOpacity * uHighlight * edgeMask, 0.0, 0.92);
    if (alpha < 0.004) discard;

    gl_FragColor = vec4(col * (0.84 + specCore * 0.24 + uSurge * 0.5), alpha);
  }
`;

// GPU Cosmic River Sparks Shader — renders 1,800+ shimmering stardust particles flowing along curves
const SPARK_VERT = /* glsl */ `
  attribute vec3 aTangent;
  attribute float aPhase;
  attribute float aSize;
  attribute float aSpeed;
  attribute float aRadius;
  attribute vec3 aColor;

  uniform float uTime;
  uniform float uPixelRatio;
  uniform float uReducedMotion;

  varying vec3 vColor;
  varying float vAlpha;

  void main() {
    float tAnim = uTime * (1.0 - uReducedMotion);
    // Gentle drift along branch tangent + helical cosmic swirl
    float drift = fract(aPhase + tAnim * aSpeed) - 0.5;
    float angle = aPhase * 12.566 + tAnim * (1.1 + aSpeed * 2.2);

    vec3 up = abs(aTangent.y) > 0.85 ? vec3(1.0, 0.0, 0.0) : vec3(0.0, 1.0, 0.0);
    vec3 n1 = normalize(cross(aTangent, up));
    vec3 n2 = normalize(cross(aTangent, n1));

    vec3 pos = position
      + aTangent * (drift * 0.95)
      + (n1 * cos(angle) + n2 * sin(angle)) * aRadius;

    vec4 mvPos = modelViewMatrix * vec4(pos, 1.0);
    gl_Position = projectionMatrix * mvPos;

    float twinkle = 0.45 + 0.55 * sin(tAnim * (2.2 + aSpeed * 4.0) + aPhase * 31.4);
    float fadeDrift = 1.0 - abs(drift * 2.0);
    vAlpha = clamp(twinkle * smoothstep(0.0, 0.35, fadeDrift) * 0.88, 0.0, 1.0);
    vColor = aColor;

    float dist = max(1.5, -mvPos.z);
    gl_PointSize = clamp((aSize * uPixelRatio * 240.0) / dist, 1.4, 24.0);
  }
`;

const SPARK_FRAG = /* glsl */ `
  varying vec3 vColor;
  varying float vAlpha;

  void main() {
    vec2 p = gl_PointCoord - vec2(0.5);
    float d = length(p);
    if (d > 0.5) discard;
    float core = exp(-d * d * 28.0);
    float halo = smoothstep(0.5, 0.08, d) * 0.30;
    float a = (core * 0.72 + halo) * vAlpha * 0.72;
    vec3 col = mix(vColor, vec3(0.92, 0.96, 1.0), core * 0.36);
    gl_FragColor = vec4(col, a);
  }
`;

// Deep-Space Starfield & Spiral Galaxy GPU Shader (crisp stars + Hubble 4-point hero glints)
const COSMOS_STAR_VERT = /* glsl */ `
  attribute vec3 aColor;
  attribute float aSize;
  attribute float aPhase;
  attribute float aOpacity;

  uniform float uTime;
  uniform float uPixelRatio;
  uniform float uReducedMotion;

  varying vec3 vColor;
  varying float vAlpha;
  varying float vIsHero;

  void main() {
    vec4 mvPos = modelViewMatrix * vec4(position, 1.0);
    gl_Position = projectionMatrix * mvPos;

    float tAnim = uTime * (1.0 - uReducedMotion);
    float twinkle = 0.76 + 0.24 * sin(tAnim * 1.65 + aPhase);
    vAlpha = aOpacity * twinkle;
    vColor = aColor;
    vIsHero = smoothstep(0.15, 0.22, aSize);

    float dist = max(2.0, -mvPos.z);
    gl_PointSize = clamp((aSize * uPixelRatio * 1240.0) / dist, 2.0, 26.0);
  }
`;

const COSMOS_STAR_FRAG = /* glsl */ `
  varying vec3 vColor;
  varying float vAlpha;
  varying float vIsHero;

  void main() {
    vec2 p = gl_PointCoord - vec2(0.5);
    float d = length(p);
    if (d > 0.5) discard;

    float core = exp(-d * d * 20.0);
    float halo = smoothstep(0.5, 0.04, d) * 0.44;
    // Delicate Hubble 4-point diffraction spikes on bright hero stars
    float spikeH = exp(-abs(p.y) * 26.0) * exp(-abs(p.x) * 4.8);
    float spikeV = exp(-abs(p.x) * 26.0) * exp(-abs(p.y) * 4.8);
    float spikes = (spikeH + spikeV) * vIsHero * 0.62;

    float a = clamp((core * 1.05 + halo + spikes) * vAlpha, 0.0, 1.0);
    if (a < 0.005) discard;
    vec3 col = mix(vColor, vec3(0.98, 0.99, 1.0), clamp(core * 0.58 + spikes * 0.4, 0.0, 1.0));
    gl_FragColor = vec4(col, a);
  }
`;

// Obsidian Crescent Planet Shader (dark shadowed obsidian body + banded atmosphere + sunlit Fresnel rim)
const PLANET_VERT = /* glsl */ `
  varying vec3 vNormalWorld;
  varying vec3 vNormalView;
  varying vec3 vViewDir;
  varying vec3 vLocalPos;

  void main() {
    vLocalPos = normalize(position);
    vec4 mvPos = modelViewMatrix * vec4(position, 1.0);
    vNormalWorld = normalize(mat3(modelMatrix) * normal);
    vNormalView = normalize(normalMatrix * normal);
    vViewDir = normalize(-mvPos.xyz);
    gl_Position = projectionMatrix * mvPos;
  }
`;

const PLANET_FRAG = /* glsl */ `
  uniform vec3 uDarkColor;
  uniform vec3 uLitColor;
  uniform vec3 uRimColor;
  uniform vec3 uLightDir;
  uniform float uBandScale;

  varying vec3 vNormalWorld;
  varying vec3 vNormalView;
  varying vec3 vViewDir;
  varying vec3 vLocalPos;

  void main() {
    vec3 N = normalize(vNormalWorld);
    vec3 L = normalize(uLightDir);
    float ndl = dot(N, L);
    float diffuse = smoothstep(-0.14, 0.72, ndl);

    // Subtle atmospheric cloud bands along planet latitude
    float lat = vLocalPos.y;
    float swirl = sin(vLocalPos.x * 5.0 + vLocalPos.z * 4.0) * 0.08;
    float bands = 0.5 + 0.5 * sin((lat + swirl) * uBandScale);
    float fineBands = 0.5 + 0.5 * sin((lat - swirl * 0.6) * (uBandScale * 2.3));
    float surfacePattern = mix(0.74, 1.15, bands * 0.68 + fineBands * 0.32);

    vec3 baseCol = mix(uDarkColor, uLitColor * surfacePattern, diffuse * 0.82);

    // Crisp atmospheric Fresnel rim glow strongest on the sunlit crescent limb
    float ndv = clamp(dot(normalize(vNormalView), normalize(vViewDir)), 0.0, 1.0);
    float fresnel = pow(1.0 - ndv, 3.2);
    float sunlitRim = fresnel * smoothstep(-0.28, 0.55, ndl);
    float nightRim = fresnel * 0.14;

    vec3 finalCol = baseCol + uRimColor * (sunlitRim * 0.92 + nightRim);
    gl_FragColor = vec4(finalCol, 1.0);
  }
`;

// Translucent Planetary Ring Shader (concentric Cassini-style dust bands + subtle shadow)
const RING_VERT = /* glsl */ `
  varying vec3 vLocalPos;
  void main() {
    vLocalPos = position;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  }
`;

const RING_FRAG = /* glsl */ `
  uniform float uInnerRadius;
  uniform float uOuterRadius;
  uniform vec3 uColorInner;
  uniform vec3 uColorOuter;
  uniform vec3 uLightDir;

  varying vec3 vLocalPos;

  void main() {
    float r = length(vLocalPos.xy);
    float normR = clamp((r - uInnerRadius) / max(0.001, uOuterRadius - uInnerRadius), 0.0, 1.0);

    // Concentric ringlets + Cassini gap around normR ~ 0.62
    float bands = 0.55 + 0.45 * sin(normR * 52.0) * cos(normR * 19.0);
    float gap = 1.0 - smoothstep(0.57, 0.61, normR) * (1.0 - smoothstep(0.64, 0.68, normR)) * 0.82;
    float edgeFade = smoothstep(0.0, 0.14, normR) * smoothstep(1.0, 0.82, normR);

    // Subtle eclipse shadow on the back-right side of the ring away from the light source
    vec2 lightXY = normalize(uLightDir.xy);
    float sideLit = smoothstep(-0.85, 0.45, dot(normalize(vLocalPos.xy), lightXY));
    float alpha = clamp(edgeFade * gap * (0.34 + bands * 0.48) * (0.28 + sideLit * 0.46), 0.0, 0.58);
    if (alpha < 0.004) discard;

    vec3 col = mix(uColorInner, uColorOuter, normR) * (0.85 + bands * 0.42);
    gl_FragColor = vec4(col, alpha);
  }
`;

function createRibbonMaterial({
  core,
  mid,
  outer,
  opacity = 0.65,
  flowSpeed = 2.4,
  phase = 0,
  waveAmp = 0.015,
  corePower = 3.2,
  haloPower = 1.45,
  fadeStart = 0.06,
  fadeEnd = 0.14,
}) {
  return new THREE.ShaderMaterial({
    vertexShader: RIBBON_VERT,
    fragmentShader: RIBBON_FRAG,
    uniforms: {
      uTime: { value: 0 },
      uPhase: { value: phase },
      uWaveAmp: { value: waveAmp },
      uFlowSpeed: { value: flowSpeed },
      uOpacity: { value: opacity },
      uHighlight: { value: 1.0 },
      uSurge: { value: 0.0 },
      uCorePower: { value: corePower },
      uHaloPower: { value: haloPower },
      uFadeStart: { value: fadeStart },
      uFadeEnd: { value: fadeEnd },
      uReducedMotion: { value: prefersReducedMotion() ? 1.0 : 0.0 },
      uColorCore: { value: new THREE.Color(core) },
      uColorMid: { value: new THREE.Color(mid) },
      uColorOuter: { value: new THREE.Color(outer) },
    },
    transparent: true,
    depthWrite: false,
    blending: THREE.AdditiveBlending,
    side: THREE.FrontSide,
  });
}

function formatProviderDisplayName(id) {
  const clean = String(id || '').trim();
  const known = {
    antigravity: 'Antigravity',
    mistral: 'Mistral',
    zcode: 'ZCode',
    'zcode-pass': 'ZCode Pass',
    openai: 'OpenAI',
    anthropic: 'Anthropic',
    claude: 'Claude',
    gemini: 'Gemini',
    deepseek: 'DeepSeek',
    codex: 'Codex',
    copilot: 'Copilot',
    qwen: 'Qwen',
    groq: 'Groq',
    openrouter: 'OpenRouter',
  };
  const key = clean.toLowerCase();
  if (known[key]) return known[key];
  return clean
    .split(/[-_]+/)
    .filter(Boolean)
    .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
    .join(' ') || clean;
}

// Adaptive Multi-Level Gateway Topology Model (100% Real Infrastructure Data):
// - Left (Ingress Roots): Real API Keys / Clients (/api/keys) converging into Zyrouter Core -> Nexus
// - Right (Stable Branches): Real Enabled Built-In Providers, Configured Accounts, Custom Nodes, Combos —
//   automatically expanding to individual Accounts/Connections when configured providers <= 4 so the 3D tree
//   stays rich & stable even with 0 requests or 1 model. Live requests animate purely as 2-stage kinetic photons!
export const MAX_VISIBLE_INGRESS = 7;
export const MAX_VISIBLE_BRANCHES = 14;

export function computeTimelineLodBudget(branchCount = 1, ingressCount = 1) {
  const isHighDensity = branchCount > 8;
  const isVeryHighDensity = branchCount > 12;
  const manyIngress = ingressCount > 4;
  return {
    isHighDensity,
    isVeryHighDensity,
    auraMainSegments: isHighDensity ? 44 : 72,
    auraBranchSegments: isVeryHighDensity ? 24 : isHighDensity ? 30 : 48,
    auraRadial: isHighDensity ? 8 : 12,
    mainStrands: isVeryHighDensity ? 4 : isHighDensity ? 5 : 7,
    accentStrands: isVeryHighDensity ? 2 : isHighDensity ? 3 : 4,
    branchStrands: isHighDensity ? 2 : 3,
    mainStrandSegments: isHighDensity ? 42 : 68,
    strandSegments: isVeryHighDensity ? 22 : isHighDensity ? 28 : 44,
    standbySegments: isHighDensity ? 20 : 28,
    strandRadial: isHighDensity ? 6 : 8,
    mainTendrils: isVeryHighDensity ? 4 : isHighDensity ? 6 : 10,
    prunedTendrils: isHighDensity ? 2 : 5,
    branchTendrils: isVeryHighDensity ? 1 : isHighDensity ? 2 : 3,
    tendrilSegments: isHighDensity ? 14 : 22,
    tendrilRadial: isHighDensity ? 5 : 6,
    ingressAuraSegments: manyIngress ? 28 : 48,
    ingressAuraRadial: manyIngress ? 7 : 10,
    ingressStrands: ingressCount <= 1 ? 6 : (ingressCount > 5 ? 2 : 3),
    ingressStrandSegments: manyIngress ? 26 : 44,
    ingressStrandRadial: manyIngress ? 6 : 8,
    maxTotalSparks: isVeryHighDensity ? 1200 : isHighDensity ? 1500 : 2100,
  };
}

function tokenMatchesIdentExact(tokens, ident) {
  return Boolean(ident && tokens.some((tok) => tok === ident));
}

function tokenMatchesIdentLoose(tokens, ident) {
  return Boolean(ident && tokens.some((tok) => tok === ident || (tok.length >= 6 && ident.length >= 6 && (ident.includes(tok) || tok.includes(ident)))));
}

export function buildDynamicBranchModel(sources = {}) {
  const events = Array.isArray(sources.events) ? sources.events : [];
  const topoProviders = Array.isArray(sources.providers) ? sources.providers : [];
  const providerConnections = Array.isArray(sources.connections) ? sources.connections : [];
  const providerStats = sources.providerStats || {};
  const enabledBuiltInProviders = Array.isArray(sources.enabledBuiltInProviders) ? sources.enabledBuiltInProviders : [];
  const customNodes = Array.isArray(sources.customNodes) ? sources.customNodes : [];
  const combos = Array.isArray(sources.combos) ? sources.combos : [];
  const apiKeys = Array.isArray(sources.apiKeys) ? sources.apiKeys : [];
  const ingressSummary = sources.ingressSummary && typeof sources.ingressSummary === 'object' ? sources.ingressSummary : null;
  const providerActivity = sources.providerActivity && typeof sources.providerActivity === 'object' ? sources.providerActivity : null;

  // 1. Build Left-Side Ingress Roots ranked by real activity (scales to thousands of API keys)
  const ingressNodes = [];
  let totalKeysCount = 0;

  if (ingressSummary && Array.isArray(ingressSummary.topKeys) && ingressSummary.topKeys.length > 0) {
    totalKeysCount = Math.max(
      Number(ingressSummary.totalActiveKeys) || 0,
      Number(ingressSummary.totalKeys) || 0,
      ingressSummary.topKeys.length,
    );
    const activeTotal = Number(ingressSummary.totalActiveKeys) || totalKeysCount;
    const topSlice = ingressSummary.topKeys.slice(0, MAX_VISIBLE_INGRESS);
    topSlice.forEach((k, i) => {
      const label = String(k.name || k.keyPrefix || `Key ${i + 1}`).trim();
      ingressNodes.push({
        id: `key:${String(k.id || label).toLowerCase()}`,
        rawId: String(k.id || ''),
        label,
        matchTokens: [k.id, k.name, k.keyPrefix]
          .filter(Boolean)
          .map((v) => String(v).toLowerCase()),
        active: k.isActive !== false && k.isActive !== 0,
        count: Number(k.requests15m) || 0,
        errors: Number(k.errors15m) || 0,
        isOverflow: false,
      });
    });
    const overflowCount = Math.max(0, activeTotal - ingressNodes.length);
    if (overflowCount > 0) {
      ingressNodes.push({
        id: 'key:overflow',
        rawId: '',
        label: `+${overflowCount.toLocaleString()} keys`,
        matchTokens: [],
        active: true,
        count: 0,
        errors: 0,
        isOverflow: true,
        overflowCount,
        totalKeys: activeTotal,
      });
    }
    totalKeysCount = activeTotal;
  } else {
    const activeKeys = apiKeys.filter((k) => k && (k.isActive !== false && k.isActive !== 0 && k.status !== 'revoked'));
    const candidateKeys = activeKeys.length ? activeKeys : apiKeys;
    // Score keys by recent event activity so top-active keys win even without server summary
    const scoredKeys = candidateKeys.map((k, idx) => {
      const tokens = [k.id, k.name, k.keyPrefix, k.maskedKey]
        .filter(Boolean)
        .map((v) => String(v).toLowerCase());
      let hits = 0;
      for (const ev of events) {
        const ident = String(ev.clientIdentity || ev.apiKeyId || '').trim().toLowerCase();
        if (tokenMatchesIdentExact(tokens, ident) || tokenMatchesIdentLoose(tokens, ident)) {
          hits += 1;
        }
      }
      return { k, idx, hits, tokens };
    });
    scoredKeys.sort((a, b) => {
      if (b.hits !== a.hits) return b.hits - a.hits;
      return a.idx - b.idx;
    });

    const keysToShow = scoredKeys.slice(0, MAX_VISIBLE_INGRESS);
    keysToShow.forEach(({ k, tokens }, i) => {
      const label = String(k.name || k.label || k.keyPrefix || k.maskedKey || `Key ${i + 1}`).trim();
      ingressNodes.push({
        id: `key:${String(k.id || label).toLowerCase()}`,
        rawId: String(k.id || ''),
        label,
        matchTokens: tokens,
        active: k.isActive !== false && k.isActive !== 0 && k.status !== 'revoked',
        count: 0,
        errors: 0,
        isOverflow: false,
      });
    });

    totalKeysCount = Math.max(Number(sources.totalApiKeys) || 0, candidateKeys.length);
    const overflowCount = Math.max(0, totalKeysCount - ingressNodes.length);
    if (overflowCount > 0) {
      ingressNodes.push({
        id: 'key:overflow',
        rawId: '',
        label: `+${overflowCount.toLocaleString()} keys`,
        matchTokens: [],
        active: true,
        count: 0,
        errors: 0,
        isOverflow: true,
        overflowCount,
        totalKeys: totalKeysCount,
      });
    }
  }
  if (!ingressNodes.length) {
    ingressNodes.push({
      id: 'key:direct',
      rawId: '',
      label: 'Gateway Ingress',
      matchTokens: [],
      active: true,
      count: 0,
      errors: 0,
      isOverflow: false,
    });
  }

  // 2. Discover configured provider keys to decide Adaptive Expansion mode
  const configuredProviderKeys = new Set();
  enabledBuiltInProviders.forEach((pk) => {
    const clean = String(pk || '').trim().toLowerCase();
    if (clean) configuredProviderKeys.add(clean);
  });
  topoProviders.forEach((p) => {
    const pk = String(p.id || p.name || '').trim().toLowerCase();
    if (pk) configuredProviderKeys.add(pk);
  });
  Object.keys(providerStats).forEach((pk) => {
    if (pk) configuredProviderKeys.add(String(pk).trim().toLowerCase());
  });
  providerConnections.forEach((c) => {
    const pk = String(c.provider || '').trim().toLowerCase();
    if (pk) configuredProviderKeys.add(pk);
  });

  const expandAccounts = configuredProviderKeys.size <= 4 && providerConnections.length > configuredProviderKeys.size;
  const branchMap = new Map();

  // 3A. Account-Expanded Mode (when few providers have multiple real accounts/connections)
  if (expandAccounts) {
    const seenConnProviders = new Set();
    providerConnections.forEach((c, idx) => {
      const pk = String(c.provider || 'provider').trim().toLowerCase();
      seenConnProviders.add(pk);
      const isAct = c.isActive === 1 || c.isActive === true || c.isActive === '1';
      const ts = String(c.testStatus || '').toLowerCase();
      const hasConnErr = ts === 'error' || ts === 'failed' || Boolean(c.lastError);
      const accName = String(c.name || (c.email ? c.email.split('@')[0] : '') || `acc-${idx + 1}`).trim();
      const id = `acc:${pk}:${String(c.id || accName).toLowerCase()}`;
      branchMap.set(id, {
        id,
        entityType: 'account',
        connectionId: String(c.id || ''),
        providerKey: pk,
        providerLabel: `${window.zyProviderName?.(pk) || pk} · ${accName}`,
        shortProvider: window.zyProviderName?.(pk) || pk,
        model: c.email || 'Account connection',
        account: accName,
        strategy: 'Account pool',
        count: 0,
        errors: 0,
        lastStatus: hasConnErr ? 'Error' : isAct ? 'Active' : 'Paused',
        hasConfigError: hasConnErr,
        isDisabled: !isAct,
        latencySum: 0,
        latencyCount: 0,
        tokens: 0,
        latestEvent: null,
        isConfiguredOnly: true,
        activeAccounts: isAct ? 1 : 0,
        totalAccounts: 1,
      });
    });

    // Include any enabled built-in or topology provider that didn't have connection rows yet
    enabledBuiltInProviders.forEach((provId) => {
      const pk = String(provId || '').trim().toLowerCase();
      if (!pk || seenConnProviders.has(pk)) return;
      seenConnProviders.add(pk);
      const id = `prov:${pk}`;
      branchMap.set(id, {
        id,
        entityType: 'provider',
        connectionId: '',
        providerKey: pk,
        providerLabel: formatProviderDisplayName(pk),
        shortProvider: pk,
        model: 'Enabled built-in provider',
        account: '0 accounts',
        strategy: 'Built-in provider',
        count: 0,
        errors: 0,
        lastStatus: 'No account',
        hasConfigError: false,
        isDisabled: false,
        latencySum: 0,
        latencyCount: 0,
        tokens: 0,
        latestEvent: null,
        isConfiguredOnly: true,
        activeAccounts: 0,
        totalAccounts: 0,
      });
    });
    topoProviders.forEach((p) => {
      const pk = String(p.id || p.name || '').trim().toLowerCase();
      if (!pk || seenConnProviders.has(pk)) return;
      const id = `prov:${pk}`;
      branchMap.set(id, {
        id,
        entityType: 'provider',
        connectionId: '',
        providerKey: pk,
        providerLabel: String(p.name || p.id).split('(')[0].trim(),
        shortProvider: pk,
        model: 'Configured provider',
        account: `${Number(p.active) || 0}/${Number(p.total) || 0} active`,
        strategy: 'Provider route',
        count: 0,
        errors: 0,
        lastStatus: (Number(p.active) || 0) > 0 ? 'Ready' : 'Idle',
        hasConfigError: false,
        isDisabled: (Number(p.active) || 0) === 0,
        latencySum: 0,
        latencyCount: 0,
        tokens: 0,
        latestEvent: null,
        isConfiguredOnly: true,
        activeAccounts: Number(p.active) || 0,
        totalAccounts: Number(p.total) || 0,
      });
    });
  } else {
    // 3B. Provider-Level Mode (clean grouping when 5+ providers or 1 account per provider)
    const ensureProvider = (provId, label, activeCount, totalCount, isCustom = false) => {
      const pk = String(provId || label || '').trim().toLowerCase();
      if (!pk) return;
      const id = isCustom ? `node:${pk}` : `prov:${pk}`;
      const existing = branchMap.get(id) || branchMap.get(`prov:${pk}`);
      if (existing) {
        existing.activeAccounts = Math.max(existing.activeAccounts, Number(activeCount) || 0);
        existing.totalAccounts = Math.max(existing.totalAccounts, Number(totalCount) || 0);
        existing.isDisabled = existing.activeAccounts === 0 && existing.totalAccounts > 0;
        if (existing.activeAccounts > 0) existing.lastStatus = 'Ready';
        return;
      }
      const act = Number(activeCount) || 0;
      const tot = Number(totalCount) || 0;
      branchMap.set(id, {
        id,
        entityType: isCustom ? 'custom' : 'provider',
        connectionId: '',
        providerKey: pk,
        providerLabel: String(label || provId).split('(')[0].trim(),
        shortProvider: pk,
        model: isCustom ? 'Custom compatible node' : 'Configured provider',
        account: tot > 0 ? `${act}/${tot} active` : 'Ready',
        strategy: isCustom ? 'Custom node' : 'Provider route',
        count: 0,
        errors: 0,
        lastStatus: act > 0 || tot === 0 ? 'Ready' : 'Idle',
        hasConfigError: false,
        isDisabled: tot > 0 && act === 0,
        latencySum: 0,
        latencyCount: 0,
        tokens: 0,
        latestEvent: null,
        isConfiguredOnly: true,
        activeAccounts: act,
        totalAccounts: tot,
      });
    };

    enabledBuiltInProviders.forEach((provId) => {
      const pk = String(provId || '').trim().toLowerCase();
      if (!pk) return;
      ensureProvider(pk, formatProviderDisplayName(pk), 0, 0, false);
      const item = branchMap.get(`prov:${pk}`);
      if (item && item.totalAccounts === 0) {
        item.lastStatus = 'No account';
        item.model = 'Enabled built-in provider';
        item.strategy = 'Built-in provider';
      }
    });
    topoProviders.forEach((p) => ensureProvider(p.id || p.name, p.name || p.id, p.active, p.total, false));
    Object.entries(providerStats).forEach(([provId, st]) => {
      ensureProvider(provId, provId, st?.active || 0, st?.total || 0, false);
    });
    providerConnections.forEach((c) => {
      const act = (c.isActive === 1 || c.isActive === true || c.isActive === '1') ? 1 : 0;
      ensureProvider(c.provider, c.provider, act, 1, false);
    });
  }

  // Always include Custom Compatible Nodes
  customNodes.forEach((n) => {
    const pk = String(n.id || n.prefix || n.name || '').trim().toLowerCase();
    if (!pk) return;
    const id = `node:${pk}`;
    if (branchMap.has(id) || branchMap.has(`prov:${pk}`)) return;
    branchMap.set(id, {
      id,
      entityType: 'custom',
      connectionId: '',
      providerKey: pk,
      providerLabel: String(n.name || n.prefix || n.id).trim(),
      shortProvider: pk,
      model: n.prefix ? `Prefix: ${n.prefix}` : 'Custom endpoint',
      account: 'Custom node',
      strategy: 'Custom node',
      count: 0,
      errors: 0,
      lastStatus: 'Ready',
      hasConfigError: false,
      isDisabled: false,
      latencySum: 0,
      latencyCount: 0,
      tokens: 0,
      latestEvent: null,
      isConfiguredOnly: true,
      activeAccounts: 1,
      totalAccounts: 1,
    });
  });

  // Always include Real Combos (/api/combos) as permanent orchestration branches
  const comboByName = new Map();
  combos.forEach((c) => {
    if (!c?.name) return;
    const cname = String(c.name).trim();
    const ckey = cname.toLowerCase();
    comboByName.set(ckey, c);
    const models = Array.isArray(c.models) ? c.models : [];
    const id = `combo:${ckey}`;
    branchMap.set(id, {
      id,
      entityType: 'combo',
      connectionId: '',
      providerKey: ckey,
      providerLabel: cname,
      shortProvider: cname,
      model: models.length ? `${models.length} target models` : 'Orchestrated combo',
      account: c.strategy || 'fallback',
      strategy: c.strategy || 'fallback',
      count: 0,
      errors: 0,
      lastStatus: `${models.length || 1} targets`,
      hasConfigError: false,
      isDisabled: false,
      latencySum: 0,
      latencyCount: 0,
      tokens: 0,
      latestEvent: null,
      isConfiguredOnly: true,
      activeAccounts: models.length || 1,
      totalAccounts: models.length || 1,
      comboModels: models,
    });
  });

  // 4. Fold Real Recorded Requests ONTO the static branches (zero branch multiplication per model!)
  const branchList = [...branchMap.values()];
  const matchBranchForEvent = (ev) => {
    const provKey = String(ev.provider || ev.providerRaw || '').trim().toLowerCase();
    const modelKey = String(ev.model || '').trim().toLowerCase();
    const connId = String(ev.connectionId || '').trim().toLowerCase();
    const acc = String(ev.account || '').trim().toLowerCase();

    if (comboByName.has(modelKey)) {
      const cb = branchMap.get(`combo:${modelKey}`);
      if (cb) return cb;
    }
    if (expandAccounts) {
      const exactAcc = branchList.find((b) =>
        b.entityType === 'account'
        && ((connId && b.connectionId.toLowerCase() === connId)
          || (acc && b.providerKey === provKey && b.account.toLowerCase() === acc))
      );
      if (exactAcc) return exactAcc;
    }
    return branchList.find((b) => b.providerKey === provKey)
      || branchList.find((b) => b.providerLabel.toLowerCase() === provKey);
  };

  const overflowIngressNode = ingressNodes.find((n) => n.isOverflow) || null;
  const keyEventCounts = new Map();

  for (const ev of events) {
    // Match left-side API Key ingress counter (exact match first, then loose match, then overflow)
    const ident = String(ev.clientIdentity || ev.apiKeyId || '').trim().toLowerCase();
    const ingHit = (ident && (
      ingressNodes.find((n) => !n.isOverflow && tokenMatchesIdentExact(n.matchTokens, ident))
      || ingressNodes.find((n) => !n.isOverflow && tokenMatchesIdentLoose(n.matchTokens, ident))
    )) || overflowIngressNode || ingressNodes[0];
    if (ingHit) {
      keyEventCounts.set(ingHit.id, (keyEventCounts.get(ingHit.id) || 0) + 1);
    }

    let target = matchBranchForEvent(ev);
    if (!target) {
      const provRaw = String(ev.provider || ev.providerRaw || 'Gateway').trim();
      const pk = provRaw.toLowerCase();
      const id = `prov:${pk}`;
      target = {
        id,
        entityType: 'provider',
        connectionId: '',
        providerKey: pk,
        providerLabel: provRaw,
        shortProvider: pk,
        model: String(ev.model || 'Routed model'),
        account: ev.account || 'default',
        strategy: ev.strategy || 'Direct route',
        count: 0,
        errors: 0,
        lastStatus: String(ev.status || '200'),
        hasConfigError: false,
        isDisabled: false,
        latencySum: 0,
        latencyCount: 0,
        tokens: 0,
        latestEvent: ev,
        isConfiguredOnly: false,
        activeAccounts: 1,
        totalAccounts: 1,
      };
      branchMap.set(id, target);
      branchList.push(target);
    }

    target.count += 1;
    target.isConfiguredOnly = false;
    if (!target.latestEvent) target.latestEvent = ev;
    if (ev.model && target.entityType !== 'combo') target.model = String(ev.model);
    if (isErrorStatus(ev.status)) target.errors += 1;
    target.lastStatus = String(ev.status || target.lastStatus || '200');
    const ms = Number(ev.durationMs);
    if (Number.isFinite(ms) && ms > 0) {
      target.latencySum += ms;
      target.latencyCount += 1;
    }
    target.tokens += (Number(ev.promptTokens) || 0) + (Number(ev.completionTokens) || 0);
  }

  // Merge live event counts with 15m server ingress counts without double counting
  for (const n of ingressNodes) {
    const evHits = keyEventCounts.get(n.id) || 0;
    n.count = Math.max(n.count || 0, evHits);
  }

  // Fold server-side 15m provider activity so traffic-based capping reflects real volume beyond 40-event ring buffer
  if (providerActivity) {
    for (const [rawProv, act] of Object.entries(providerActivity)) {
      const pk = String(rawProv || '').trim().toLowerCase();
      if (!pk || !act) continue;
      const reqs = Number(act.requests15m) || 0;
      const errs = Number(act.errors15m) || 0;
      const toks = Number(act.tokens15m) || 0;
      if (reqs <= 0 && errs <= 0) continue;
      const matched = branchList.find((b) => b.providerKey === pk && b.entityType !== 'combo');
      if (matched) {
        matched.count = Math.max(matched.count, reqs);
        matched.errors = Math.max(matched.errors, errs);
        matched.tokens = Math.max(matched.tokens, toks);
        matched.isConfiguredOnly = false;
      }
    }
  }

  // Cap right-side branches to MAX_VISIBLE_BRANCHES (errors forced visible, then top traffic/active),
  // rolling any remainder into a single clickable "+N more routes" overflow filament.
  const allCandidates = [...branchMap.values()];
  const totalBranchCount = allCandidates.length;
  const typeWeight = (b) => {
    if (b.isOverflow) return 5;
    if (b.isDisabled) return 4;
    if (b.entityType === 'combo') return 2;
    if (b.entityType === 'custom') return 3;
    return 1;
  };
  const isErrorBranch = (b) => Boolean(b.hasConfigError || (b.errors > 0 && (b.errors >= b.count / 2 || isErrorStatus(b.lastStatus))));

  let visibleCandidates = allCandidates;
  let overflowBranch = null;
  let hiddenBranchesCount = 0;

  if (allCandidates.length > MAX_VISIBLE_BRANCHES) {
    const ranked = [...allCandidates].sort((a, b) => {
      const ea = isErrorBranch(a) ? 1 : 0;
      const eb = isErrorBranch(b) ? 1 : 0;
      if (eb !== ea) return eb - ea;
      if (b.count !== a.count) return b.count - a.count;
      if (b.errors !== a.errors) return b.errors - a.errors;
      const da = a.isDisabled ? 1 : 0;
      const db = b.isDisabled ? 1 : 0;
      if (da !== db) return da - db;
      if (b.activeAccounts !== a.activeAccounts) return b.activeAccounts - a.activeAccounts;
      const wa = typeWeight(a);
      const wb = typeWeight(b);
      if (wa !== wb) return wa - wb;
      return a.id.localeCompare(b.id);
    });

    visibleCandidates = ranked.slice(0, MAX_VISIBLE_BRANCHES);
    const hidden = ranked.slice(MAX_VISIBLE_BRANCHES);
    hiddenBranchesCount = hidden.length;

    const sumCount = hidden.reduce((s, item) => s + (Number(item.count) || 0), 0);
    const sumErrors = hidden.reduce((s, item) => s + (Number(item.errors) || 0), 0);
    const sumTokens = hidden.reduce((s, item) => s + (Number(item.tokens) || 0), 0);
    const sumActive = hidden.reduce((s, item) => s + (Number(item.activeAccounts) || 0), 0);
    const sumTotal = hidden.reduce((s, item) => s + (Number(item.totalAccounts) || 0), 0);

    overflowBranch = {
      id: 'overflow:branches',
      entityType: 'overflow',
      connectionId: '',
      providerKey: 'overflow',
      providerLabel: `+${hidden.length} more routes`,
      shortProvider: 'overflow',
      model: `${hidden.length} rolled-up routes`,
      account: sumTotal > 0 ? `${sumActive}/${sumTotal} active` : `${hidden.length} routes`,
      strategy: 'Aggregated overflow',
      count: sumCount,
      errors: sumErrors,
      lastStatus: sumErrors > 0 ? `${sumErrors} err` : (sumCount > 0 ? `${sumCount} req` : `${hidden.length} hidden`),
      hasConfigError: sumErrors > 0,
      isDisabled: sumCount === 0 && sumErrors === 0,
      latencySum: 0,
      latencyCount: 0,
      tokens: sumTokens,
      latestEvent: null,
      isConfiguredOnly: sumCount === 0,
      activeAccounts: sumActive,
      totalAccounts: sumTotal,
      isOverflow: true,
      visibleLimit: MAX_VISIBLE_BRANCHES,
      overflowBranches: hidden.map((item) => ({
        id: item.id,
        entityType: item.entityType,
        providerKey: item.providerKey,
        providerLabel: item.providerLabel,
        count: item.count,
        errors: item.errors,
        activeAccounts: item.activeAccounts,
        totalAccounts: item.totalAccounts,
        lastStatus: item.lastStatus,
      })),
    };
  }

  // Deterministic stable ordering on visible branches so filaments NEVER jump around on SSE ticks
  const sorted = [...visibleCandidates].sort((a, b) => {
    const wa = typeWeight(a);
    const wb = typeWeight(b);
    if (wa !== wb) return wa - wb;
    return a.id.localeCompare(b.id);
  });
  if (overflowBranch) {
    sorted.push(overflowBranch);
  }

  const totalReqs = Math.max(1, sorted.reduce((s, b) => s + b.count, 0));

  const branches = sorted.map((b, idx) => {
    const hasLiveErr = b.errors > 0 && (b.errors >= b.count / 2 || isErrorStatus(b.lastStatus));
    let kind = 'branch';
    if (b.isOverflow) kind = (b.errors > 0 ? 'pruned' : b.count > 0 ? 'branch' : 'standby');
    else if (b.isDisabled) kind = 'standby';
    else if (b.hasConfigError || hasLiveErr) kind = 'pruned';
    else if (b.entityType === 'combo') kind = 'failover';
    else if (idx === 0) kind = 'main';

    const avgMs = b.latencyCount ? b.latencySum / b.latencyCount : null;
    const shortStatus = (b.lastStatus === 'ok' || b.lastStatus === 'success') ? '200' : b.lastStatus;
    let meta;
    if (b.isOverflow) {
      meta = b.errors > 0
        ? `${b.errors} err · inspect`
        : b.count > 0
          ? `${b.count} req · inspect`
          : 'Inspect all';
    } else if (b.count > 0) {
      meta = `${b.count} req${avgMs ? ` · ${formatMs(avgMs)}` : ` · ${shortStatus}`}`;
    } else if (b.entityType === 'combo') {
      meta = `${b.comboModels?.length || 0} models · ${b.strategy}`;
    } else if (b.entityType === 'account') {
      meta = b.lastStatus;
    } else {
      meta = b.totalAccounts > 0 ? `${b.activeAccounts}/${b.totalAccounts} ready` : b.lastStatus;
    }

    return {
      ...b,
      kind,
      colors: BRANCH_PALETTES[kind],
      avgMs,
      sharePct: b.count ? Math.round((b.count / totalReqs) * 100) : 0,
      meta,
      strategyLabel: b.strategy || (
        kind === 'main' ? 'Sacred trunk'
          : kind === 'failover' ? 'Combo split'
            : kind === 'standby' ? 'Paused / idle'
              : 'Direct route'
      ),
    };
  });

  const nexusBranch = branches.find((b) => !b.isOverflow && (b.kind === 'failover' || b.kind === 'pruned')) || branches[0] || null;
  return {
    ingressNodes,
    branches,
    nexusBranch,
    expansionMode: expandAccounts ? 'accounts' : 'providers',
    totalCombos: combos.length,
    totalBranches: totalBranchCount,
    hiddenBranchesCount,
    totalKeys: totalKeysCount,
  };
}

// Left-side Ingress Curves (API Keys / Clients converging into Zyrouter Core -> Nexus)
function computeIngress3DCurve(node, idx, total) {
  const nexus = new THREE.Vector3(-1.35, 0.06, 0.0);
  if (total <= 1) {
    return [
      new THREE.Vector3(-8.2, -2.25, 0.52),
      new THREE.Vector3(-5.8, -1.25, 0.30),
      new THREE.Vector3(-3.6, -0.45, 0.14),
      nexus,
    ];
  }
  const norm = total === 1 ? 0 : (idx / (total - 1)) * 2 - 1; // -1 .. +1
  const startX = -8.2 - Math.abs(norm) * 0.55;
  const startY = norm * Math.min(3.0, 1.15 + total * 0.32);
  const startZ = Math.sin(idx * 2.3999) * 1.35;

  const mid1X = -5.6;
  const mid1Y = startY * 0.62 - 0.15;
  const mid1Z = startZ * 0.55;

  const mid2X = -3.35;
  const mid2Y = startY * 0.18 - 0.04;
  const mid2Z = startZ * 0.18;

  return [
    new THREE.Vector3(startX, startY, startZ),
    new THREE.Vector3(mid1X, mid1Y, mid1Z),
    new THREE.Vector3(mid2X, mid2Y, mid2Z),
    nexus,
  ];
}

// Right-side Stable Multiverse Spine Curves radiating from Temporal Nexus -> Providers/Accounts/Combos
function computeDynamic3DCurve(branch, idx, total) {
  if (idx === 0) {
    return [
      new THREE.Vector3(-1.35, 0.06, 0.0),
      new THREE.Vector3(1.1, 0.18, -0.06),
      new THREE.Vector3(4.2, 0.30, -0.16),
      new THREE.Vector3(7.6, 0.42, -0.26),
    ];
  }

  const branchIndex = idx - 1;
  const branchTotal = Math.max(1, total - 1);
  const peelSlot = branchIndex % Math.min(8, branchTotal);
  const peelT = (peelSlot / Math.max(1, Math.min(8, branchTotal))) * 0.38;

  const startX = -1.35 + peelT * 3.1;
  const startY = 0.06 + peelT * 0.14;
  const startZ = -peelT * 0.08;

  const side = branchIndex % 2 === 0 ? 1 : -1;
  const tier = Math.floor(branchIndex / 2);
  const maxTier = Math.max(1, Math.ceil(branchTotal / 2));
  const spreadScale = Math.min(1.5, 0.92 + maxTier * 0.16);

  const yNorm = (tier + 1) / (maxTier + 0.3);
  const endY = side * (1.05 + yNorm * 2.55 * spreadScale);

  const goldenAngle = branchIndex * 2.3999632;
  const zRadius = Math.min(3.1, 0.78 + tier * 0.38);
  const endZ = Math.sin(goldenAngle) * zRadius;

  const reachX = branch.kind === 'pruned'
    ? startX + 4.4 + (tier % 3) * 0.5
    : Math.min(7.8, startX + 5.8 + (tier % 3) * 0.72);

  const mid1X = startX + (reachX - startX) * 0.28;
  const mid2X = startX + (reachX - startX) * 0.66;
  const mid1Y = startY + (endY - startY) * (branch.kind === 'pruned' ? 0.56 : 0.36);
  const mid2Y = startY + (endY - startY) * (branch.kind === 'pruned' ? 0.96 : 0.84);
  const mid1Z = startZ + (endZ - startZ) * 0.32;
  const mid2Z = startZ + (endZ - startZ) * 0.76;

  return [
    new THREE.Vector3(startX, startY, startZ),
    new THREE.Vector3(mid1X, mid1Y, mid1Z),
    new THREE.Vector3(mid2X, mid2Y, mid2Z),
    new THREE.Vector3(reachX, endY, endZ),
  ];
}

// Build a helical twisted CatmullRomCurve3 braided around a parent spine curve
function buildHelicalStrandCurve(spineCurve, {
  segments = 48,
  baseSpread = 0.22,
  phase = 0,
  freq = 3.2,
  isMain = false,
  isPruned = false,
  radialScale = 1.0,
}) {
  const pts = [];
  for (let k = 0; k <= segments; k += 1) {
    const t = k / segments;
    const p = spineCurve.getPoint(t);
    const tangent = spineCurve.getTangent(t).normalize();
    const up = Math.abs(tangent.y) > 0.9 ? new THREE.Vector3(1, 0, 0) : new THREE.Vector3(0, 1, 0);
    const normal = new THREE.Vector3().crossVectors(tangent, up).normalize();
    const binormal = new THREE.Vector3().crossVectors(tangent, normal).normalize();

    // Sweeping wide fan at lower-left Origin Vortex, pinching tight at Nexus, fanning gently outward
    let env = Math.sin(Math.PI * t) * 0.82 + 0.16;
    if (isMain) {
      if (t < 0.28) env = 2.4 * Math.pow(1 - t / 0.28, 1.35) + 0.36;
      else if (t < 0.48) env = 0.32 + Math.abs(t - 0.38) * 1.4;
      else env = 0.42 + (t - 0.48) * 0.85;
    } else if (isPruned && t > 0.58) {
      env *= 1.0 + (t - 0.58) * 3.8;
    }

    const angle = t * Math.PI * freq + phase;
    const rad = baseSpread * env * radialScale;
    p.addScaledVector(normal, Math.cos(angle) * rad);
    p.addScaledVector(binormal, Math.sin(angle) * rad);
    pts.push(p);
  }
  return new THREE.CatmullRomCurve3(pts);
}

// Build an organic curling micro-tendril peeling off a parent curve into the obsidian void
function buildMicroTendrilCurve(parentCurve, startT, seed, sideSign = 1, isPruned = false) {
  const p0 = parentCurve.getPoint(startT);
  const tang = parentCurve.getTangent(startT).normalize();
  const up = Math.abs(tang.y) > 0.85 ? new THREE.Vector3(1, 0, 0) : new THREE.Vector3(0, 1, 0);
  const n1 = new THREE.Vector3().crossVectors(tang, up).normalize();
  const n2 = new THREE.Vector3().crossVectors(tang, n1).normalize();

  const theta = seed * 2.3999;
  const dir = n1.clone().multiplyScalar(Math.cos(theta) * sideSign)
    .addScaledVector(n2, Math.sin(theta) * 0.85)
    .normalize();

  const len = isPruned ? 0.9 + (seed % 3) * 0.32 : 1.35 + (seed % 4) * 0.48;
  const curl = isPruned ? 0.72 : 0.95;

  const p1 = p0.clone()
    .addScaledVector(tang, len * 0.38)
    .addScaledVector(dir, len * 0.28);
  const p2 = p0.clone()
    .addScaledVector(tang, len * 0.74)
    .addScaledVector(dir, len * (0.68 * curl))
    .addScaledVector(n2, Math.cos(seed * 4.1) * 0.32);
  const p3 = p0.clone()
    .addScaledVector(tang, len * (isPruned ? 0.92 : 1.12))
    .addScaledVector(dir, len * (0.98 * curl))
    .addScaledVector(n2, Math.sin(seed * 3.3) * 0.48);

  return new THREE.CatmullRomCurve3([p0, p1, p2, p3]);
}

class ThreeMultiverseTimeline {
  constructor(canvas, overlayEl, options = {}) {
    this.canvas = canvas;
    this.overlayEl = overlayEl;
    this.hudRateEl = options.hudRateEl || null;
    this.onSelectBranch = options.onSelectBranch || null;
    this.onSelectIngress = options.onSelectIngress || null;

    this.destroyed = false;
    this.isInViewport = true;
    this._tagFrameCounter = 0;
    this._tagsDirty = true;
    this.rafId = null;
    this.lastTime = performance.now();
    this.filter = 'all';
    this.selectedId = '';
    this.autoDrift = true;

    this.scene = new THREE.Scene();
    this.camera = new THREE.PerspectiveCamera(40, 16 / 9, 0.1, 220);
    this.defaultTarget = new THREE.Vector3(0.2, 0.02, 0.0);

    this.spherical = { theta: 0.04, phi: Math.PI / 2 - 0.05, radius: 10.6 };
    this.targetSpherical = { ...this.spherical };
    this.lookTarget = this.defaultTarget.clone();
    this.desiredLookTarget = this.defaultTarget.clone();

    this.renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: true,
      alpha: true,
      powerPreference: 'high-performance',
    });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    this.renderer.toneMapping = THREE.ACESFilmicToneMapping;
    this.renderer.toneMappingExposure = 0.84;

    this.rootGroup = new THREE.Group();
    this.backdropGroup = new THREE.Group();
    this.filamentsGroup = new THREE.Group();
    this.sparksGroup = new THREE.Group();
    this.photonsGroup = new THREE.Group();
    this.rootGroup.add(this.backdropGroup, this.filamentsGroup, this.sparksGroup, this.photonsGroup);
    this.scene.add(this.rootGroup);

    this.glowTex = createGlowSpriteTexture('255,255,255', '214,230,255', '120,152,255');
    this.warmGlowTex = createGlowSpriteTexture('255,252,240', '253,222,148', '212,142,58');
    this.violetGlowTex = createGlowSpriteTexture('255,248,255', '216,188,255', '132,102,240');

    this.ingressNodes = [];
    this.ingressVisuals = [];
    this.branches = [];
    this.branchVisuals = [];
    this.lastStructureKey = '';
    this.expansionMode = 'providers';
    this.totalBranches = 0;
    this.totalKeys = 0;
    this.ribbonMaterials = [];
    this.cosmosStarMaterials = [];
    this.sparkMaterial = null;
    this.nexusBranch = null;
    this.photons = [];
    this.nexusCoreSprite = null;
    this.nexusHaloSprite = null;
    this.originFlareSprite = null;
    this.nexusRing = null;
    this.milkyWayBandGroup = null;
    this.galaxies = [];
    this.planets = [];

    this.isDragging = false;
    this.isPanning = false;
    this.lastPointer = { x: 0, y: 0 };

    this._buildObsidianBackdrop();
    this._bindInteractions();
    this._handleResize();

    this._resizeObserver = typeof ResizeObserver === 'function'
      ? new ResizeObserver(() => this._handleResize())
      : null;
    this._resizeObserver?.observe(canvas.parentElement || canvas);

    this._intersectionObserver = typeof IntersectionObserver === 'function'
      ? new IntersectionObserver((entries) => {
        const entry = entries[entries.length - 1];
        if (!entry) return;
        this.isInViewport = entry.isIntersecting;
        if (this.isInViewport) {
          this.lastTime = performance.now();
          this._tagsDirty = true;
        }
      }, { threshold: 0.01 })
      : null;
    this._intersectionObserver?.observe(canvas.parentElement || canvas);

    this._loop(performance.now());
  }

  _createCosmosStarMaterial() {
    const mat = new THREE.ShaderMaterial({
      vertexShader: COSMOS_STAR_VERT,
      fragmentShader: COSMOS_STAR_FRAG,
      uniforms: {
        uTime: { value: 0 },
        uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, 2) },
        uReducedMotion: { value: prefersReducedMotion() ? 1.0 : 0.0 },
      },
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });
    this.cosmosStarMaterials.push(mat);
    return mat;
  }

  _buildSpiralGalaxy({
    starCount = 2800,
    arms = 2,
    radius = 5.6,
    spin = 3.2,
    randomness = 0.42,
    thickness = 0.42,
    coreColor = 0xf5dca8,
    midColor = 0x8cb4ff,
    outerColor = 0x5d52b8,
    coreOpacity = 0.38,
    coreScale = 3.4,
    starAlpha = 0.90,
    nebulaClouds = 18,
  }) {
    const group = new THREE.Group();
    const spinGroup = new THREE.Group();
    group.add(spinGroup);

    const positions = new Float32Array(starCount * 3);
    const colors = new Float32Array(starCount * 3);
    const sizes = new Float32Array(starCount);
    const phases = new Float32Array(starCount);
    const opacities = new Float32Array(starCount);

    const cCore = new THREE.Color(coreColor);
    const cMid = new THREE.Color(midColor);
    const cOuter = new THREE.Color(outerColor);
    const tmpCol = new THREE.Color();

    for (let i = 0; i < starCount; i += 1) {
      const rNorm = Math.pow(Math.random(), 1.48);
      const r = rNorm * radius;
      const armAngle = ((i % arms) / arms) * Math.PI * 2;
      const spinAngle = r * (spin / radius) * 2.4;

      const spread = (0.12 + rNorm * randomness) * radius * 0.24;
      const rx = (Math.random() - 0.5) * 2 * spread * Math.pow(Math.random(), 1.5);
      const ry = (Math.random() - 0.5) * 2 * thickness * (1.0 - rNorm * 0.62);
      const rz = (Math.random() - 0.5) * 2 * spread * Math.pow(Math.random(), 1.5);

      const angle = armAngle + spinAngle;
      positions[i * 3] = Math.cos(angle) * r + rx;
      positions[i * 3 + 1] = ry;
      positions[i * 3 + 2] = Math.sin(angle) * r + rz;

      if (rNorm < 0.36) {
        tmpCol.copy(cCore).lerp(cMid, rNorm / 0.36);
      } else {
        tmpCol.copy(cMid).lerp(cOuter, (rNorm - 0.36) / 0.64);
      }
      const shade = 0.72 + Math.random() * 0.28;
      colors[i * 3] = tmpCol.r * shade;
      colors[i * 3 + 1] = tmpCol.g * shade;
      colors[i * 3 + 2] = tmpCol.b * shade;

      const isCluster = i % 37 === 0;
      sizes[i] = isCluster
        ? (0.14 + Math.random() * 0.06)
        : (0.065 + Math.random() * 0.085) * (1.15 - rNorm * 0.38);
      phases[i] = Math.random() * Math.PI * 2;
      opacities[i] = starAlpha * (0.48 + (1.0 - rNorm) * 0.52) * (0.65 + Math.random() * 0.35);
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    geo.setAttribute('aColor', new THREE.BufferAttribute(colors, 3));
    geo.setAttribute('aSize', new THREE.BufferAttribute(sizes, 1));
    geo.setAttribute('aPhase', new THREE.BufferAttribute(phases, 1));
    geo.setAttribute('aOpacity', new THREE.BufferAttribute(opacities, 1));

    spinGroup.add(new THREE.Points(geo, this._createCosmosStarMaterial()));

    // Soft spiral nebula dust clouds embedded along the spiral arms so the galaxy silhouette reads unmistakably
    for (let c = 0; c < nebulaClouds; c += 1) {
      const armIdx = c % arms;
      const frac = 0.18 + (Math.floor(c / arms) / Math.max(1, Math.ceil(nebulaClouds / arms))) * 0.74;
      const r = frac * radius;
      const angle = (armIdx / arms) * Math.PI * 2 + r * (spin / radius) * 2.4;
      const puffMat = new THREE.SpriteMaterial({
        map: c % 2 === 0 ? this.violetGlowTex : this.glowTex,
        color: frac < 0.42 ? midColor : outerColor,
        transparent: true,
        opacity: 0.13 * (1.1 - frac * 0.55),
        blending: THREE.AdditiveBlending,
        depthWrite: false,
      });
      const puff = new THREE.Sprite(puffMat);
      puff.position.set(Math.cos(angle) * r, 0, Math.sin(angle) * r);
      const sc = radius * (0.34 - frac * 0.12);
      puff.scale.set(sc, sc * 0.65, 1);
      spinGroup.add(puff);
    }

    // Warm-pearl galactic bulge core
    const bulgeMat = new THREE.SpriteMaterial({
      map: this.warmGlowTex,
      color: coreColor,
      transparent: true,
      opacity: coreOpacity,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const bulge = new THREE.Sprite(bulgeMat);
    bulge.scale.set(coreScale, coreScale * 0.56, 1);
    group.add(bulge);

    return group;
  }

  _build360MilkyWayBand() {
    const group = new THREE.Group();
    const count = 3400;
    const positions = new Float32Array(count * 3);
    const colors = new Float32Array(count * 3);
    const sizes = new Float32Array(count);
    const phases = new Float32Array(count);
    const opacities = new Float32Array(count);

    const cCore = new THREE.Color(0xf4d7a4);
    const cMid = new THREE.Color(0x88b2ff);
    const cOuter = new THREE.Color(0x6c5bd4);
    const tmpCol = new THREE.Color();

    for (let i = 0; i < count; i += 1) {
      const lon = Math.random() * Math.PI * 2;
      // Gaussian-like vertical concentration along the galactic equator wrapping 360 deg
      const u1 = Math.random() + Math.random() + Math.random() - 1.5;
      const lat = u1 * 0.24;
      const r = 34 + Math.random() * 7;

      const cosLat = Math.cos(lat);
      positions[i * 3] = r * cosLat * Math.cos(lon);
      positions[i * 3 + 1] = r * Math.sin(lat);
      positions[i * 3 + 2] = r * cosLat * Math.sin(lon);

      const coreBand = Math.exp(-Math.pow(lat / 0.14, 2));
      const warmPocket = 0.5 + 0.5 * Math.sin(lon * 2.0 + 0.9);
      tmpCol.copy(cOuter).lerp(cMid, coreBand).lerp(cCore, coreBand * warmPocket * 0.52);
      const lum = 0.62 + Math.random() * 0.38;
      colors[i * 3] = tmpCol.r * lum;
      colors[i * 3 + 1] = tmpCol.g * lum;
      colors[i * 3 + 2] = tmpCol.b * lum;

      sizes[i] = (0.065 + Math.random() * 0.095) * (0.75 + coreBand * 0.5);
      phases[i] = Math.random() * Math.PI * 2;
      opacities[i] = (0.34 + coreBand * 0.52) * (0.65 + Math.random() * 0.35);
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    geo.setAttribute('aColor', new THREE.BufferAttribute(colors, 3));
    geo.setAttribute('aSize', new THREE.BufferAttribute(sizes, 1));
    geo.setAttribute('aPhase', new THREE.BufferAttribute(phases, 1));
    geo.setAttribute('aOpacity', new THREE.BufferAttribute(opacities, 1));
    group.add(new THREE.Points(geo, this._createCosmosStarMaterial()));

    // 44 soft nebula dust clouds distributed smoothly around the full 360-degree galactic equator
    const cloudCount = 44;
    for (let c = 0; c < cloudCount; c += 1) {
      const lon = (c / cloudCount) * Math.PI * 2;
      const lat = Math.sin(c * 2.7) * 0.09;
      const r = 36.5 + (c % 3) * 1.4;
      const isWarm = c % 4 === 0;
      const puffMat = new THREE.SpriteMaterial({
        map: isWarm ? this.warmGlowTex : (c % 2 === 0 ? this.violetGlowTex : this.glowTex),
        color: isWarm ? 0xd8b482 : (c % 2 === 0 ? 0x5d4eb5 : 0x5e88df),
        transparent: true,
        opacity: isWarm ? 0.11 : 0.095,
        blending: THREE.AdditiveBlending,
        depthWrite: false,
      });
      const puff = new THREE.Sprite(puffMat);
      puff.position.set(
        r * Math.cos(lat) * Math.cos(lon),
        r * Math.sin(lat),
        r * Math.cos(lat) * Math.sin(lon)
      );
      const sc = 9.5 + (c % 3) * 2.4;
      puff.scale.set(sc, sc * 0.58, 1);
      group.add(puff);
    }

    // Tilt the 360-degree Milky Way band across the obsidian sky
    group.rotation.set(0.46, 0.2, 0.34);
    return group;
  }

  _buildObsidianPlanet({
    position,
    radius = 1.2,
    darkColor = 0x05070e,
    litColor = 0x3a548c,
    rimColor = 0xa6cbff,
    bandScale = 16.0,
    tiltZ = 0.28,
    spinSpeed = 0.05,
    ring = null,
  }) {
    const group = new THREE.Group();
    group.position.set(position[0], position[1], position[2]);

    // Light radiates outward from the Sacred Timeline Nexus at the center of the universe
    const lightDir = new THREE.Vector3(-position[0], -position[1] + 2.2, -position[2]).normalize();

    const sphereGeo = new THREE.SphereGeometry(radius, 40, 32);
    const sphereMat = new THREE.ShaderMaterial({
      vertexShader: PLANET_VERT,
      fragmentShader: PLANET_FRAG,
      uniforms: {
        uDarkColor: { value: new THREE.Color(darkColor) },
        uLitColor: { value: new THREE.Color(litColor) },
        uRimColor: { value: new THREE.Color(rimColor) },
        uLightDir: { value: lightDir },
        uBandScale: { value: bandScale },
      },
    });
    const sphereMesh = new THREE.Mesh(sphereGeo, sphereMat);
    sphereMesh.rotation.z = tiltZ;
    group.add(sphereMesh);

    if (ring) {
      const innerR = radius * (ring.innerMul || 1.28);
      const outerR = radius * (ring.outerMul || 2.22);
      const ringGeo = new THREE.RingGeometry(innerR, outerR, 72, 1);
      const ringMat = new THREE.ShaderMaterial({
        vertexShader: RING_VERT,
        fragmentShader: RING_FRAG,
        uniforms: {
          uInnerRadius: { value: innerR },
          uOuterRadius: { value: outerR },
          uColorInner: { value: new THREE.Color(ring.innerColor || 0xe0cfa8) },
          uColorOuter: { value: new THREE.Color(ring.outerColor || 0x7a9ce6) },
          uLightDir: { value: lightDir },
        },
        transparent: true,
        depthWrite: false,
        side: THREE.DoubleSide,
      });
      const ringMesh = new THREE.Mesh(ringGeo, ringMat);
      ringMesh.rotation.set(ring.rotX ?? 1.2, ring.rotY ?? -0.2, ring.rotZ ?? 0.35);
      group.add(ringMesh);
    }

    this.backdropGroup.add(group);
    this.planets.push({ mesh: sphereMesh, spinSpeed });
    return group;
  }

  _buildObsidianBackdrop() {
    this.cosmosStarMaterials = [];
    this.galaxies = [];
    this.planets = [];

    // 1. Full 360-Degree Spherical Starfield Dome (3,800 crisp stars surrounding every angle)
    const starCount = 3800;
    const positions = new Float32Array(starCount * 3);
    const colors = new Float32Array(starCount * 3);
    const sizes = new Float32Array(starCount);
    const phases = new Float32Array(starCount);
    const opacities = new Float32Array(starCount);

    const cIce = new THREE.Color(0xdbeaff);
    const cSilver = new THREE.Color(0xf0f4ff);
    const cGold = new THREE.Color(0xffe5b8);
    const cViolet = new THREE.Color(0xc4b5fd);

    for (let i = 0; i < starCount; i += 1) {
      // Uniform distribution over full 360-degree celestial sphere (r = 24 .. 54)
      const u = Math.random();
      const v = Math.random();
      const theta = u * Math.PI * 2;
      const phi = Math.acos(2 * v - 1);
      const r = 24 + Math.random() * 30;

      const sinPhi = Math.sin(phi);
      positions[i * 3] = r * sinPhi * Math.cos(theta);
      positions[i * 3 + 1] = r * Math.cos(phi);
      positions[i * 3 + 2] = r * sinPhi * Math.sin(theta);

      const c = i % 8 === 0 ? cGold : i % 5 === 0 ? cViolet : i % 2 === 0 ? cIce : cSilver;
      const lum = 0.68 + Math.random() * 0.32;
      colors[i * 3] = c.r * lum;
      colors[i * 3 + 1] = c.g * lum;
      colors[i * 3 + 2] = c.b * lum;

      const isHero = i % 24 === 0;
      const isMedium = i % 5 === 0;
      sizes[i] = isHero
        ? (0.20 + Math.random() * 0.12)
        : isMedium
          ? (0.11 + Math.random() * 0.055)
          : (0.07 + Math.random() * 0.05);
      phases[i] = Math.random() * Math.PI * 2;
      opacities[i] = isHero ? (0.88 + Math.random() * 0.12) : isMedium ? (0.74 + Math.random() * 0.22) : (0.52 + Math.random() * 0.36);
    }

    const starGeo = new THREE.BufferGeometry();
    starGeo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    starGeo.setAttribute('aColor', new THREE.BufferAttribute(colors, 3));
    starGeo.setAttribute('aSize', new THREE.BufferAttribute(sizes, 1));
    starGeo.setAttribute('aPhase', new THREE.BufferAttribute(phases, 1));
    starGeo.setAttribute('aOpacity', new THREE.BufferAttribute(opacities, 1));

    this.starPoints = new THREE.Points(starGeo, this._createCosmosStarMaterial());
    this.backdropGroup.add(this.starPoints);

    // 2. Full 360-Degree Bima Sakti (Milky Way) Galactic Band wrapping all around the sky
    this.milkyWayBandGroup = this._build360MilkyWayBand();
    this.backdropGroup.add(this.milkyWayBandGroup);

    // 3. Four Spiral Galaxies placed across all 360-degree quadrants
    const addGalaxy = (cfg, pos, rot, spinSpeed) => {
      const g = this._buildSpiralGalaxy(cfg);
      g.position.set(pos[0], pos[1], pos[2]);
      g.rotation.set(rot[0], rot[1], rot[2]);
      this.backdropGroup.add(g);
      this.galaxies.push({ group: g, spinSpeed });
    };

    // Quadrant 1 (Front-Right): Andromeda (M31)
    addGalaxy({
      starCount: 2600,
      arms: 2,
      radius: 6.2,
      spin: 4.8,
      randomness: 0.32,
      thickness: 0.26,
      coreColor: 0xffe4b5,
      midColor: 0x94bbff,
      outerColor: 0x6254bd,
      coreOpacity: 0.44,
      coreScale: 3.8,
      starAlpha: 0.92,
      nebulaClouds: 18,
    }, [11.2, 4.8, -20.0], [1.22, 0.28, -0.50], -0.018);

    // Quadrant 2 (Front-Left): Bima Sakti Core Spiral
    addGalaxy({
      starCount: 2800,
      arms: 4,
      radius: 8.6,
      spin: 3.9,
      randomness: 0.44,
      thickness: 0.48,
      coreColor: 0xf4d6a4,
      midColor: 0x82abff,
      outerColor: 0x5448a8,
      coreOpacity: 0.34,
      coreScale: 5.2,
      starAlpha: 0.88,
      nebulaClouds: 20,
    }, [-11.5, -2.4, -19.5], [1.14, -0.24, 0.42], 0.014);

    // Quadrant 3 (Back-Left — visible when orbiting 180°): Triangulum (M33)
    addGalaxy({
      starCount: 2200,
      arms: 3,
      radius: 6.8,
      spin: 4.1,
      randomness: 0.38,
      thickness: 0.32,
      coreColor: 0xdff4ff,
      midColor: 0x76c7e8,
      outerColor: 0x6852c4,
      coreOpacity: 0.38,
      coreScale: 3.8,
      starAlpha: 0.90,
      nebulaClouds: 16,
    }, [-12.5, 4.4, 19.5], [1.18, 0.34, 0.48], 0.016);

    // Quadrant 4 (Back-Right — visible when orbiting 90°–200°): Sombrero (M104)
    addGalaxy({
      starCount: 1900,
      arms: 2,
      radius: 6.4,
      spin: 5.2,
      randomness: 0.28,
      thickness: 0.22,
      coreColor: 0xffe0a8,
      midColor: 0xd9a86c,
      outerColor: 0x585ca8,
      coreOpacity: 0.42,
      coreScale: 4.0,
      starAlpha: 0.88,
      nebulaClouds: 14,
    }, [14.2, -3.5, 18.2], [1.38, -0.32, -0.28], -0.015);

    // 4. Four Obsidian Crescent Planets placed cleanly around all 360-degree quadrants
    // Front-Right: Sapphire Ringed Ice Giant
    this._buildObsidianPlanet({
      position: [7.8, -3.2, -13.0],
      radius: 1.32,
      darkColor: 0x05070e,
      litColor: 0x3a548c,
      rimColor: 0xa6cbff,
      bandScale: 18.0,
      tiltZ: 0.34,
      spinSpeed: 0.06,
      ring: { innerMul: 1.28, outerMul: 2.22, innerColor: 0xe0cfa8, outerColor: 0x7a9ce6, rotX: 1.20, rotY: -0.20, rotZ: 0.36 },
    });

    // Front-Left: Violet Obsidian Moon
    this._buildObsidianPlanet({
      position: [-8.4, 3.6, -14.2],
      radius: 0.72,
      darkColor: 0x05060c,
      litColor: 0x453a72,
      rimColor: 0xc9b8ff,
      bandScale: 9.0,
      tiltZ: -0.22,
      spinSpeed: 0.04,
    });

    // Back-Left: Amber-Obsidian Ringed Gas Giant
    this._buildObsidianPlanet({
      position: [-9.4, -3.5, 13.8],
      radius: 1.24,
      darkColor: 0x060509,
      litColor: 0x6e4e32,
      rimColor: 0xf4cf94,
      bandScale: 15.0,
      tiltZ: -0.30,
      spinSpeed: -0.05,
      ring: { innerMul: 1.32, outerMul: 2.15, innerColor: 0xf0d2a2, outerColor: 0x996d48, rotX: 1.15, rotY: 0.25, rotZ: -0.32 },
    });

    // Back-Right: Glacial Silver Exoplanet
    this._buildObsidianPlanet({
      position: [9.6, 4.2, 14.6],
      radius: 0.82,
      darkColor: 0x04070d,
      litColor: 0x32526e,
      rimColor: 0x9be2ff,
      bandScale: 11.0,
      tiltZ: 0.18,
      spinSpeed: 0.045,
    });

    // 5. Lower-left Temporal Origin Convergence Glow (moody obsidian-indigo depth, no white blowout)
    const originMat = new THREE.SpriteMaterial({
      map: this.violetGlowTex,
      color: 0x5c74c2,
      transparent: true,
      opacity: 0.24,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    this.originFlareSprite = new THREE.Sprite(originMat);
    this.originFlareSprite.position.set(-6.5, -1.95, 0.15);
    this.originFlareSprite.scale.set(5.4, 3.5, 1);
    this.backdropGroup.add(this.originFlareSprite);

    // Subtle pearlescent pinpoint inside the Origin Convergence
    const originCoreMat = new THREE.SpriteMaterial({
      map: this.glowTex,
      color: 0x9bb8ff,
      transparent: true,
      opacity: 0.22,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const originCore = new THREE.Sprite(originCoreMat);
    originCore.position.set(-6.15, -1.82, 0.25);
    originCore.scale.set(2.1, 1.4, 1);
    this.backdropGroup.add(originCore);
  }

  _bindInteractions() {
    const el = this.canvas;
    const onDown = (e) => {
      this.isDragging = true;
      this.isPanning = e.button === 2 || e.shiftKey;
      this.autoDrift = false;
      this.lastPointer = { x: e.clientX, y: e.clientY };
      el.setPointerCapture?.(e.pointerId);
    };
    const onMove = (e) => {
      if (!this.isDragging) return;
      const dx = e.clientX - this.lastPointer.x;
      const dy = e.clientY - this.lastPointer.y;
      this.lastPointer = { x: e.clientX, y: e.clientY };
      if (this.isPanning) {
        const panScale = this.targetSpherical.radius * 0.0016;
        this.desiredLookTarget.x = Math.max(-6, Math.min(6, this.desiredLookTarget.x - dx * panScale));
        this.desiredLookTarget.y = Math.max(-4, Math.min(4, this.desiredLookTarget.y + dy * panScale));
      } else {
        this.targetSpherical.theta -= dx * 0.0046;
        this.targetSpherical.phi = Math.max(0.45, Math.min(Math.PI - 0.45, this.targetSpherical.phi - dy * 0.0042));
      }
      this._tagsDirty = true;
    };
    const onUp = (e) => {
      this.isDragging = false;
      this.isPanning = false;
      this._tagsDirty = true;
      el.releasePointerCapture?.(e.pointerId);
    };
    const onWheel = (e) => {
      e.preventDefault();
      this.autoDrift = false;
      this.targetSpherical.radius = Math.max(4.8, Math.min(20.5, this.targetSpherical.radius + e.deltaY * 0.0065));
      this._tagsDirty = true;
    };
    const onContext = (e) => e.preventDefault();

    el.addEventListener('pointerdown', onDown);
    el.addEventListener('pointermove', onMove);
    el.addEventListener('pointerup', onUp);
    el.addEventListener('pointercancel', onUp);
    el.addEventListener('wheel', onWheel, { passive: false });
    el.addEventListener('contextmenu', onContext);

    this._unbind = () => {
      el.removeEventListener('pointerdown', onDown);
      el.removeEventListener('pointermove', onMove);
      el.removeEventListener('pointerup', onUp);
      el.removeEventListener('pointercancel', onUp);
      el.removeEventListener('wheel', onWheel);
      el.removeEventListener('contextmenu', onContext);
    };
  }

  _handleResize() {
    if (this.destroyed) return;
    const parent = this.canvas.parentElement;
    const w = Math.max(320, parent ? parent.clientWidth : 960);
    const h = Math.max(360, parent ? parent.clientHeight : 600);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    const pr = Math.min(window.devicePixelRatio || 1, 2);
    this.renderer.setPixelRatio(pr);
    this.renderer.setSize(w, h, false);
    if (this.sparkMaterial) {
      this.sparkMaterial.uniforms.uPixelRatio.value = pr;
    }
    for (let i = 0; i < this.cosmosStarMaterials.length; i += 1) {
      this.cosmosStarMaterials[i].uniforms.uPixelRatio.value = pr;
    }
    this._tagsDirty = true;
  }

  _clearGroup(group) {
    while (group.children.length > 0) {
      const ch = group.children.pop();
      if (ch.children && ch.children.length > 0) {
        this._clearGroup(ch);
      }
      ch.geometry?.dispose?.();
      if (Array.isArray(ch.material)) ch.material.forEach((m) => m.dispose?.());
      else ch.material?.dispose?.();
    }
  }

  _matchesFilter(b) {
    if (this.filter === 'all') return true;
    if (this.filter === 'failover') return b.kind === 'failover' || b.kind === 'pruned';
    if (this.filter === 'pruned') return b.kind === 'pruned';
    return true;
  }

  setData(sources = {}, selectedEvent = null) {
    const {
      ingressNodes,
      branches,
      nexusBranch,
      expansionMode,
      totalBranches,
      hiddenBranchesCount,
      totalKeys,
    } = buildDynamicBranchModel(sources);
    this.ingressNodes = ingressNodes;
    this.branches = branches;
    this.nexusBranch = nexusBranch;
    this.expansionMode = expansionMode;
    this.totalBranches = totalBranches || branches.length;
    this.totalKeys = totalKeys || ingressNodes.length;

    if (selectedEvent) {
      const provKey = String(selectedEvent.provider || selectedEvent.providerRaw || 'Gateway').trim().toLowerCase();
      const modelKey = String(selectedEvent.model || 'Routed model').trim().toLowerCase();
      const connId = String(selectedEvent.connectionId || '').trim().toLowerCase();
      const hit = branches.find((b) => connId && b.connectionId && b.connectionId.toLowerCase() === connId)
        || branches.find((b) => b.entityType === 'combo' && b.providerKey === modelKey)
        || branches.find((b) => b.providerKey === provKey);
      if (hit) this.selectedId = hit.id;
    }
    if (!this.selectedId || !branches.some((b) => b.id === this.selectedId)) {
      this.selectedId = branches[0]?.id || '';
    }

    const maxSideCount = Math.max(branches.length, ingressNodes.length);
    const countBoost = Math.max(0, maxSideCount - 6) * 0.34;
    const idealRadius = Math.min(16.5, 10.6 + countBoost);
    if (this.autoDrift) {
      this.targetSpherical.radius = idealRadius;
    }

    // Keep the 3D tree geometry STATIC unless real infrastructure structure actually changes!
    // Incoming requests update live counters & fire photons smoothly without tearing down the scene.
    const structureKey = `${ingressNodes.map((n) => n.id).join(',')}||${branches.map((b) => `${b.id}:${b.kind}`).join(',')}`;
    if (structureKey !== this.lastStructureKey || this.branchVisuals.length !== branches.length) {
      this.lastStructureKey = structureKey;
      this._rebuild3DMultiverse();
    } else {
      for (let i = 0; i < this.branchVisuals.length; i += 1) {
        this.branchVisuals[i].branch = branches[i];
      }
      for (let i = 0; i < this.ingressVisuals.length; i += 1) {
        this.ingressVisuals[i].node = ingressNodes[i];
      }
      this._applyHighlightState();
    }

    if (this.hudRateEl) {
      const evCount = Array.isArray(sources.events) ? sources.events.length : 0;
      const modeTag = expansionMode === 'accounts' ? 'accounts' : 'routes';
      const keyLabel = this.totalKeys > MAX_VISIBLE_INGRESS
        ? `${this.totalKeys.toLocaleString()} keys (top ${MAX_VISIBLE_INGRESS})`
        : `${ingressNodes.length} ingress`;
      const routeLabel = hiddenBranchesCount > 0
        ? `${this.totalBranches} ${modeTag} (top ${MAX_VISIBLE_BRANCHES})`
        : `${branches.length} ${modeTag}`;
      this.hudRateEl.textContent = `${evCount} req · ${keyLabel} → ${routeLabel}`;
    }

    this._tagsDirty = true;
    this._renderOverlayTags();
  }

  _rebuild3DMultiverse() {
    this._clearGroup(this.filamentsGroup);
    this._clearGroup(this.sparksGroup);
    this._clearGroup(this.photonsGroup);
    this.ingressVisuals = [];
    this.branchVisuals = [];
    this.ribbonMaterials = [];
    this.sparkMaterial = null;
    this.photons = [];

    if (!this.branches.length && !this.ingressNodes.length) return;

    const total = this.branches.length;
    const ingTotal = this.ingressNodes.length;
    const lod = computeTimelineLodBudget(total, ingTotal);
    const sparkSamples = [];
    const maxIngressSparks = Math.floor(lod.maxTotalSparks * 0.25);

    // A. Build Left-Side API Key / Client Ingress Filaments converging into Nexus
    this.ingressNodes.forEach((node, idx) => {
      const ctrl = computeIngress3DCurve(node, idx, ingTotal);
      const spineCurve = new THREE.CatmullRomCurve3(ctrl);
      const isSingleTrunk = ingTotal <= 1;
      const isOverflowIngress = Boolean(node.isOverflow);
      const materials = [];
      const pal = isOverflowIngress ? BRANCH_PALETTES.standby : BRANCH_PALETTES.main;

      if (!isOverflowIngress) {
        const auraGeo = new THREE.TubeGeometry(spineCurve, lod.ingressAuraSegments, isSingleTrunk ? 0.24 : 0.13, lod.ingressAuraRadial, false);
        const auraMat = createRibbonMaterial({
          core: pal.mid,
          mid: pal.outer,
          outer: pal.accent,
          opacity: isSingleTrunk ? 0.14 : 0.10,
          flowSpeed: 1.7,
          phase: idx * 1.3 + 0.5,
          waveAmp: 0.016,
          corePower: 3.4,
          haloPower: 1.55,
          fadeStart: 0.08,
          fadeEnd: 0.05,
        });
        this.filamentsGroup.add(new THREE.Mesh(auraGeo, auraMat));
        materials.push(auraMat);
        this.ribbonMaterials.push(auraMat);
      }

      const strandCount = isOverflowIngress ? 1 : lod.ingressStrands;
      const strandSegs = isOverflowIngress ? lod.standbySegments : lod.ingressStrandSegments;
      const strandRad = isOverflowIngress ? 5 : lod.ingressStrandRadial;
      for (let s = 0; s < strandCount; s += 1) {
        const isCoreStrand = s === Math.floor(strandCount / 2);
        const strandCurve = buildHelicalStrandCurve(spineCurve, {
          segments: strandSegs,
          baseSpread: isSingleTrunk ? 0.26 : isOverflowIngress ? 0.08 : 0.13,
          phase: s * 1.7 + idx * 1.9,
          freq: 2.6 + (s % 3) * 0.7,
          isMain: isSingleTrunk,
          isPruned: false,
          radialScale: isCoreStrand ? 0.35 : 0.78,
        });
        const tubeGeo = new THREE.TubeGeometry(strandCurve, strandSegs, isCoreStrand ? 0.024 : 0.013, strandRad, false);
        const tubeMat = createRibbonMaterial({
          core: pal.core,
          mid: s % 2 === 0 ? pal.mid : pal.accent,
          outer: pal.outer,
          opacity: isOverflowIngress ? 0.22 : (isCoreStrand ? 0.36 : 0.20),
          flowSpeed: isOverflowIngress ? 1.2 : (2.1 + (s % 2) * 0.5),
          phase: s * 1.9 + idx,
          waveAmp: isOverflowIngress ? 0.008 : 0.014,
          corePower: 3.8,
          haloPower: 1.7,
          fadeStart: 0.08,
          fadeEnd: 0.04,
        });
        this.filamentsGroup.add(new THREE.Mesh(tubeGeo, tubeMat));
        materials.push(tubeMat);
        this.ribbonMaterials.push(tubeMat);
      }

      // Sparks along ingress filaments (strictly budgeted)
      const ingSparks = isOverflowIngress
        ? 18
        : isSingleTrunk
          ? Math.min(240, maxIngressSparks)
          : Math.max(24, Math.floor(maxIngressSparks / Math.max(1, ingTotal)));
      const cCore = new THREE.Color(pal.core);
      const cMid = new THREE.Color(pal.mid);
      for (let k = 0; k < ingSparks && sparkSamples.length < maxIngressSparks; k += 1) {
        const t = Math.random();
        sparkSamples.push({
          pos: spineCurve.getPoint(t),
          tan: spineCurve.getTangent(t).normalize(),
          color: k % 3 === 0 ? cCore : cMid,
          phase: Math.random(),
          size: 0.035 + Math.random() * 0.075,
          speed: 0.14 + Math.random() * 0.20,
          radius: 0.05 + Math.random() * 0.30,
        });
      }

      this.ingressVisuals.push({
        node,
        curve: spineCurve,
        materials,
        tagAnchor: spineCurve.getPoint(0.24),
        surge: 0,
      });
    });

    // B. Build Right-Side Stable Infrastructure Branches (Providers / Accounts / Custom Nodes / Combos)
    const remainingSparkBudget = Math.max(240, lod.maxTotalSparks - sparkSamples.length);
    const perBranchSparkBase = Math.max(24, Math.floor(remainingSparkBudget / Math.max(1, total)));

    this.branches.forEach((branch, idx) => {
      const ctrl = computeDynamic3DCurve(branch, idx, total);
      const spineCurve = new THREE.CatmullRomCurve3(ctrl);
      const isMain = branch.kind === 'main';
      const isStandby = branch.kind === 'standby';
      const isPruned = branch.kind === 'pruned';
      const isFailover = branch.kind === 'failover';
      const isSimplified = isStandby || Boolean(branch.isOverflow);
      const materials = [];

      // 1. Subtle Volumetric Outer Plasma Aura Tube (omitted on standby/overflow for LOD savings)
      if (!isSimplified) {
        const auraRadius = isMain ? 0.24 : 0.14;
        const auraSegs = isMain ? lod.auraMainSegments : lod.auraBranchSegments;
        const auraGeo = new THREE.TubeGeometry(spineCurve, auraSegs, auraRadius, lod.auraRadial, false);
        const auraMat = createRibbonMaterial({
          core: branch.colors.mid,
          mid: branch.colors.outer,
          outer: branch.colors.accent,
          opacity: isMain ? 0.14 : 0.12,
          flowSpeed: isMain ? 1.8 : 1.4,
          phase: idx * 1.7,
          waveAmp: isMain ? 0.024 : 0.014,
          corePower: 3.4,
          haloPower: 1.55,
          fadeStart: isMain ? 0.04 : 0.12,
          fadeEnd: isPruned ? 0.26 : 0.18,
        });
        auraMat.userData = { baseOpacity: auraMat.uniforms.uOpacity.value };
        this.filamentsGroup.add(new THREE.Mesh(auraGeo, auraMat));
        materials.push(auraMat);
        this.ribbonMaterials.push(auraMat);
      }

      // 2. Crisp Braided 3D Silk Ribbons (adaptive LOD when >8 branches)
      const strandCount = isSimplified
        ? 1
        : isMain
          ? lod.mainStrands
          : (isPruned || isFailover ? lod.accentStrands : lod.branchStrands);
      const strandSegs = isSimplified
        ? lod.standbySegments
        : isMain
          ? lod.mainStrandSegments
          : lod.strandSegments;
      const strandRad = isSimplified ? 5 : lod.strandRadial;

      for (let s = 0; s < strandCount; s += 1) {
        const normS = strandCount === 1 ? 0 : (s / (strandCount - 1)) * 2 - 1;
        const isCoreStrand = Math.abs(normS) < 0.34;
        const strandCurve = buildHelicalStrandCurve(spineCurve, {
          segments: strandSegs,
          baseSpread: isMain ? 0.30 : isSimplified ? 0.07 : 0.17,
          phase: s * 1.62 + idx * 2.1,
          freq: isMain ? (2.8 + (s % 4) * 0.85) : (2.4 + (s % 3) * 0.9),
          isMain,
          isPruned,
          radialScale: isCoreStrand ? 0.36 : 0.72 + Math.abs(normS) * 0.48,
        });

        const tubeRadius = isMain
          ? (isCoreStrand ? 0.032 : 0.015 + (s % 2) * 0.008)
          : isSimplified
            ? 0.013
            : (isCoreStrand ? 0.023 : 0.012);

        const tubeGeo = new THREE.TubeGeometry(strandCurve, strandSegs, tubeRadius, strandRad, false);
        const tubeMat = createRibbonMaterial({
          core: branch.colors.core,
          mid: s % 2 === 0 ? branch.colors.mid : branch.colors.accent,
          outer: branch.colors.outer,
          opacity: isSimplified ? 0.22 : isMain ? (isCoreStrand ? 0.38 : 0.22) : (isCoreStrand ? 0.42 : 0.24),
          flowSpeed: isSimplified ? 1.0 : (2.2 + (s % 3) * 0.65),
          phase: s * 2.13 + idx * 1.4,
          waveAmp: isMain ? 0.02 : isSimplified ? 0.008 : 0.012,
          corePower: isCoreStrand ? 3.8 : 4.4,
          haloPower: isCoreStrand ? 1.65 : 2.1,
          fadeStart: isMain ? 0.03 : 0.09,
          fadeEnd: isPruned ? 0.22 : 0.12,
        });
        tubeMat.userData = { baseOpacity: tubeMat.uniforms.uOpacity.value };
        this.filamentsGroup.add(new THREE.Mesh(tubeGeo, tubeMat));
        materials.push(tubeMat);
        this.ribbonMaterials.push(tubeMat);
      }

      // 3. Organic Recursive Micro-Tendrils (skipped on standby/overflow, reduced at high density)
      const tendrilCount = isSimplified
        ? 0
        : isMain
          ? lod.mainTendrils
          : isPruned
            ? lod.prunedTendrils
            : lod.branchTendrils;
      for (let m = 0; m < tendrilCount; m += 1) {
        const startT = isMain
          ? 0.14 + (m / tendrilCount) * 0.72
          : isPruned
            ? 0.48 + (m / tendrilCount) * 0.42
            : 0.26 + (m / tendrilCount) * 0.56;
        const sideSign = m % 2 === 0 ? 1 : -1;
        const tendrilCurve = buildMicroTendrilCurve(spineCurve, startT, idx * 7 + m * 3.17, sideSign, isPruned);
        const tendrilRadius = isMain ? 0.010 : 0.008;
        const tendrilGeo = new THREE.TubeGeometry(tendrilCurve, lod.tendrilSegments, tendrilRadius, lod.tendrilRadial, false);
        const tendrilMat = createRibbonMaterial({
          core: branch.colors.core,
          mid: m % 2 === 0 ? branch.colors.mid : branch.colors.accent,
          outer: branch.colors.outer,
          opacity: isPruned ? 0.34 : 0.24,
          flowSpeed: 2.8 + (m % 3) * 0.5,
          phase: m * 1.91 + idx,
          waveAmp: 0.018,
          corePower: 3.6,
          haloPower: 1.85,
          fadeStart: 0.14,
          fadeEnd: 0.55,
        });
        tendrilMat.userData = { baseOpacity: tendrilMat.uniforms.uOpacity.value };
        this.filamentsGroup.add(new THREE.Mesh(tendrilGeo, tendrilMat));
        materials.push(tendrilMat);
        this.ribbonMaterials.push(tendrilMat);
      }

      // 4. Collect GPU Cosmic River Sparks densely along this branch (strictly budgeted)
      const sparkQuota = isSimplified
        ? Math.min(20, perBranchSparkBase)
        : isMain
          ? Math.min(360, perBranchSparkBase * 2)
          : perBranchSparkBase;
      const cCore = new THREE.Color(branch.colors.core);
      const cMid = new THREE.Color(branch.colors.mid);
      const cAccent = new THREE.Color(branch.colors.accent);
      for (let k = 0; k < sparkQuota && sparkSamples.length < lod.maxTotalSparks; k += 1) {
        const t = Math.random();
        const pt = spineCurve.getPoint(t);
        const tan = spineCurve.getTangent(t).normalize();
        const pick = k % 5 === 0 ? cCore : k % 2 === 0 ? cMid : cAccent;
        sparkSamples.push({
          pos: pt,
          tan,
          color: pick,
          phase: Math.random(),
          size: isMain ? (0.04 + Math.random() * 0.11) : (0.03 + Math.random() * 0.085),
          speed: isStandby ? (0.04 + Math.random() * 0.06) : (0.12 + Math.random() * 0.24),
          radius: isMain ? (0.08 + Math.random() * 0.52) : (0.05 + Math.random() * 0.34),
        });
      }

      // 5. Endpoint luminous node aura sprite
      const endPos = spineCurve.getPoint(0.95);
      const tex = isFailover ? this.warmGlowTex : isPruned ? this.violetGlowTex : this.glowTex;
      const nodeMat = new THREE.SpriteMaterial({
        map: tex,
        color: branch.colors.mid,
        transparent: true,
        opacity: isStandby ? 0.22 : 0.48,
        blending: THREE.AdditiveBlending,
        depthWrite: false,
      });
      const nodeSprite = new THREE.Sprite(nodeMat);
      nodeSprite.position.copy(endPos);
      nodeSprite.scale.set(isMain ? 0.72 : 0.52, isMain ? 0.72 : 0.52, 1);
      this.filamentsGroup.add(nodeSprite);

      const tagAnchor = spineCurve.getPoint(idx === 0 ? 0.78 : 0.86);

      this.branchVisuals.push({
        branch,
        curve: spineCurve,
        materials,
        nodeSprite,
        tagAnchor,
        surge: 0,
      });

      // Seed ambient traveling energy comets on active branches
      if (!isStandby && idx < 10) {
        this._spawnPhoton(idx, branch.colors.core, 0.19 + (idx % 3) * 0.045, true, (idx * 0.19) % 1);
      }
    });

    // 6. Build single high-performance GPU Points system for all 1,800+ cosmic river sparks
    this._buildGPUSparks(sparkSamples);

    // 7. Central Temporal Nexus Singularity (restrained obsidian-violet glow + thin orbital ring)
    const nexusPos = new THREE.Vector3(-1.35, 0.06, 0.0);
    const haloMat = new THREE.SpriteMaterial({
      map: this.violetGlowTex,
      color: 0x8670d4,
      transparent: true,
      opacity: 0.34,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    this.nexusHaloSprite = new THREE.Sprite(haloMat);
    this.nexusHaloSprite.position.copy(nexusPos);
    this.nexusHaloSprite.scale.set(2.0, 1.5, 1);
    this.filamentsGroup.add(this.nexusHaloSprite);

    const coreMat = new THREE.SpriteMaterial({
      map: this.glowTex,
      color: 0xcfe0ff,
      transparent: true,
      opacity: 0.42,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    this.nexusCoreSprite = new THREE.Sprite(coreMat);
    this.nexusCoreSprite.position.copy(nexusPos);
    this.nexusCoreSprite.scale.set(0.68, 0.68, 1);
    this.filamentsGroup.add(this.nexusCoreSprite);

    // Subtle gossamer dimensional ring tilted around the Nexus
    const ringCurvePts = [];
    for (let i = 0; i <= 48; i += 1) {
      const a = (i / 48) * Math.PI * 2;
      ringCurvePts.push(new THREE.Vector3(Math.cos(a) * 0.72, Math.sin(a) * 0.34, Math.sin(a) * 0.48));
    }
    const ringGeo = new THREE.TubeGeometry(new THREE.CatmullRomCurve3(ringCurvePts, true), 56, 0.009, 6, true);
    const ringMat = createRibbonMaterial({
      core: 0xd0e0ff,
      mid: 0x7b98f0,
      outer: 0x5c48b8,
      opacity: 0.24,
      flowSpeed: 3.1,
      phase: 0.4,
      waveAmp: 0.006,
      corePower: 3.2,
      haloPower: 1.6,
      fadeStart: 0.0,
      fadeEnd: 0.0,
    });
    this.nexusRing = new THREE.Mesh(ringGeo, ringMat);
    this.nexusRing.position.copy(nexusPos);
    this.filamentsGroup.add(this.nexusRing);
    this.ribbonMaterials.push(ringMat);

    this._applyHighlightState();
  }

  _buildGPUSparks(samples) {
    if (!samples.length) return;
    const count = samples.length;
    const positions = new Float32Array(count * 3);
    const tangents = new Float32Array(count * 3);
    const colors = new Float32Array(count * 3);
    const phases = new Float32Array(count);
    const sizes = new Float32Array(count);
    const speeds = new Float32Array(count);
    const radii = new Float32Array(count);

    for (let i = 0; i < count; i += 1) {
      const s = samples[i];
      positions[i * 3] = s.pos.x;
      positions[i * 3 + 1] = s.pos.y;
      positions[i * 3 + 2] = s.pos.z;
      tangents[i * 3] = s.tan.x;
      tangents[i * 3 + 1] = s.tan.y;
      tangents[i * 3 + 2] = s.tan.z;
      colors[i * 3] = s.color.r;
      colors[i * 3 + 1] = s.color.g;
      colors[i * 3 + 2] = s.color.b;
      phases[i] = s.phase;
      sizes[i] = s.size;
      speeds[i] = s.speed;
      radii[i] = s.radius;
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    geo.setAttribute('aTangent', new THREE.BufferAttribute(tangents, 3));
    geo.setAttribute('aColor', new THREE.BufferAttribute(colors, 3));
    geo.setAttribute('aPhase', new THREE.BufferAttribute(phases, 1));
    geo.setAttribute('aSize', new THREE.BufferAttribute(sizes, 1));
    geo.setAttribute('aSpeed', new THREE.BufferAttribute(speeds, 1));
    geo.setAttribute('aRadius', new THREE.BufferAttribute(radii, 1));

    this.sparkMaterial = new THREE.ShaderMaterial({
      vertexShader: SPARK_VERT,
      fragmentShader: SPARK_FRAG,
      uniforms: {
        uTime: { value: 0 },
        uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, 2) },
        uReducedMotion: { value: prefersReducedMotion() ? 1.0 : 0.0 },
      },
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });

    const pts = new THREE.Points(geo, this.sparkMaterial);
    this.sparksGroup.add(pts);
  }

  _applyHighlightState() {
    for (const v of this.branchVisuals) {
      const vis = this._matchesFilter(v.branch);
      const isSel = v.branch.id === this.selectedId;
      const mult = !vis ? 0.14 : isSel ? 1.38 : 0.78;
      for (const mat of v.materials) {
        mat.uniforms.uHighlight.value = mult;
      }
      v.nodeSprite.material.opacity = !vis ? 0.08 : isSel ? 0.68 : 0.38;
      const s = isSel ? 0.82 : (v.branch.kind === 'main' ? 0.68 : 0.48);
      v.nodeSprite.scale.set(s, s, 1);
    }
  }

  _spawnPhoton(branchIdx, colorHex, speed = 0.56, ambient = false, startT = 0, ingressIdx = -1) {
    if ((ambient && prefersReducedMotion()) || !this.branchVisuals[branchIdx]) return;
    const mat = new THREE.SpriteMaterial({
      map: this.glowTex,
      color: colorHex,
      transparent: true,
      opacity: ambient ? 0.54 : 0.88,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const sprite = new THREE.Sprite(mat);
    const sz = ambient ? 0.28 : 0.54;
    sprite.scale.set(sz, sz, 1);
    this.photonsGroup.add(sprite);

    const hasIngressStage = !ambient && ingressIdx >= 0 && Boolean(this.ingressVisuals[ingressIdx]);
    this.photons.push({
      stage: hasIngressStage ? 'ingress' : 'branch',
      ingressIdx: hasIngressStage ? ingressIdx : -1,
      branchIdx,
      sprite,
      t: startT,
      speed,
      ambient,
    });

    if (hasIngressStage) {
      this.ingressVisuals[ingressIdx].surge = Math.min(1.5, this.ingressVisuals[ingressIdx].surge + 1.05);
    } else if (!ambient) {
      this.branchVisuals[branchIdx].surge = Math.min(1.5, this.branchVisuals[branchIdx].surge + 1.25);
    }

    if (this.photons.length > 56) {
      const old = this.photons.shift();
      this.photonsGroup.remove(old.sprite);
      old.sprite.material.dispose();
    }
  }

  setFilter(filter) {
    this.filter = filter || 'all';
    this._applyHighlightState();
    this._renderOverlayTags();
  }

  focusBranchByIndex(idx) {
    const v = this.branchVisuals[idx];
    if (!v) return;
    this.autoDrift = false;
    this.desiredLookTarget.copy(v.tagAnchor).multiplyScalar(0.5);
    this.targetSpherical.radius = Math.min(this.targetSpherical.radius, 8.8);
    this._spawnPhoton(idx, v.branch.colors.core, 0.78, false, 0, this.ingressVisuals.length ? 0 : -1);
  }

  _resolveEventIndices(ev = {}) {
    const provKey = String(ev.provider || ev.providerRaw || '').trim().toLowerCase();
    const modelKey = String(ev.model || '').trim().toLowerCase();
    const connId = String(ev.connectionId || '').trim().toLowerCase();
    const accKey = String(ev.account || '').trim().toLowerCase();

    let branchIdx = this.branchVisuals.findIndex((v) =>
      connId && v.branch.connectionId && v.branch.connectionId.toLowerCase() === connId
    );
    if (branchIdx < 0 && accKey) {
      branchIdx = this.branchVisuals.findIndex((v) =>
        v.branch.providerKey === provKey && v.branch.account.toLowerCase() === accKey
      );
    }
    if (branchIdx < 0 && modelKey) {
      branchIdx = this.branchVisuals.findIndex((v) =>
        v.branch.entityType === 'combo' && v.branch.providerKey === modelKey
      );
    }
    if (branchIdx < 0) branchIdx = this.branchVisuals.findIndex((v) => v.branch.providerKey === provKey);
    if (branchIdx < 0) branchIdx = this.branchVisuals.findIndex((v) => v.branch.isOverflow);
    if (branchIdx < 0) branchIdx = 0;

    const ident = String(ev.clientIdentity || ev.apiKeyId || '').trim().toLowerCase();
    let ingressIdx = ident
      ? this.ingressVisuals.findIndex((iv) => !iv.node.isOverflow && tokenMatchesIdentExact(iv.node.matchTokens, ident))
      : -1;
    if (ingressIdx < 0 && ident) {
      ingressIdx = this.ingressVisuals.findIndex((iv) => !iv.node.isOverflow && tokenMatchesIdentLoose(iv.node.matchTokens, ident));
    }
    if (ingressIdx < 0) ingressIdx = this.ingressVisuals.findIndex((iv) => iv.node.isOverflow);
    if (ingressIdx < 0 && this.ingressVisuals.length) ingressIdx = 0;
    return { ingressIdx, branchIdx };
  }

  selectByEvent(ev) {
    if (!ev) return;
    const { branchIdx } = this._resolveEventIndices(ev);
    if (branchIdx >= 0 && this.branchVisuals[branchIdx]) {
      this.selectedId = this.branchVisuals[branchIdx].branch.id;
      this._applyHighlightState();
      this._renderOverlayTags();
      this.focusBranchByIndex(branchIdx);
    }
  }

  pulseRequest(ev = {}) {
    const { ingressIdx, branchIdx } = this._resolveEventIndices(ev);
    if (!this.branchVisuals[branchIdx]) return false;
    const col = isErrorStatus(ev.status) ? 0xff7da0 : 0xdceeff;
    this._spawnPhoton(branchIdx, col, 0.85, false, 0, ingressIdx);
    return true;
  }

  burstTraffic() {
    this.branchVisuals.forEach((v, idx) => {
      if (idx > 16) return;
      const ingIdx = this.ingressVisuals.length ? (idx % this.ingressVisuals.length) : -1;
      setTimeout(() => {
        if (!this.destroyed) {
          this._spawnPhoton(idx, v.branch.colors.core, 0.78, false, 0, ingIdx);
        }
      }, idx * 85);
    });
  }

  resetCamera() {
    this.autoDrift = true;
    const countBoost = Math.max(0, this.branches.length - 6) * 0.34;
    this.targetSpherical = {
      theta: 0.04,
      phi: Math.PI / 2 - 0.05,
      radius: Math.min(16.5, 10.6 + countBoost),
    };
    this.desiredLookTarget.copy(this.defaultTarget);
  }

  _renderOverlayTags() {
    if (!this.overlayEl) return;
    if (!this.branchVisuals.length) {
      this.overlayEl.innerHTML = `<div class="mv-empty-overlay">Add a provider or send a request to ignite the 3D Sacred Timeline.</div>`;
      return;
    }

    const parts = [
      `<button type="button" class="mv-tag is-core" data-mv-anchor="core">
        <span class="mv-tag-dot" style="background:#e2ecff"></span>
        <span class="mv-tag-title">Zyrouter Core</span>
        <span class="mv-tag-meta">Reset</span>
      </button>`,
    ];

    // Left-side API Key / Client ingress tags (shown when real keys are configured)
    if (this.ingressVisuals.length > 1 || (this.ingressVisuals.length === 1 && this.ingressVisuals[0].node.id !== 'key:direct')) {
      this.ingressVisuals.forEach((iv, idx) => {
        const n = iv.node;
        const shortName = n.label.length > 16 ? `${n.label.slice(0, 15)}…` : n.label;
        const meta = n.count > 0 ? `${n.count} req` : 'Key';
        parts.push(`
          <button type="button" class="mv-tag" data-mv-ingress="${idx}" title="${esc(`Ingress API Key: ${n.label}`)}">
            <span class="mv-tag-dot" style="background:#9ec5ff"></span>
            <span class="mv-tag-title">${esc(shortName)}</span>
            <span class="mv-tag-meta">${esc(meta)}</span>
          </button>
        `);
      });
    }

    if (this.nexusBranch) {
      const nexusTitle = this.expansionMode === 'accounts' ? 'Account Router' : 'Routing Nexus';
      const routeCount = this.totalBranches || this.branches.length;
      parts.push(`
        <button type="button" class="mv-tag" data-mv-anchor="nexus" data-mv-branch="${esc(this.nexusBranch.id)}">
          <span class="mv-tag-dot" style="background:#d9c8ff"></span>
          <span class="mv-tag-title">${esc(nexusTitle)}</span>
          <span class="mv-tag-meta">${routeCount} routes</span>
        </button>
      `);
    }

    this.branchVisuals.forEach((v, idx) => {
      const b = v.branch;
      const vis = this._matchesFilter(b);
      const sel = b.id === this.selectedId;
      const cls = b.kind === 'pruned'
        ? ' is-pruned'
        : b.kind === 'failover'
          ? ' is-failover'
          : b.kind === 'standby'
            ? ' is-standby'
            : '';
      const shortProv = b.providerLabel.length > 18 ? `${b.providerLabel.slice(0, 17)}…` : b.providerLabel;
      parts.push(`
        <button type="button" class="mv-tag${cls}${sel ? ' selected' : ''}${vis ? '' : ' dimmed'}"
          data-mv-idx="${idx}" data-mv-branch="${esc(b.id)}"
          title="${esc(`${b.model} -> ${b.providerLabel} (${b.count} req)`)}">
          <span class="mv-tag-dot" style="background:${b.colors.dot}"></span>
          <span class="mv-tag-title">${esc(shortProv)}</span>
          <span class="mv-tag-meta">${esc(b.meta)}</span>
        </button>
      `);
    });

    this.overlayEl.innerHTML = parts.join('');
    const coreBtn = this.overlayEl.querySelector('[data-mv-anchor="core"]');
    const nexusEl = this.overlayEl.querySelector('[data-mv-anchor="nexus"]');
    const ingressEls = [];
    if (coreBtn) {
      coreBtn.addEventListener('click', () => this.resetCamera());
    }
    this.overlayEl.querySelectorAll('[data-mv-ingress]').forEach((btn) => {
      const idx = Number(btn.dataset.mvIngress);
      ingressEls[idx] = btn;
      btn.addEventListener('click', () => {
        const iv = this.ingressVisuals[idx];
        if (!iv) return;
        this.autoDrift = false;
        this.desiredLookTarget.copy(iv.tagAnchor).multiplyScalar(0.5);
        this.targetSpherical.radius = Math.min(this.targetSpherical.radius, 9.2);
        this._tagsDirty = true;
        if (this.branchVisuals.length) {
          this._spawnPhoton(0, 0xdceeff, 0.82, false, 0, idx);
        }
        if (typeof this.onSelectIngress === 'function') {
          this.onSelectIngress(iv.node);
        }
      });
    });
    const branchEls = [];
    this.overlayEl.querySelectorAll('[data-mv-branch]').forEach((btn) => {
      const bIdx = Number(btn.dataset.mvIdx);
      if (Number.isFinite(bIdx)) branchEls[bIdx] = btn;
      btn.addEventListener('click', () => {
        const id = btn.dataset.mvBranch;
        const idx = this.branchVisuals.findIndex((v) => v.branch.id === id);
        if (idx < 0) return;
        this.selectedId = id;
        this._applyHighlightState();
        this._renderOverlayTags();
        this.focusBranchByIndex(idx);
        if (typeof this.onSelectBranch === 'function') {
          this.onSelectBranch(this.branchVisuals[idx].branch);
        }
      });
    });
    this._tagDom = { core: coreBtn, nexus: nexusEl, ingress: ingressEls, branch: branchEls };
    this._projectOverlayTags();
  }

  _projectOverlayTags() {
    if (!this.overlayEl) return;
    const w = this.canvas.clientWidth;
    const h = this.canvas.clientHeight;
    if (!w || !h) return;

    const projVec = this._projVec || (this._projVec = new THREE.Vector3());
    const coreVec = this._coreAnchorVec || (this._coreAnchorVec = new THREE.Vector3(-4.2, -0.52, 0.16));
    const nexusVec = this._nexusAnchorVec || (this._nexusAnchorVec = new THREE.Vector3(-1.35, 0.06, 0.0));
    const dom = this._tagDom || {};

    const placed = [];
    const collidesWithPlaced = (x, y, hw, hh) =>
      placed.some((p) => Math.abs(p.x - x) < (p.hw + hw + 10) && Math.abs(p.y - y) < (p.hh + hh + 6));

    const hideEl = (el) => {
      if (el._lastDisplay !== 'none') {
        el.style.display = 'none';
        el._lastDisplay = 'none';
      }
    };

    const placeEl = (el, worldVec, priority = false) => {
      if (!el || !worldVec) return;
      const proj = projVec.copy(worldVec).project(this.camera);
      if (proj.z > 1 || proj.z < -1) {
        hideEl(el);
        return;
      }
      let hw = el._tagHw;
      let hh = el._tagHh;
      if (!hw || !hh) {
        const ow = el.offsetWidth;
        const oh = el.offsetHeight;
        if (ow > 0 && oh > 0) {
          hw = el._tagHw = Math.max(62, ow * 0.5);
          hh = el._tagHh = Math.max(15, oh * 0.5);
        } else {
          hw = Math.max(68, ((el.textContent || '').trim().length * 7.2 + 34) * 0.5);
          hh = 16;
        }
      }
      const minX = hw + 12;
      const maxX = w - hw - 12;
      const minY = 56 + hh;
      const maxY = h - 52 - hh;

      const sx = (proj.x * 0.5 + 0.5) * w;
      let sy = (-proj.y * 0.5 + 0.5) * h;
      if (sx < minX || sx > maxX || sy < minY || sy > maxY) {
        hideEl(el);
        return;
      }

      if (collidesWithPlaced(sx, sy, hw, hh)) {
        if (!priority) {
          hideEl(el);
          return;
        }
        // Nudge priority tag vertically to avoid stacking on top of Core / Nexus
        const offsets = [-36, 36, -70, 70];
        let resolvedY = null;
        for (const dy of offsets) {
          const candY = sy + dy;
          if (candY >= minY && candY <= maxY && !collidesWithPlaced(sx, candY, hw, hh)) {
            resolvedY = candY;
            break;
          }
        }
        if (resolvedY === null) {
          hideEl(el);
          return;
        }
        sy = resolvedY;
      }

      placed.push({ x: sx, y: sy, hw, hh });
      if (el._lastDisplay !== '') {
        el.style.display = '';
        el._lastDisplay = '';
      }
      const rx = Math.round(sx * 2) * 0.5;
      const ry = Math.round(sy * 2) * 0.5;
      if (el._lastLeft !== rx) {
        el.style.left = `${rx.toFixed(1)}px`;
        el._lastLeft = rx;
      }
      if (el._lastTop !== ry) {
        el.style.top = `${ry.toFixed(1)}px`;
        el._lastTop = ry;
      }
    };

    placeEl(dom.core, coreVec, true);
    placeEl(dom.nexus, nexusVec, true);

    const branchEls = dom.branch || [];
    const selectedIdx = this.branchVisuals.findIndex((v) => v.branch.id === this.selectedId);
    if (selectedIdx >= 0) {
      placeEl(branchEls[selectedIdx], this.branchVisuals[selectedIdx].tagAnchor, true);
    }

    // Prioritize error/pruned branches, then active traffic + overflow, then standby
    const branchOrder = this.branchVisuals
      .map((v, idx) => ({ v, idx }))
      .filter(({ idx }) => idx !== selectedIdx)
      .sort((a, b) => {
        const score = (br) => (br.kind === 'pruned' ? 4 : br.isOverflow ? 3 : br.count > 0 ? 2 : br.kind === 'standby' ? 0 : 1);
        const sa = score(a.v.branch);
        const sb = score(b.v.branch);
        if (sb !== sa) return sb - sa;
        return (b.v.branch.count || 0) - (a.v.branch.count || 0);
      });

    for (const { v, idx } of branchOrder) {
      const isUrgent = v.branch.kind === 'pruned';
      if (v.branch.kind !== 'standby' || v.branch.isOverflow) {
        placeEl(branchEls[idx], v.tagAnchor, isUrgent);
      }
    }

    const ingressEls = dom.ingress || [];
    const ingressOrder = this.ingressVisuals
      .map((iv, idx) => ({ iv, idx }))
      .sort((a, b) => {
        if (a.iv.node.isOverflow !== b.iv.node.isOverflow) return a.iv.node.isOverflow ? -1 : 1;
        return (b.iv.node.count || 0) - (a.iv.node.count || 0);
      });
    for (const { iv, idx } of ingressOrder) {
      placeEl(ingressEls[idx], iv.tagAnchor, false);
    }

    // Place standby branch tags last only where screen space remains open
    for (const { v, idx } of branchOrder) {
      if (v.branch.kind === 'standby' && !v.branch.isOverflow) {
        placeEl(branchEls[idx], v.tagAnchor, false);
      }
    }
  }

  _loop(now) {
    if (this.destroyed) return;
    this.rafId = requestAnimationFrame((t) => this._loop(t));
    if (document.hidden || !this.isInViewport) return;

    const dt = Math.min(0.05, Math.max(0.001, (now - this.lastTime) / 1000));
    this.lastTime = now;
    const tSec = now * 0.001;
    const reduced = prefersReducedMotion();

    // Update all volumetric GLSL ribbon shaders + decay live request surges
    for (let i = 0; i < this.ribbonMaterials.length; i += 1) {
      const u = this.ribbonMaterials[i].uniforms;
      u.uTime.value = tSec;
      u.uReducedMotion.value = reduced ? 1.0 : 0.0;
    }
    for (let i = 0; i < this.ingressVisuals.length; i += 1) {
      const iv = this.ingressVisuals[i];
      if (iv.surge > 0.001) {
        iv.surge = Math.max(0, iv.surge - dt * 1.45);
        for (let m = 0; m < iv.materials.length; m += 1) {
          iv.materials[m].uniforms.uSurge.value = iv.surge;
        }
      }
    }
    for (let i = 0; i < this.branchVisuals.length; i += 1) {
      const bv = this.branchVisuals[i];
      if (bv.surge > 0.001) {
        bv.surge = Math.max(0, bv.surge - dt * 1.45);
        for (let m = 0; m < bv.materials.length; m += 1) {
          bv.materials[m].uniforms.uSurge.value = bv.surge;
        }
      }
    }
    if (this.sparkMaterial) {
      this.sparkMaterial.uniforms.uTime.value = tSec;
      this.sparkMaterial.uniforms.uReducedMotion.value = reduced ? 1.0 : 0.0;
    }
    for (let i = 0; i < this.cosmosStarMaterials.length; i += 1) {
      const u = this.cosmosStarMaterials[i].uniforms;
      u.uTime.value = tSec;
      u.uReducedMotion.value = reduced ? 1.0 : 0.0;
    }

    // Subtle cinematic orbital drift when idle (gentler pace under reduced-motion)
    if (this.autoDrift && !this.isDragging) {
      const driftScale = reduced ? 0.35 : 1.0;
      const driftTime = tSec * driftScale;
      this.targetSpherical.theta = 0.04 + Math.sin(driftTime * 0.22) * (0.16 * driftScale);
      this.targetSpherical.phi = Math.PI / 2 - 0.05 + Math.cos(driftTime * 0.17) * (0.07 * driftScale);
    }

    const lerp = Math.min(1, dt * 6.0);
    this.spherical.theta += (this.targetSpherical.theta - this.spherical.theta) * lerp;
    this.spherical.phi += (this.targetSpherical.phi - this.spherical.phi) * lerp;
    this.spherical.radius += (this.targetSpherical.radius - this.spherical.radius) * lerp;
    this.lookTarget.lerp(this.desiredLookTarget, lerp);

    const r = this.spherical.radius;
    const sinPhi = Math.sin(this.spherical.phi);
    this.camera.position.set(
      this.lookTarget.x + r * sinPhi * Math.sin(this.spherical.theta),
      this.lookTarget.y + r * Math.cos(this.spherical.phi),
      this.lookTarget.z + r * sinPhi * Math.cos(this.spherical.theta)
    );
    this.camera.lookAt(this.lookTarget);

    if (!reduced) {
      if (this.starPoints) this.starPoints.rotation.y = tSec * 0.004;
      if (this.milkyWayBandGroup) this.milkyWayBandGroup.rotation.y = 0.2 + tSec * 0.003;
      for (let i = 0; i < this.galaxies.length; i += 1) {
        const g = this.galaxies[i];
        if (g.group?.children[0]) g.group.children[0].rotation.y = tSec * g.spinSpeed;
      }
      for (let i = 0; i < this.planets.length; i += 1) {
        const p = this.planets[i];
        if (p.mesh) p.mesh.rotation.y = tSec * p.spinSpeed;
      }
      if (this.nexusHaloSprite) {
        const s = 2.0 + Math.sin(tSec * 1.9) * 0.18;
        this.nexusHaloSprite.scale.set(s, s * 0.75, 1);
      }
      if (this.nexusCoreSprite) {
        const c = 0.68 + Math.sin(tSec * 2.8) * 0.08;
        this.nexusCoreSprite.scale.set(c, c, 1);
      }
      if (this.nexusRing) {
        this.nexusRing.rotation.z = tSec * 0.35;
        this.nexusRing.rotation.x = Math.sin(tSec * 0.42) * 0.25;
      }
      if (this.originFlareSprite) {
        const o = 5.4 + Math.sin(tSec * 1.2) * 0.32;
        this.originFlareSprite.scale.set(o, o * 0.65, 1);
      }
    }

    // Advance 3D traveling energy comets (2-stage: API Key Ingress -> Nexus -> Target Branch)
    for (let i = this.photons.length - 1; i >= 0; i -= 1) {
      const ph = this.photons[i];
      if (!reduced || !ph.ambient) ph.t += dt * ph.speed;
      if (ph.t >= 1) {
        if (ph.stage === 'ingress') {
          ph.stage = 'branch';
          ph.t = 0;
          const bv = this.branchVisuals[ph.branchIdx];
          if (bv) bv.surge = Math.min(1.5, bv.surge + 1.3);
        } else if (ph.ambient) {
          ph.t = 0;
        } else {
          this.photonsGroup.remove(ph.sprite);
          ph.sprite.material.dispose();
          this.photons.splice(i, 1);
          continue;
        }
      }
      if (ph.stage === 'ingress') {
        const iv = this.ingressVisuals[ph.ingressIdx];
        if (iv) ph.sprite.position.copy(iv.curve.getPoint(ph.t));
      } else {
        const vis = this.branchVisuals[ph.branchIdx];
        if (vis) ph.sprite.position.copy(vis.curve.getPoint(ph.t));
      }
    }

    this.renderer.render(this.scene, this.camera);
    this._tagFrameCounter += 1;
    if (this._tagsDirty || this.isDragging || (this._tagFrameCounter % 2 === 0)) {
      this._tagsDirty = false;
      this._projectOverlayTags();
    }
  }

  destroy() {
    this.destroyed = true;
    if (this.rafId) cancelAnimationFrame(this.rafId);
    this._unbind?.();
    this._resizeObserver?.disconnect?.();
    this._intersectionObserver?.disconnect?.();
    this._clearGroup(this.filamentsGroup);
    this._clearGroup(this.sparksGroup);
    this._clearGroup(this.photonsGroup);
    this._clearGroup(this.backdropGroup);
    this.glowTex?.dispose?.();
    this.warmGlowTex?.dispose?.();
    this.violetGlowTex?.dispose?.();
    this.renderer?.dispose?.();
    if (this.overlayEl) this.overlayEl.innerHTML = '';
  }
}

let activeTimeline = null;

if (typeof window !== 'undefined') {
  window.zyMultiverseTimeline = {
    mount(canvas, overlayEl, sources = {}, options = {}) {
      if (!canvas) return;
      if (activeTimeline) activeTimeline.destroy();
      activeTimeline = new ThreeMultiverseTimeline(canvas, overlayEl, options);
      activeTimeline.setData(sources, options.selectedEvent || null);
    },
    update(sources = {}, selectedEvent = null) {
      activeTimeline?.setData(sources, selectedEvent);
    },
    setFilter(filter) {
      activeTimeline?.setFilter(filter);
    },
    selectByEvent(ev) {
      activeTimeline?.selectByEvent(ev);
    },
    pulseRequest(ev) {
      return activeTimeline?.pulseRequest(ev) || false;
    },
    burstTraffic() {
      activeTimeline?.burstTraffic();
    },
    resetCamera() {
      activeTimeline?.resetCamera();
    },
    destroy() {
      if (activeTimeline) {
        activeTimeline.destroy();
        activeTimeline = null;
      }
    },
  };
}
