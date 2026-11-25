import * as THREE from './vendor/three.module.min.js';

const THEME_PALETTES = {
  dark: {
    skyTop: '#050812',
    skyMid: '#091428',
    skyLow: '#060c1a',
    ribbonTint: '#17427c',
    waveA: '#1d56a0',
    waveB: '#0ea5e9',
    waveRim: '#bae6fd',
    crystalTintA: '#2563eb',
    crystalTintB: '#38bdf8',
    crystalRim: '#e0f2fe',
    coreTintA: '#2563eb',
    coreTintB: '#60a5fa',
    coreRim: '#f0f9ff'
  },
  light: {
    skyTop: '#f5f8ff',
    skyMid: '#e3edfc',
    skyLow: '#edf4fe',
    ribbonTint: '#c5dcfb',
    waveA: '#93c5fd',
    waveB: '#38bdf8',
    waveRim: '#ffffff',
    crystalTintA: '#3b82f6',
    crystalTintB: '#818cf8',
    crystalRim: '#ffffff',
    coreTintA: '#0066cc',
    coreTintB: '#38bdf8',
    coreRim: '#ffffff'
  }
};

const BG_VERTEX_SHADER = `
  varying vec2 vUv;
  void main() {
    vUv = uv;
    gl_Position = vec4(position.xy, 0.0, 1.0);
  }
`;

// Smooth studio gradient backdrop + subtle diagonal silk light sweep (zero blotchy grain)
const BG_FRAGMENT_SHADER = `
  precision highp float;
  varying vec2 vUv;
  uniform float uTime;
  uniform vec2 uPointer;
  uniform float uPulse;
  uniform vec3 uSkyTop;
  uniform vec3 uSkyMid;
  uniform vec3 uSkyLow;
  uniform vec3 uRibbonTint;
  uniform float uIsLight;

  void main() {
    vec2 uv = vUv;
    float pShift = uPointer.x * 0.04 + uPointer.y * 0.03;

    // Clean vertical + radial studio gradient
    vec3 col = mix(uSkyLow, uSkyMid, smoothstep(0.0, 0.62, uv.y));
    col = mix(col, uSkyTop, smoothstep(0.42, 1.0, uv.y));

    // Gentle diagonal silk light bands (smooth analytic sine, never noisy)
    float diag = uv.x * 0.72 + uv.y * 0.65 + pShift;
    float sweep1 = pow(0.5 + 0.5 * sin(diag * 4.2 - uTime * 0.18), 3.0);
    float sweep2 = pow(0.5 + 0.5 * cos((uv.x * 0.5 - uv.y * 0.8) * 3.6 + uTime * 0.14), 4.0);

    float bandStrength = mix(0.32, 0.42, uIsLight) + uPulse * 0.12;
    col = mix(col, uRibbonTint, (sweep1 * 0.65 + sweep2 * 0.35) * bandStrength);

    // Subtle luminous corner glow near top-right hero orb & bottom-left depth
    float glowTR = smoothstep(0.95, 0.0, length(uv - vec2(0.82, 0.78) - uPointer * 0.03));
    col += uRibbonTint * glowTR * mix(0.22, 0.14, uIsLight);

    gl_FragColor = vec4(col, 1.0);
  }
`;

// Sculptural 3D Liquid Glass Silk Wave Sheet with analytical surface normals
const WAVE_VERTEX_SHADER = `
  varying vec3 vNormalView;
  varying vec3 vViewPos;
  varying vec2 vUv;
  varying float vElevation;
  uniform float uTime;
  uniform float uSeed;
  uniform float uAmp;
  uniform vec2 uPointer;

  float waveHeight(vec2 p) {
    float t = uTime * 0.48 + uSeed;
    float w1 = sin(p.x * 0.34 + t + p.y * 0.14) * 1.15;
    float w2 = cos(p.y * 0.42 - t * 0.82 + p.x * 0.18) * 0.85;
    float w3 = sin((p.x + p.y) * 0.24 + t * 0.65 + uPointer.x * 0.5) * 0.55;
    return (w1 + w2 + w3) * uAmp;
  }

  void main() {
    vUv = uv;
    float h = waveHeight(position.xy);
    float eps = 0.08;
    float hx = waveHeight(position.xy + vec2(eps, 0.0));
    float hy = waveHeight(position.xy + vec2(0.0, eps));

    vec3 nLocal = normalize(vec3(-(hx - h) / eps, -(hy - h) / eps, 1.0));
    vec3 displaced = vec3(position.x, position.y, position.z + h);

    vec4 mvPos = modelViewMatrix * vec4(displaced, 1.0);
    vViewPos = -mvPos.xyz;
    vNormalView = normalize(normalMatrix * nLocal);
    vElevation = h;
    gl_Position = projectionMatrix * mvPos;
  }
`;

const WAVE_FRAGMENT_SHADER = `
  precision highp float;
  varying vec3 vNormalView;
  varying vec3 vViewPos;
  varying vec2 vUv;
  varying float vElevation;
  uniform vec3 uWaveA;
  uniform vec3 uWaveB;
  uniform vec3 uWaveRim;
  uniform float uOpacity;
  uniform float uPulse;
  uniform float uIsLight;

  void main() {
    vec3 N = normalize(vNormalView);
    if (!gl_FrontFacing) N = -N;
    vec3 V = normalize(vViewPos);

    float ndotv = clamp(dot(N, V), 0.0, 1.0);
    float fresnel = pow(1.0 - ndotv, 2.2);

    // Crisp Apple glass studio highlights along curved wave folds
    vec3 L1 = normalize(vec3(-0.45, 0.82, 0.65));
    vec3 H1 = normalize(L1 + V);
    float spec1 = pow(max(dot(N, H1), 0.0), 54.0);

    vec3 L2 = normalize(vec3(0.65, -0.35, 0.72));
    vec3 H2 = normalize(L2 + V);
    float spec2 = pow(max(dot(N, H2), 0.0), 28.0) * 0.55;

    // Fine iridescent caustic contour bands on wave ridges
    float ridge = smoothstep(0.15, 1.0, abs(sin(vElevation * 2.2 + N.x * 1.8)));
    vec3 glassTint = mix(uWaveA, uWaveB, clamp(N.x * 0.5 + 0.5 + ridge * 0.25, 0.0, 1.0));
    vec3 col = mix(glassTint, uWaveRim, fresnel * 0.78);
    col += uWaveRim * (spec1 * (0.95 + uPulse * 0.25) + spec2 * 0.45);

    // Soft radial mask so edges dissolve cleanly with zero rectangle seam
    float edgeMask = smoothstep(0.0, 0.22, vUv.x) * smoothstep(1.0, 0.78, vUv.x)
                   * smoothstep(0.0, 0.25, vUv.y) * smoothstep(1.0, 0.75, vUv.y);

    float alpha = (uOpacity * (0.35 + fresnel * 0.85) + spec1 * 0.42) * edgeMask;
    alpha = clamp(alpha, 0.0, 0.72);
    gl_FragColor = vec4(col, alpha);
  }
`;

// Precision Fresnel Crystal Lens / Torus Glass Shader (smooth specular geometry, zero wobble distortion)
const CRYSTAL_VERTEX_SHADER = `
  varying vec3 vNormalView;
  varying vec3 vViewPos;
  varying vec3 vLocalPos;

  void main() {
    vLocalPos = position;
    vec4 mvPos = modelViewMatrix * vec4(position, 1.0);
    vViewPos = -mvPos.xyz;
    vNormalView = normalize(normalMatrix * normal);
    gl_Position = projectionMatrix * mvPos;
  }
`;

const CRYSTAL_FRAGMENT_SHADER = `
  precision highp float;
  varying vec3 vNormalView;
  varying vec3 vViewPos;
  varying vec3 vLocalPos;
  uniform vec3 uTintA;
  uniform vec3 uTintB;
  uniform vec3 uRimColor;
  uniform float uOpacity;
  uniform float uPulse;
  uniform float uIsLight;

  void main() {
    vec3 N = normalize(vNormalView);
    vec3 V = normalize(vViewPos);
    float ndotv = clamp(dot(N, V), 0.0, 1.0);
    float fresnel = pow(1.0 - ndotv, 2.8);

    vec3 L1 = normalize(vec3(-0.55, 0.88, 0.72));
    vec3 H1 = normalize(L1 + V);
    float spec1 = pow(max(dot(N, H1), 0.0), 76.0);

    vec3 L2 = normalize(vec3(0.68, -0.52, 0.55));
    vec3 H2 = normalize(L2 + V);
    float spec2 = pow(max(dot(N, H2), 0.0), 26.0) * 0.48;

    float grad = clamp(vLocalPos.y * 0.45 + 0.5, 0.0, 1.0);
    vec3 baseCol = mix(uTintA, uTintB, grad);
    vec3 col = mix(baseCol, uRimColor, fresnel * 0.88);
    col += vec3(1.0) * (spec1 * (0.95 + uPulse * 0.25) + spec2 * 0.35);

    float coreFill = mix(0.14, 0.22, uIsLight) * uOpacity;
    float alpha = clamp(coreFill + fresnel * 0.74 * uOpacity + spec1 * 0.55, 0.04, 0.94);
    gl_FragColor = vec4(col, alpha);
  }
`;

const SCENE_QUALITY_KEY = 'zyrouter.sceneQuality';
const VALID_SCENE_QUALITIES = ['auto', 'high', 'balanced', 'eco', 'off'];
const QUALITY_PRESETS = {
  high: { maxDpr: 1.5, targetFps: 60, waveSegX: 96, waveSegY: 52, sphereSeg: 48, ringSeg: 96 },
  balanced: { maxDpr: 1.25, targetFps: 42, waveSegX: 64, waveSegY: 36, sphereSeg: 36, ringSeg: 72 },
  eco: { maxDpr: 1.0, targetFps: 24, waveSegX: 40, waveSegY: 22, sphereSeg: 24, ringSeg: 48 }
};

function normalizeSceneQuality(raw) {
  const val = String(raw || '').toLowerCase();
  return VALID_SCENE_QUALITIES.includes(val) ? val : 'auto';
}

function readStoredSceneQuality() {
  try {
    return normalizeSceneQuality(window.localStorage.getItem(SCENE_QUALITY_KEY));
  } catch {
    return 'auto';
  }
}

function writeStoredSceneQuality(mode) {
  try {
    window.localStorage.setItem(SCENE_QUALITY_KEY, normalizeSceneQuality(mode));
  } catch {
    // Ignore storage quota / private browsing errors
  }
}

function isSoftwareGpuRenderer(gl) {
  if (!gl) return true;
  try {
    const ext = gl.getExtension('WEBGL_debug_renderer_info');
    const rendererName = ext ? String(gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) || '') : String(gl.getParameter(gl.RENDERER) || '');
    return /swiftshader|llvmpipe|softpipe|software|microsoft basic render/i.test(rendererName);
  } catch {
    return false;
  }
}

function resolveEffectiveSceneQuality(requestedMode, gl) {
  const mode = normalizeSceneQuality(requestedMode);
  if (mode !== 'auto') return mode;
  const reducedMotion = Boolean(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
  const saveData = Boolean(navigator.connection && navigator.connection.saveData);
  const lowCores = typeof navigator.hardwareConcurrency === 'number' && navigator.hardwareConcurrency > 0 && navigator.hardwareConcurrency <= 2;
  if (reducedMotion || saveData || lowCores || isSoftwareGpuRenderer(gl)) {
    return 'eco';
  }
  return 'balanced';
}

function makeTargetPalette(theme) {
  const p = THEME_PALETTES[theme === 'light' ? 'light' : 'dark'];
  return {
    skyTop: new THREE.Color(p.skyTop),
    skyMid: new THREE.Color(p.skyMid),
    skyLow: new THREE.Color(p.skyLow),
    ribbonTint: new THREE.Color(p.ribbonTint),
    waveA: new THREE.Color(p.waveA),
    waveB: new THREE.Color(p.waveB),
    waveRim: new THREE.Color(p.waveRim),
    crystalTintA: new THREE.Color(p.crystalTintA),
    crystalTintB: new THREE.Color(p.crystalTintB),
    crystalRim: new THREE.Color(p.crystalRim)
  };
}

function createLiquidBackdropController(initialPresetName = 'balanced') {
  const canvas = document.querySelector('#liquid-glass-canvas');
  if (!canvas) return null;

  let activePresetName = QUALITY_PRESETS[initialPresetName] ? initialPresetName : 'balanced';
  let activePreset = QUALITY_PRESETS[activePresetName];

  let renderer;
  try {
    renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: activePresetName !== 'eco',
      alpha: false,
      powerPreference: activePresetName === 'high' ? 'high-performance' : 'default'
    });
  } catch {
    return null;
  }

  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(40, window.innerWidth / Math.max(window.innerHeight, 1), 0.1, 100);
  camera.position.set(0, 0, 14);

  const initialTheme = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
  let desiredPalette = makeTargetPalette(initialTheme);

  const bgUniforms = {
    uTime: { value: 0 },
    uPointer: { value: new THREE.Vector2(0, 0) },
    uPulse: { value: 0 },
    uSkyTop: { value: desiredPalette.skyTop.clone() },
    uSkyMid: { value: desiredPalette.skyMid.clone() },
    uSkyLow: { value: desiredPalette.skyLow.clone() },
    uRibbonTint: { value: desiredPalette.ribbonTint.clone() },
    uIsLight: { value: initialTheme === 'light' ? 1 : 0 }
  };

  const bgGeo = new THREE.PlaneGeometry(2, 2);
  const bgMat = new THREE.ShaderMaterial({
    vertexShader: BG_VERTEX_SHADER,
    fragmentShader: BG_FRAGMENT_SHADER,
    uniforms: bgUniforms,
    depthWrite: false,
    depthTest: false
  });
  const bgMesh = new THREE.Mesh(bgGeo, bgMat);
  bgMesh.frustumCulled = false;
  bgMesh.renderOrder = -20;
  scene.add(bgMesh);

  // Layer 2: Flowing 3D Liquid Glass Ribbon Sheets
  const sculptureGroup = new THREE.Group();
  scene.add(sculptureGroup);

  const waveGeo = new THREE.PlaneGeometry(34, 18, activePreset.waveSegX, activePreset.waveSegY);
  const waveSpecs = [
    { pos: [0, -0.4, -3.5], rot: [-0.82, 0.18, -0.22], amp: 0.72, seed: 0.0, opacity: 0.42 },
    { pos: [0.8, 0.9, -5.2], rot: [-0.95, -0.24, 0.28], amp: 0.56, seed: 2.6, opacity: 0.30 }
  ];

  const waveUniformSets = waveSpecs.map((spec) => {
    const uniforms = {
      uTime: { value: 0 },
      uSeed: { value: spec.seed },
      uAmp: { value: spec.amp },
      uPointer: { value: new THREE.Vector2(0, 0) },
      uWaveA: { value: desiredPalette.waveA.clone() },
      uWaveB: { value: desiredPalette.waveB.clone() },
      uWaveRim: { value: desiredPalette.waveRim.clone() },
      uOpacity: { value: spec.opacity },
      uPulse: { value: 0 },
      uIsLight: { value: initialTheme === 'light' ? 1 : 0 }
    };
    const mat = new THREE.ShaderMaterial({
      vertexShader: WAVE_VERTEX_SHADER,
      fragmentShader: WAVE_FRAGMENT_SHADER,
      uniforms,
      transparent: true,
      side: THREE.DoubleSide,
      depthWrite: false
    });
    const mesh = new THREE.Mesh(waveGeo, mat);
    mesh.position.set(...spec.pos);
    mesh.rotation.set(...spec.rot);
    sculptureGroup.add(mesh);
    return { uniforms, mat, mesh };
  });

  // Layer 3: Crisp Architectural Glass Rings & Lenses
  const sphereGeo = new THREE.SphereGeometry(1, activePreset.sphereSeg, activePreset.sphereSeg);
  const ringGeo = new THREE.TorusGeometry(1, 0.09, Math.round(activePreset.sphereSeg * 0.6), activePreset.ringSeg);

  const crystalSpecs = [
    { geo: ringGeo, pos: [5.2, 2.3, -1.6], scale: 2.25, rot: [0.65, -0.4, 0.2], speed: 0.24, opacity: 0.78 },
    { geo: ringGeo, pos: [-5.1, -2.0, -2.4], scale: 2.55, rot: [-0.45, 0.55, 0.3], speed: -0.19, opacity: 0.62 },
    { geo: sphereGeo, pos: [5.4, 2.3, -1.7], scale: 0.92, rot: [0, 0, 0], speed: 0.16, opacity: 0.68 },
    { geo: sphereGeo, pos: [-4.9, 2.7, -3.4], scale: 1.15, rot: [0, 0, 0], speed: -0.14, opacity: 0.52 }
  ];

  const crystalObjects = crystalSpecs.map((spec, idx) => {
    const uniforms = {
      uTintA: { value: desiredPalette.crystalTintA.clone() },
      uTintB: { value: desiredPalette.crystalTintB.clone() },
      uRimColor: { value: desiredPalette.crystalRim.clone() },
      uOpacity: { value: spec.opacity },
      uPulse: { value: 0 },
      uIsLight: { value: initialTheme === 'light' ? 1 : 0 }
    };
    const mat = new THREE.ShaderMaterial({
      vertexShader: CRYSTAL_VERTEX_SHADER,
      fragmentShader: CRYSTAL_FRAGMENT_SHADER,
      uniforms,
      transparent: true,
      depthWrite: false
    });
    const mesh = new THREE.Mesh(spec.geo, mat);
    mesh.position.set(...spec.pos);
    mesh.rotation.set(...spec.rot);
    mesh.scale.setScalar(spec.scale);
    sculptureGroup.add(mesh);
    return { spec, mesh, mat, uniforms, basePos: new THREE.Vector3(...spec.pos), seed: idx * 1.7 };
  });

  const coreController = createHeroCoreController(initialTheme);

  const pointerTarget = new THREE.Vector2(0, 0);
  const pointerSmooth = new THREE.Vector2(0, 0);
  let activeTheme = initialTheme;
  let pulseEnergy = 0;
  let rafId = 0;
  let lastNow = performance.now();
  let lastRenderNow = 0;
  let elapsed = 0;

  function applyPreset(presetName) {
    activePresetName = QUALITY_PRESETS[presetName] ? presetName : 'balanced';
    activePreset = QUALITY_PRESETS[activePresetName];
    document.documentElement.dataset.liquidEffectiveQuality = activePresetName;
    resize();
  }

  function resize() {
    const w = window.innerWidth;
    const h = Math.max(window.innerHeight, 1);
    const dpr = Math.min(window.devicePixelRatio || 1, activePreset.maxDpr);
    renderer.setPixelRatio(dpr);
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    coreController?.resize();
  }

  function onPointerMove(event) {
    const nx = (event.clientX / Math.max(window.innerWidth, 1)) * 2 - 1;
    const ny = -((event.clientY / Math.max(window.innerHeight, 1)) * 2 - 1);
    pointerTarget.set(nx, ny);
  }

  function setTheme(theme) {
    const next = theme === 'light' ? 'light' : 'dark';
    activeTheme = next;
    desiredPalette = makeTargetPalette(next);
    coreController?.setTheme(next);
  }

  function pulse(kind = 'info') {
    pulseEnergy = Math.min(1.0, pulseEnergy + (kind === 'error' ? 0.45 : 0.75));
    coreController?.pulse();
  }

  const reducedMotionQuery = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)');
  let isReducedMotion = Boolean(reducedMotionQuery?.matches);

  function renderFrame(now) {
    const dt = Math.min(0.05, Math.max(0.001, (now - lastNow) / 1000));
    lastNow = now;
    if (!isReducedMotion) elapsed += dt;

    pointerSmooth.lerp(pointerTarget, Math.min(1, dt * 4.0));
    pulseEnergy = Math.max(0, pulseEnergy - dt * 1.15);

    const lightMixTarget = activeTheme === 'light' ? 1 : 0;
    const colorLerp = Math.min(1, dt * 5.0);

    bgUniforms.uTime.value = elapsed;
    bgUniforms.uPointer.value.copy(pointerSmooth);
    bgUniforms.uPulse.value = pulseEnergy;
    bgUniforms.uIsLight.value += (lightMixTarget - bgUniforms.uIsLight.value) * colorLerp;
    bgUniforms.uSkyTop.value.lerp(desiredPalette.skyTop, colorLerp);
    bgUniforms.uSkyMid.value.lerp(desiredPalette.skyMid, colorLerp);
    bgUniforms.uSkyLow.value.lerp(desiredPalette.skyLow, colorLerp);
    bgUniforms.uRibbonTint.value.lerp(desiredPalette.ribbonTint, colorLerp);

    sculptureGroup.rotation.y = pointerSmooth.x * 0.06;
    sculptureGroup.rotation.x = -pointerSmooth.y * 0.04;

    for (const w of waveUniformSets) {
      w.uniforms.uTime.value = elapsed;
      w.uniforms.uPointer.value.copy(pointerSmooth);
      w.uniforms.uPulse.value = pulseEnergy;
      w.uniforms.uIsLight.value = bgUniforms.uIsLight.value;
      w.uniforms.uWaveA.value.lerp(desiredPalette.waveA, colorLerp);
      w.uniforms.uWaveB.value.lerp(desiredPalette.waveB, colorLerp);
      w.uniforms.uWaveRim.value.lerp(desiredPalette.waveRim, colorLerp);
    }

    for (const obj of crystalObjects) {
      obj.uniforms.uPulse.value = pulseEnergy;
      obj.uniforms.uIsLight.value = bgUniforms.uIsLight.value;
      obj.uniforms.uTintA.value.lerp(desiredPalette.crystalTintA, colorLerp);
      obj.uniforms.uTintB.value.lerp(desiredPalette.crystalTintB, colorLerp);
      obj.uniforms.uRimColor.value.lerp(desiredPalette.crystalRim, colorLerp);

      if (!isReducedMotion) {
        obj.mesh.position.y = obj.basePos.y + Math.sin(elapsed * 0.45 + obj.seed) * 0.25;
        obj.mesh.rotation.x = obj.spec.rot[0] + elapsed * obj.spec.speed * 0.45;
        obj.mesh.rotation.y = obj.spec.rot[1] + elapsed * obj.spec.speed;
      }
    }

    renderer.render(scene, camera);
    coreController?.tick(elapsed, dt, pointerSmooth, isReducedMotion);
  }

  function loop(now) {
    const minIntervalMs = 1000 / Math.max(15, activePreset.targetFps || 42);
    if (!document.hidden && (now - lastRenderNow >= minIntervalMs)) {
      lastRenderNow = now;
      renderFrame(now);
    } else if (document.hidden) {
      lastNow = now;
    }
    rafId = window.requestAnimationFrame(loop);
  }

  applyPreset(activePresetName);
  renderFrame(performance.now());
  window.addEventListener('resize', resize, { passive: true });
  window.addEventListener('pointermove', onPointerMove, { passive: true });
  const handleReducedMotion = (e) => {
    isReducedMotion = e.matches;
    if (readStoredSceneQuality() === 'auto') {
      applyPreset(resolveEffectiveSceneQuality('auto', renderer.getContext()));
    }
  };
  if (reducedMotionQuery?.addEventListener) {
    reducedMotionQuery.addEventListener('change', handleReducedMotion);
  }
  rafId = window.requestAnimationFrame(loop);

  return {
    getGlContext: () => renderer.getContext(),
    setPreset: applyPreset,
    setTheme,
    pulse,
    destroy() {
      if (rafId) window.cancelAnimationFrame(rafId);
      window.removeEventListener('resize', resize);
      window.removeEventListener('pointermove', onPointerMove);
      if (reducedMotionQuery?.removeEventListener) {
        reducedMotionQuery.removeEventListener('change', handleReducedMotion);
      }
      bgGeo.dispose();
      bgMat.dispose();
      waveGeo.dispose();
      for (const w of waveUniformSets) w.mat.dispose();
      sphereGeo.dispose();
      ringGeo.dispose();
      for (const c of crystalObjects) c.mat.dispose();
      renderer.dispose();
      coreController?.destroy();
    }
  };
}

function createHeroCoreController(initialTheme) {
  const canvas = document.querySelector('#overview-three-orb');
  if (!canvas) return null;

  let renderer;
  try {
    renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: true,
      alpha: true,
      powerPreference: 'high-performance'
    });
  } catch {
    return null;
  }

  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(34, 1, 0.1, 40);
  camera.position.set(0, 0, 4.6);

  const makeCorePalette = (theme) => {
    const p = THEME_PALETTES[theme === 'light' ? 'light' : 'dark'];
    return {
      tintA: new THREE.Color(p.coreTintA),
      tintB: new THREE.Color(p.coreTintB),
      rim: new THREE.Color(p.coreRim)
    };
  };

  let targetPalette = makeCorePalette(initialTheme);
  let activeTheme = initialTheme;
  let pulseVal = 0;

  const knotGeo = new THREE.TorusKnotGeometry(0.82, 0.20, 160, 32, 2, 3);
  const knotUniforms = {
    uTintA: { value: targetPalette.tintA.clone() },
    uTintB: { value: targetPalette.tintB.clone() },
    uRimColor: { value: targetPalette.rim.clone() },
    uOpacity: { value: 0.94 },
    uPulse: { value: 0 },
    uIsLight: { value: initialTheme === 'light' ? 1 : 0 }
  };
  const knotMat = new THREE.ShaderMaterial({
    vertexShader: CRYSTAL_VERTEX_SHADER,
    fragmentShader: CRYSTAL_FRAGMENT_SHADER,
    uniforms: knotUniforms,
    transparent: true,
    depthWrite: false
  });
  const knotMesh = new THREE.Mesh(knotGeo, knotMat);
  scene.add(knotMesh);

  const gyroGeo = new THREE.TorusGeometry(1.36, 0.032, 24, 120);
  const gyroUniforms = {
    uTintA: { value: targetPalette.tintB.clone() },
    uTintB: { value: targetPalette.tintA.clone() },
    uRimColor: { value: targetPalette.rim.clone() },
    uOpacity: { value: 0.85 },
    uPulse: { value: 0 },
    uIsLight: { value: initialTheme === 'light' ? 1 : 0 }
  };
  const gyroMat = new THREE.ShaderMaterial({
    vertexShader: CRYSTAL_VERTEX_SHADER,
    fragmentShader: CRYSTAL_FRAGMENT_SHADER,
    uniforms: gyroUniforms,
    transparent: true,
    depthWrite: false
  });
  const gyroMesh = new THREE.Mesh(gyroGeo, gyroMat);
  gyroMesh.rotation.set(0.65, 0.25, 0);
  scene.add(gyroMesh);

  function resize() {
    const rect = canvas.getBoundingClientRect();
    const size = Math.max(88, Math.round(rect.width || 116));
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    renderer.setPixelRatio(dpr);
    renderer.setSize(size, size, false);
    camera.aspect = 1;
    camera.updateProjectionMatrix();
  }

  resize();

  return {
    resize,
    setTheme(theme) {
      activeTheme = theme === 'light' ? 'light' : 'dark';
      targetPalette = makeCorePalette(activeTheme);
    },
    pulse() {
      pulseVal = 1.0;
    },
    tick(elapsed, dt, pointerSmooth, reducedMotion) {
      if (canvas.offsetParent === null) return;
      pulseVal = Math.max(0, pulseVal - dt * 1.35);
      const lerpAmt = Math.min(1, dt * 5);
      const isLightTarget = activeTheme === 'light' ? 1 : 0;

      for (const u of [knotUniforms, gyroUniforms]) {
        u.uPulse.value = pulseVal;
        u.uIsLight.value += (isLightTarget - u.uIsLight.value) * lerpAmt;
        u.uTintA.value.lerp(targetPalette.tintA, lerpAmt);
        u.uTintB.value.lerp(targetPalette.tintB, lerpAmt);
        u.uRimColor.value.lerp(targetPalette.rim, lerpAmt);
      }

      if (!reducedMotion) {
        knotMesh.rotation.y = elapsed * 0.45 + pointerSmooth.x * 0.45;
        knotMesh.rotation.x = elapsed * 0.26 + pointerSmooth.y * 0.35;
        knotMesh.scale.setScalar(1.0 + pulseVal * 0.08);
        gyroMesh.rotation.z = -elapsed * 0.35;
        gyroMesh.rotation.x = 0.65 + Math.sin(elapsed * 0.4) * 0.16;
      }

      renderer.render(scene, camera);
    },
    destroy() {
      knotGeo.dispose();
      knotMat.dispose();
      gyroGeo.dispose();
      gyroMat.dispose();
      renderer.dispose();
    }
  };
}

function bootLiquidScene() {
  if (window.zyLiquidScene) return;

  let controller = null;
  let requestedQuality = readStoredSceneQuality();
  let effectiveQuality = 'fallback';
  let currentTheme = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';

  function syncQualityDataset(mode, eff, webglState) {
    document.documentElement.dataset.liquidQuality = mode;
    document.documentElement.dataset.liquidEffectiveQuality = eff;
    document.documentElement.dataset.liquidWebgl = webglState;
  }

  function applyQuality(mode, persist = true) {
    const normalized = normalizeSceneQuality(mode);
    requestedQuality = normalized;
    if (persist) writeStoredSceneQuality(normalized);
    const canvas = document.querySelector('#liquid-glass-canvas');

    if (normalized === 'off') {
      if (controller) {
        controller.destroy();
        controller = null;
      }
      if (canvas) canvas.style.display = 'none';
      effectiveQuality = 'off';
      syncQualityDataset('off', 'off', 'fallback');
      return effectiveQuality;
    }

    if (canvas) canvas.style.display = '';
    if (!controller) {
      const initialPreset = normalized === 'auto' ? resolveEffectiveSceneQuality('auto', null) : normalized;
      controller = createLiquidBackdropController(initialPreset);
      if (!controller) {
        effectiveQuality = 'fallback';
        syncQualityDataset(normalized, 'fallback', 'fallback');
        return effectiveQuality;
      }
      controller.setTheme(currentTheme);
    }

    const resolved = normalized === 'auto'
      ? resolveEffectiveSceneQuality('auto', controller.getGlContext?.() || null)
      : normalized;
    effectiveQuality = resolved;
    controller.setPreset?.(resolved);
    syncQualityDataset(normalized, resolved, 'active');
    return effectiveQuality;
  }

  window.zyLiquidScene = {
    setTheme(theme) {
      currentTheme = theme === 'light' ? 'light' : 'dark';
      controller?.setTheme(currentTheme);
    },
    pulse(kind = 'info') {
      controller?.pulse(kind);
    },
    setQuality(mode) {
      return applyQuality(mode, true);
    },
    getQuality() {
      return requestedQuality;
    },
    getEffectiveQuality() {
      return effectiveQuality;
    },
    destroy() {
      if (controller) {
        controller.destroy();
        controller = null;
      }
      effectiveQuality = 'off';
      syncQualityDataset(requestedQuality, 'off', 'fallback');
    }
  };

  applyQuality(requestedQuality, false);
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', bootLiquidScene, { once: true });
} else {
  bootLiquidScene();
}
