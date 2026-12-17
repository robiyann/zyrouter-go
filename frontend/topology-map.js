import * as THREE from './vendor/three.module.min.js';

// ==========================================================================
// Zyrouter 3D Dot-Matrix Atmospheric Globe (Cloudflare Radar / VisionOS Style)
// - High-density Fibonacci-sphere land dots sampled from ./assets/earth-land.png
// - Custom GLSL Fresnel atmospheric rim glow (Dark flagship + Light cool tint)
// - Luminous elevated great-circle Bezier arcs + traveling light pulses + node ripples
// - Zero gimmicky 3D satellites; respects prefers-reduced-motion
// ==========================================================================

const EARTH_MASK_URL = './assets/earth-land.png';
let cachedLandSamplerPromise = null;

function loadEarthLandSampler() {
  if (cachedLandSamplerPromise) return cachedLandSamplerPromise;
  cachedLandSamplerPromise = new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onload = () => {
      try {
        const w = 512;
        const h = 256;
        const off = document.createElement('canvas');
        off.width = w;
        off.height = h;
        const ctx = off.getContext('2d', { willReadFrequently: true });
        ctx.drawImage(img, 0, 0, w, h);
        const { data } = ctx.getImageData(0, 0, w, h);
        resolve((lat, lon) => {
          const u = ((lon + 180) % 360 + 360) % 360 / 360;
          const v = Math.min(0.9999, Math.max(0, (90 - lat) / 180));
          const x = Math.min(w - 1, Math.floor(u * w));
          const y = Math.min(h - 1, Math.floor(v * h));
          const idx = (y * w + x) * 4;
          const r = data[idx];
          const g = data[idx + 1];
          const b = data[idx + 2];
          const a = data[idx + 3];
          // earth-land.png encodes continents as bright pixels or opaque mask
          const lum = (r * 0.299 + g * 0.587 + b * 0.114) / 255;
          const alpha = a / 255;
          return alpha > 0.35 && lum > 0.22;
        });
      } catch {
        resolve(null);
      }
    };
    img.onerror = () => resolve(null);
    img.src = EARTH_MASK_URL;
  });
  return cachedLandSamplerPromise;
}

function latLonToVector3(lat, lon, radius = 1) {
  const phi = (90 - Number(lat || 0)) * (Math.PI / 180);
  const theta = (Number(lon || 0) + 180) * (Math.PI / 180);
  return new THREE.Vector3(
    -radius * Math.sin(phi) * Math.cos(theta),
    radius * Math.cos(phi),
    radius * Math.sin(phi) * Math.sin(theta)
  );
}

function greatCircleArcPoints(origin, destination, segments = 64, maxLift = 0.22) {
  if (!origin || !destination) return [];
  const a = latLonToVector3(origin.lat, origin.lon, 1);
  const b = latLonToVector3(destination.lat, destination.lon, 1);
  const angle = a.angleTo(b);
  const sin = Math.sin(angle);
  if (angle <= 0.015 || Math.abs(sin) <= 0.0001) return [];
  const lift = Math.min(maxLift, Math.max(0.06, angle * 0.14));
  const pts = [];
  for (let i = 0; i <= segments; i += 1) {
    const t = i / segments;
    const wA = Math.sin((1 - t) * angle) / sin;
    const wB = Math.sin(t * angle) / sin;
    const p = a.clone().multiplyScalar(wA).addScaledVector(b, wB).normalize();
    p.multiplyScalar(1.012 + Math.sin(Math.PI * t) * lift);
    pts.push(p);
  }
  return pts;
}

function createSoftDotTexture() {
  const size = 64;
  const c = document.createElement('canvas');
  c.width = size;
  c.height = size;
  const ctx = c.getContext('2d');
  const g = ctx.createRadialGradient(size / 2, size / 2, 0, size / 2, size / 2, size / 2);
  g.addColorStop(0, 'rgba(255,255,255,1)');
  g.addColorStop(0.45, 'rgba(255,255,255,0.85)');
  g.addColorStop(0.8, 'rgba(255,255,255,0.2)');
  g.addColorStop(1, 'rgba(255,255,255,0)');
  ctx.fillStyle = g;
  ctx.fillRect(0, 0, size, size);
  const tex = new THREE.CanvasTexture(c);
  tex.needsUpdate = true;
  return tex;
}

function escapeSafe(str) {
  return String(str ?? '').replace(/[&<>'"]/g, (ch) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;'
  }[ch]));
}

function isLightTheme() {
  return document.documentElement.dataset.theme === 'light';
}

function prefersReducedMotion() {
  return Boolean(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
}

class DotMatrixGlobeController {
  constructor(canvas, overlayEl, options = {}) {
    this.canvas = canvas;
    this.overlayEl = overlayEl;
    this.statusHudEl = options.statusHudEl || null;
    this.isOverviewHero = Boolean(options.isOverviewHero);
    this.autoOrbit = options.autoOrbit !== undefined ? Boolean(options.autoOrbit) : this.isOverviewHero;
    this.onManualInput = options.onManualInput || null;

    this.destroyed = false;
    this.paused = false;
    this.rafId = null;
    this.lastTime = performance.now();

    this.scene = new THREE.Scene();
    this.camera = new THREE.PerspectiveCamera(this.isOverviewHero ? 34 : 38, 1, 0.1, 100);
    this.defaultZoom = this.isOverviewHero ? 3.88 : 3.95;
    this.targetZoom = this.defaultZoom;
    this.camera.position.set(0, this.isOverviewHero ? 0.06 : 0.06, this.defaultZoom);

    this.renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: true,
      alpha: true,
      powerPreference: 'high-performance',
    });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));

    this.worldGroup = new THREE.Group();
    this.scene.add(this.worldGroup);

    // Center initial view around Asia-Pacific / Europe / US arc corridor
    const initCenter = latLonToVector3(18, 95, 1);
    this.defaultRotY = Math.atan2(-initCenter.x, initCenter.z);
    this.defaultRotX = 0.24;
    this.targetRotY = this.defaultRotY;
    this.targetRotX = this.defaultRotX;
    this.worldGroup.rotation.y = this.targetRotY;
    this.worldGroup.rotation.x = this.targetRotX;

    this.dotTexture = createSoftDotTexture();
    this.landPoints = null;
    this.oceanCore = null;
    this.graticule = null;
    this.atmosphereMesh = null;

    this.nodesGroup = new THREE.Group();
    this.arcsGroup = new THREE.Group();
    this.pulsesGroup = new THREE.Group();
    this.ripplesGroup = new THREE.Group();
    this.selectedGroup = new THREE.Group();
    this.worldGroup.add(this.nodesGroup, this.arcsGroup, this.pulsesGroup, this.ripplesGroup, this.selectedGroup);

    this.activePulses = [];
    this.activeRipples = [];
    this.overlayPins = [];
    this.overlayPinNodes = [];
    this._tmpWorld = new THREE.Vector3();
    this._tmpNorm = new THREE.Vector3();
    this._tmpToCam = new THREE.Vector3();
    this._tmpProj = new THREE.Vector3();
    this.selectedRoute = null;
    this.mapData = {};
    this.filterModel = 'all';

    this.isDragging = false;
    this.lastPointer = { x: 0, y: 0 };
    this.velY = 0;
    this.velX = 0;

    this._buildCoreSphere();
    this._buildGraticule();
    this._buildAtmosphere();
    this._buildLandDotMatrix();
    this._applyThemePalette();
    this._bindInteractions();
    this._handleResize();

    this._resizeObserver = typeof ResizeObserver === 'function'
      ? new ResizeObserver(() => this._handleResize())
      : null;
    this._resizeObserver?.observe(canvas.parentElement || canvas);

    this._themeObserver = new MutationObserver(() => this._applyThemePalette());
    this._themeObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-theme'],
    });

    this._loop(performance.now());
  }

  _buildCoreSphere() {
    const geo = new THREE.SphereGeometry(0.994, 64, 64);
    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uCoreColor: { value: new THREE.Color(0x090b0f) },
        uRimColor: { value: new THREE.Color(0x8c9cb3) },
        uRimIntensity: { value: 0.24 },
      },
      vertexShader: `
        varying vec3 vNormal;
        varying vec3 vViewPos;
        void main() {
          vNormal = normalize(normalMatrix * normal);
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vViewPos = -mv.xyz;
          gl_Position = projectionMatrix * mv;
        }
      `,
      fragmentShader: `
        uniform vec3 uCoreColor;
        uniform vec3 uRimColor;
        uniform float uRimIntensity;
        varying vec3 vNormal;
        varying vec3 vViewPos;
        void main() {
          vec3 N = normalize(vNormal);
          vec3 V = normalize(vViewPos);
          float ndotv = clamp(dot(N, V), 0.0, 1.0);
          float fresnel = pow(1.0 - ndotv, 3.2);
          vec3 col = mix(uCoreColor, uRimColor, fresnel * uRimIntensity);
          gl_FragColor = vec4(col, 1.0);
        }
      `,
      transparent: false,
      depthWrite: true,
      depthTest: true,
    });
    this.oceanCore = new THREE.Mesh(geo, mat);
    this.oceanCore.renderOrder = 0;
    this.worldGroup.add(this.oceanCore);
  }

  _buildAtmosphere() {
    const geo = new THREE.SphereGeometry(1.13, 64, 64);
    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uGlowColor: { value: new THREE.Color(0x8e9fb6) },
        uOpacity: { value: 0.22 },
      },
      vertexShader: `
        varying vec3 vNormal;
        varying vec3 vViewPos;
        void main() {
          vNormal = normalize(normalMatrix * normal);
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vViewPos = -mv.xyz;
          gl_Position = projectionMatrix * mv;
        }
      `,
      fragmentShader: `
        uniform vec3 uGlowColor;
        uniform float uOpacity;
        varying vec3 vNormal;
        varying vec3 vViewPos;
        void main() {
          float inward = clamp(-dot(normalize(vNormal), normalize(vViewPos)), 0.0, 1.0);
          float falloff = pow(inward, 4.4) * smoothstep(0.0, 0.36, inward);
          float alpha = clamp(falloff * uOpacity, 0.0, 0.30);
          gl_FragColor = vec4(uGlowColor, alpha);
        }
      `,
      side: THREE.BackSide,
      blending: THREE.NormalBlending,
      transparent: true,
      depthWrite: false,
      depthTest: true,
    });
    this.atmosphereMesh = new THREE.Mesh(geo, mat);
    this.atmosphereMesh.renderOrder = 1;
    this.worldGroup.add(this.atmosphereMesh);
  }

  _buildGraticule() {
    const pts = [];
    const r = 0.998;
    // Latitude rings every 30 deg
    for (let lat = -60; lat <= 60; lat += 30) {
      for (let lon = -180; lon < 180; lon += 4) {
        pts.push(latLonToVector3(lat, lon, r), latLonToVector3(lat, lon + 4, r));
      }
    }
    // Meridian arcs every 30 deg
    for (let lon = -180; lon < 180; lon += 30) {
      for (let lat = -84; lat < 84; lat += 4) {
        pts.push(latLonToVector3(lat, lon, r), latLonToVector3(lat + 4, lon, r));
      }
    }
    const geo = new THREE.BufferGeometry().setFromPoints(pts);
    const mat = new THREE.LineBasicMaterial({
      color: 0x94a3b8,
      transparent: true,
      opacity: 0.055,
      depthWrite: false,
    });
    this.graticule = new THREE.LineSegments(geo, mat);
    this.graticule.renderOrder = 1;
    this.worldGroup.add(this.graticule);
  }

  async _buildLandDotMatrix() {
    const sampler = await loadEarthLandSampler();
    if (this.destroyed) return;

    const totalSamples = 24000;
    const goldenAngle = Math.PI * (3 - Math.sqrt(5));
    const positions = [];
    const brightness = [];

    for (let i = 0; i < totalSamples; i += 1) {
      const y = 1 - (i / (totalSamples - 1)) * 2;
      const radiusAtY = Math.sqrt(Math.max(0, 1 - y * y));
      const theta = goldenAngle * i;
      const x = Math.cos(theta) * radiusAtY;
      const z = Math.sin(theta) * radiusAtY;

      const lat = Math.asin(Math.max(-1, Math.min(1, y))) * (180 / Math.PI);
      if (lat < -62) continue; // Skip dense polar ice cap band to keep continents crisp
      const lon = Math.atan2(z, -x) * (180 / Math.PI) - 180;
      const normLon = ((lon + 540) % 360) - 180;

      const isLand = sampler ? sampler(lat, normLon) : (Math.abs(lat) < 60 && ((i % 3) === 0));
      if (!isLand) continue;

      const pos = latLonToVector3(lat, normLon, 1.005);
      positions.push(pos.x, pos.y, pos.z);

      const shade = 0.78 + ((Math.sin(lat * 0.45) * Math.cos(normLon * 0.25) + 1) * 0.11);
      brightness.push(shade);
    }

    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.Float32BufferAttribute(positions, 3));
    geo.setAttribute('aShade', new THREE.Float32BufferAttribute(brightness, 1));

    const mat = new THREE.ShaderMaterial({
      uniforms: {
        uColor: { value: new THREE.Color(0xd5dde8) },
        uOpacity: { value: 0.88 },
        uSize: { value: this.isOverviewHero ? 3.2 : 3.6 },
        uPixelRatio: { value: Math.min(window.devicePixelRatio || 1, 2) },
      },
      vertexShader: `
        attribute float aShade;
        uniform float uSize;
        uniform float uPixelRatio;
        varying float vFacing;
        varying float vShade;
        void main() {
          vec3 n = normalize(normalMatrix * normalize(position));
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vec3 v = normalize(-mv.xyz);
          vFacing = dot(n, v);
          vShade = aShade;
          gl_Position = projectionMatrix * mv;
          float perspectiveScale = clamp(3.6 / max(-mv.z, 1.0), 0.65, 1.65);
          gl_PointSize = uSize * uPixelRatio * perspectiveScale;
        }
      `,
      fragmentShader: `
        uniform vec3 uColor;
        uniform float uOpacity;
        varying float vFacing;
        varying float vShade;
        void main() {
          // Discard back-hemisphere & grazing silhouette dots so they never clump into white bands
          if (vFacing <= 0.08) discard;
          float d = length(gl_PointCoord - vec2(0.5));
          if (d > 0.5) discard;
          float circle = 1.0 - smoothstep(0.28, 0.5, d);
          float limbFade = smoothstep(0.08, 0.42, vFacing);
          float alpha = circle * limbFade * uOpacity * vShade;
          gl_FragColor = vec4(uColor, alpha);
        }
      `,
      blending: THREE.NormalBlending,
      transparent: true,
      depthWrite: false,
      depthTest: true,
    });

    if (this.landPoints) {
      this.worldGroup.remove(this.landPoints);
      this.landPoints.geometry.dispose();
      this.landPoints.material.dispose();
    }
    this.landPoints = new THREE.Points(geo, mat);
    this.landPoints.renderOrder = 2;
    this.worldGroup.add(this.landPoints);
    this._applyThemePalette();
  }

  _applyThemePalette() {
    const light = isLightTheme();
    if (this.oceanCore?.material?.uniforms) {
      this.oceanCore.material.uniforms.uCoreColor.value.setHex(light ? 0xe7ebf1 : 0x0a0c10);
      this.oceanCore.material.uniforms.uRimColor.value.setHex(light ? 0x64748b : 0x9aa8bd);
      this.oceanCore.material.uniforms.uRimIntensity.value = light ? 0.16 : 0.24;
    }
    if (this.atmosphereMesh?.material?.uniforms) {
      this.atmosphereMesh.material.uniforms.uGlowColor.value.setHex(light ? 0x94a3b8 : 0x8e9fb6);
      this.atmosphereMesh.material.uniforms.uOpacity.value = light ? 0.14 : 0.22;
    }
    if (this.graticule?.material) {
      this.graticule.material.color.setHex(light ? 0x64748b : 0x94a3b8);
      this.graticule.material.opacity = light ? 0.085 : 0.055;
    }
    if (this.landPoints?.material?.uniforms) {
      this.landPoints.material.uniforms.uColor.value.setHex(light ? 0x334155 : 0xd5dde8);
      this.landPoints.material.uniforms.uOpacity.value = light ? 0.82 : 0.88;
    }
  }

  _bindInteractions() {
    const el = this.canvas;
    const onDown = (e) => {
      this.isDragging = true;
      this.lastPointer = { x: e.clientX, y: e.clientY };
      this.velX = 0;
      this.velY = 0;
      el.setPointerCapture?.(e.pointerId);
      if (typeof this.onManualInput === 'function') this.onManualInput();
    };
    const onMove = (e) => {
      if (!this.isDragging) return;
      const dx = e.clientX - this.lastPointer.x;
      const dy = e.clientY - this.lastPointer.y;
      this.lastPointer = { x: e.clientX, y: e.clientY };
      this.targetRotY += dx * 0.0055;
      this.targetRotX = Math.max(-0.95, Math.min(0.95, this.targetRotX + dy * 0.0045));
      this.velY = dx * 0.0006;
      this.velX = dy * 0.0005;
    };
    const onUp = (e) => {
      this.isDragging = false;
      el.releasePointerCapture?.(e.pointerId);
    };
    const onWheel = (e) => {
      if (this.isOverviewHero) return; // Keep Overview scroll smooth for page scrolling
      e.preventDefault();
      this.targetZoom = Math.max(2.35, Math.min(5.6, this.targetZoom + e.deltaY * 0.0022));
      if (typeof this.onManualInput === 'function') this.onManualInput();
    };

    el.addEventListener('pointerdown', onDown);
    el.addEventListener('pointermove', onMove);
    el.addEventListener('pointerup', onUp);
    el.addEventListener('pointercancel', onUp);
    el.addEventListener('wheel', onWheel, { passive: false });

    this._unbind = () => {
      el.removeEventListener('pointerdown', onDown);
      el.removeEventListener('pointermove', onMove);
      el.removeEventListener('pointerup', onUp);
      el.removeEventListener('pointercancel', onUp);
      el.removeEventListener('wheel', onWheel);
    };
  }

  _handleResize() {
    if (this.destroyed) return;
    const parent = this.canvas.parentElement;
    const w = Math.max(200, parent ? parent.clientWidth : this.canvas.clientWidth || 640);
    const h = Math.max(200, parent ? parent.clientHeight : this.canvas.clientHeight || 380);
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    const pr = Math.min(window.devicePixelRatio || 1, 2);
    this.renderer.setPixelRatio(pr);
    this.renderer.setSize(w, h, false);
    if (this.landPoints?.material?.uniforms?.uPixelRatio) {
      this.landPoints.material.uniforms.uPixelRatio.value = pr;
    }
  }

  setPaused(paused) {
    this.paused = Boolean(paused);
    if (!this.paused) {
      this.lastTime = performance.now();
      this._handleResize();
    }
  }

  setAutoOrbit(enabled) {
    this.autoOrbit = Boolean(enabled);
  }

  resetCamera() {
    this.targetRotY = this.defaultRotY;
    this.targetRotX = this.defaultRotX;
    this.targetZoom = this.defaultZoom;
  }

  _shortestYaw(target) {
    let diff = (target - this.targetRotY) % (Math.PI * 2);
    if (diff > Math.PI) diff -= Math.PI * 2;
    if (diff < -Math.PI) diff += Math.PI * 2;
    return this.targetRotY + diff;
  }

  focusCoordinates(lat, lon) {
    const vec = latLonToVector3(lat, lon, 1);
    const yaw = Math.atan2(-vec.x, vec.z);
    this.targetRotY = this._shortestYaw(yaw);
    this.targetRotX = Math.max(-0.78, Math.min(0.78, (Number(lat || 0) * Math.PI) / 210));
  }

  _disposeObjectTree(obj) {
    if (!obj) return;
    const visit = (node) => {
      node.geometry?.dispose?.();
      if (Array.isArray(node.material)) node.material.forEach((m) => m.dispose?.());
      else node.material?.dispose?.();
    };
    if (typeof obj.traverse === 'function') obj.traverse(visit);
    else visit(obj);
  }

  _clearGroup(group) {
    while (group.children.length > 0) {
      const child = group.children.pop();
      this._disposeObjectTree(child);
    }
  }

  _addBeacon(lat, lon, colorHex, scale = 1) {
    const pos = latLonToVector3(lat, lon, 1.014);
    const dotGeo = new THREE.SphereGeometry(0.016 * scale, 12, 12);
    const dotMat = new THREE.MeshBasicMaterial({ color: colorHex });
    const dot = new THREE.Mesh(dotGeo, dotMat);
    dot.position.copy(pos);

    const haloGeo = new THREE.RingGeometry(0.022 * scale, 0.036 * scale, 24);
    const haloMat = new THREE.MeshBasicMaterial({
      color: colorHex,
      side: THREE.DoubleSide,
      transparent: true,
      opacity: 0.55,
      depthWrite: false,
    });
    const halo = new THREE.Mesh(haloGeo, haloMat);
    halo.position.copy(pos);
    halo.lookAt(pos.clone().multiplyScalar(2));

    this.nodesGroup.add(dot, halo);
  }

  _spawnRipple(lat, lon, colorHex, force = false) {
    if (prefersReducedMotion() && !force) return;
    const pos = latLonToVector3(lat, lon, 1.015);
    const geo = new THREE.RingGeometry(0.018, 0.028, 28);
    const mat = new THREE.MeshBasicMaterial({
      color: colorHex,
      side: THREE.DoubleSide,
      transparent: true,
      opacity: 0.85,
      depthWrite: false,
    });
    const mesh = new THREE.Mesh(geo, mat);
    mesh.position.copy(pos);
    mesh.lookAt(pos.clone().multiplyScalar(2));
    this.ripplesGroup.add(mesh);
    this.activeRipples.push({ mesh, age: 0, duration: 1.5 });
  }

  setData(mapData = {}, filterModel = 'all') {
    this.mapData = mapData || {};
    this.filterModel = filterModel || 'all';
    this._clearGroup(this.nodesGroup);
    this._clearGroup(this.arcsGroup);
    this.overlayPins = [];

    const events = Array.isArray(this.mapData.events) ? this.mapData.events : [];
    const providers = Array.isArray(this.mapData.providers) ? this.mapData.providers : [];
    const filtered = this.filterModel !== 'all'
      ? events.filter((e) => String(e.model || '').toLowerCase() === this.filterModel.toLowerCase())
      : events;

    const seenEndpoints = new Set();
    const seenArcs = new Set();

    // 1. Render provider hubs (estimated regions)
    for (const p of providers) {
      const lat = Number(p?.lat ?? p?.geo?.lat);
      const lon = Number(p?.lon ?? p?.geo?.lon);
      if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;
      const key = `p:${lat.toFixed(1)},${lon.toFixed(1)}`;
      if (seenEndpoints.has(key)) continue;
      seenEndpoints.add(key);
      const active = Number(p.active || 0) > 0;
      this._addBeacon(lat, lon, active ? 0xe2e8f0 : 0x64748b, active ? 0.95 : 0.75);
      if (!this.isOverviewHero) {
        this.overlayPins.push({
          lat,
          lon,
          label: p.name || p.region || 'Provider',
          kind: 'provider',
        });
      }
    }

    // 2. Render recent observed/estimated request arcs (up to 16 distinct corridors)
    for (const ev of filtered.slice(0, 32)) {
      const origin = ev?.geo && !ev.geo.isPrivate && ev.geo.resolved && Number.isFinite(Number(ev.geo.lat)) && Number.isFinite(Number(ev.geo.lon))
        ? { lat: Number(ev.geo.lat), lon: Number(ev.geo.lon) }
        : null;
      const dest = ev?.providerGeo && Number.isFinite(Number(ev.providerGeo.lat)) && Number.isFinite(Number(ev.providerGeo.lon))
        ? { lat: Number(ev.providerGeo.lat), lon: Number(ev.providerGeo.lon) }
        : null;

      const isErr = String(ev?.status || '').startsWith('4') || String(ev?.status || '').startsWith('5') || ev?.status === 'error';
      const arcColor = isErr ? 0xe56b6f : 0xcbd5e1;

      if (origin) {
        const ok = `c:${origin.lat.toFixed(1)},${origin.lon.toFixed(1)}`;
        if (!seenEndpoints.has(ok)) {
          seenEndpoints.add(ok);
          this._addBeacon(origin.lat, origin.lon, isErr ? 0xe56b6f : 0xe2e8f0, 0.82);
          if (!this.isOverviewHero && this.overlayPins.length < 10) {
            const label = [ev.geo.city, ev.geo.countryCode].filter(Boolean).join(', ') || 'Client';
            this.overlayPins.push({ lat: origin.lat, lon: origin.lon, label, kind: isErr ? 'error' : 'client' });
          }
        }
      }

      if (origin && dest) {
        const ak = `${origin.lat.toFixed(1)},${origin.lon.toFixed(1)}->${dest.lat.toFixed(1)},${dest.lon.toFixed(1)}`;
        if (!seenArcs.has(ak) && seenArcs.size < 16) {
          seenArcs.add(ak);
          const pts = greatCircleArcPoints(origin, dest, 56);
          if (pts.length) {
            const geo = new THREE.BufferGeometry().setFromPoints(pts);
            const mat = new THREE.LineBasicMaterial({
              color: arcColor,
              transparent: true,
              opacity: this.isOverviewHero ? 0.36 : 0.34,
            });
            this.arcsGroup.add(new THREE.Line(geo, mat));
            if (this.activePulses.length < 5) {
              this._enqueuePulse(pts, arcColor, origin, dest, true);
            }
          }
        }
      }
    }

    // 3. Fallback showcase hubs in Overview when no public geo coordinates exist yet
    if (this.isOverviewHero && seenArcs.size === 0) {
      const showcaseHubs = [
        { lat: 1.35, lon: 103.82 },   // Singapore
        { lat: 35.68, lon: 139.69 },  // Tokyo
        { lat: 37.77, lon: -122.42 }, // US West
        { lat: 39.04, lon: -77.49 },  // US East
        { lat: 50.11, lon: 8.68 },    // Frankfurt
      ];
      showcaseHubs.forEach((h) => this._addBeacon(h.lat, h.lon, 0xdbe3ef, 0.85));
      const pairs = [[0, 1], [1, 2], [2, 3], [3, 4], [4, 0]];
      for (const [i, j] of pairs) {
        const pts = greatCircleArcPoints(showcaseHubs[i], showcaseHubs[j], 56);
        if (!pts.length) continue;
        const geo = new THREE.BufferGeometry().setFromPoints(pts);
        const mat = new THREE.LineBasicMaterial({
          color: 0xcbd5e1,
          transparent: true,
          opacity: 0.28,
        });
        this.arcsGroup.add(new THREE.Line(geo, mat));
        this._enqueuePulse(pts, 0xe2e8f0, showcaseHubs[i], showcaseHubs[j], true);
      }
    }

    this._syncLiveHud();
  }

  setSelectedRoute(route, focus = false) {
    this.selectedRoute = route || null;
    this._clearGroup(this.selectedGroup);
    if (!route) return;

    const { origin, destination } = route;
    if (origin && destination) {
      const pts = greatCircleArcPoints(origin, destination, 72, 0.26);
      if (pts.length) {
        const geo = new THREE.BufferGeometry().setFromPoints(pts);
        const mat = new THREE.LineBasicMaterial({
          color: 0x9ad0ff,
          transparent: true,
          opacity: 0.95,
        });
        this.selectedGroup.add(new THREE.Line(geo, mat));
        this._enqueuePulse(pts, 0xffffff, origin, destination, false);
      }
      if (focus) {
        this.focusCoordinates((origin.lat + destination.lat) / 2, (origin.lon + destination.lon) / 2);
      }
    } else if (focus && (origin || destination)) {
      const pt = origin || destination;
      this.focusCoordinates(pt.lat, pt.lon);
    }
  }

  _enqueuePulse(points, colorHex, origin, dest, loop = false) {
    if (!points || points.length < 2 || (loop && prefersReducedMotion())) return;
    const headGeo = new THREE.SphereGeometry(0.014, 10, 10);
    const headMat = new THREE.MeshBasicMaterial({ color: 0xffffff });
    const head = new THREE.Mesh(headGeo, headMat);
    head.position.copy(points[0]);

    const glowMat = new THREE.SpriteMaterial({
      map: this.dotTexture,
      color: colorHex,
      transparent: true,
      opacity: 0.72,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
    });
    const glow = new THREE.Sprite(glowMat);
    glow.scale.set(0.075, 0.075, 1);
    head.add(glow);

    this.pulsesGroup.add(head);
    this.activePulses.push({
      mesh: head,
      points,
      t: loop ? Math.random() : 0,
      speed: loop ? (0.18 + Math.random() * 0.12) : 0.62,
      loop,
      origin,
      dest,
      colorHex,
    });
  }

  showEstimatedRequestPulse(route, tone = 'ok') {
    if (!route?.origin || !route?.destination) return false;
    const pts = greatCircleArcPoints(route.origin, route.destination, 64, 0.24);
    if (!pts.length) return false;
    const colorHex = tone === 'error' ? 0xf87171 : tone === 'ok' ? 0x34d399 : 0x3b9eff;
    this._spawnRipple(route.origin.lat, route.origin.lon, colorHex);
    this._enqueuePulse(pts, colorHex, route.origin, route.destination, false);
    return true;
  }

  pulseLiveRequest(ev = {}) {
    const origin = ev?.geo && !ev.geo.isPrivate && Number.isFinite(Number(ev.geo.lat))
      ? { lat: Number(ev.geo.lat), lon: Number(ev.geo.lon) }
      : { lat: 1.35, lon: 103.82 };
    const dest = ev?.providerGeo && Number.isFinite(Number(ev.providerGeo.lat))
      ? { lat: Number(ev.providerGeo.lat), lon: Number(ev.providerGeo.lon) }
      : { lat: 37.77, lon: -122.42 };
    const isErr = String(ev?.status || '').startsWith('4') || String(ev?.status || '').startsWith('5') || ev?.status === 'error';
    return this.showEstimatedRequestPulse({ origin, destination: dest }, isErr ? 'error' : 'ok');
  }

  getActiveCometCount() {
    return this.activePulses.length;
  }

  getCometOrigins() {
    return this.activePulses.map((p) => p.origin).filter(Boolean);
  }

  _syncLiveHud() {
    if (!this.statusHudEl) return;
    const events = Array.isArray(this.mapData?.events) ? this.mapData.events : [];
    const active = Number(this.mapData?.stats?.activeCount || 0);
    this.statusHudEl.innerHTML = `
      <div class="topo3d-hud-pill">${events.length} recent routes</div>
      ${active > 0 ? `<div class="topo3d-hud-pill">${active} active now</div>` : ''}
    `;
  }

  _updateOverlayLabels() {
    if (!this.overlayEl || this.isOverviewHero) return;
    if (!this.overlayPins.length) {
      for (const node of this.overlayPinNodes) {
        if (node.style.display !== 'none') node.style.display = 'none';
      }
      return;
    }

    const w = this.canvas.clientWidth;
    const h = this.canvas.clientHeight;
    if (!w || !h) return;

    const placed = [];
    let activeIdx = 0;

    for (const pin of this.overlayPins) {
      const localPos = pin._localVec || (pin._localVec = latLonToVector3(pin.lat, pin.lon, 1.03));
      const worldPos = this._tmpWorld.copy(localPos).applyMatrix4(this.worldGroup.matrixWorld);
      const normal = this._tmpNorm.copy(worldPos).normalize();
      const toCam = this._tmpToCam.copy(this.camera.position).sub(worldPos).normalize();
      if (normal.dot(toCam) < 0.22) continue;

      const proj = this._tmpProj.copy(worldPos).project(this.camera);
      if (proj.z > 1) continue;
      const sx = (proj.x * 0.5 + 0.5) * w;
      const sy = (-proj.y * 0.5 + 0.5) * h;
      const label = String(pin.label || '');
      const hw = Math.max(66, (label.length * 7.4 + 34) * 0.5);
      const minX = (this.isOverviewHero && w > 960) ? 330 + hw : 16 + hw;
      const maxX = (this.isOverviewHero && w > 960) ? w - 342 - hw : w - 16 - hw;
      if (sx < minX || sx > maxX || sy < 52 || sy > h - 52) continue;

      // Avoid overlapping screen-space floating pills
      const collides = placed.some((p) => Math.abs(p.x - sx) < (p.hw + hw + 10) && Math.abs(p.y - sy) < 34);
      if (collides) continue;
      placed.push({ x: sx, y: sy, hw });

      let el = this.overlayPinNodes[activeIdx];
      if (!el || el.parentElement !== this.overlayEl) {
        el = document.createElement('div');
        this.overlayEl.appendChild(el);
        this.overlayPinNodes[activeIdx] = el;
      }
      const nextClass = `topo3d-pin is-${pin.kind}`;
      if (el.className !== nextClass) el.className = nextClass;
      if (el.textContent !== label) el.textContent = label;
      if (el.style.display === 'none') el.style.display = '';
      el.style.left = `${sx.toFixed(1)}px`;
      el.style.top = `${sy.toFixed(1)}px`;
      activeIdx += 1;
    }

    for (let i = activeIdx; i < this.overlayPinNodes.length; i += 1) {
      const node = this.overlayPinNodes[i];
      if (node && node.style.display !== 'none') node.style.display = 'none';
    }
  }

  _loop(now) {
    if (this.destroyed) return;
    this.rafId = requestAnimationFrame((t) => this._loop(t));
    if (this.paused || document.hidden) return;

    const dt = Math.min(0.05, Math.max(0.001, (now - this.lastTime) / 1000));
    this.lastTime = now;

    if (!this.isDragging) {
      if (this.autoOrbit) {
        const orbitScale = prefersReducedMotion() ? 0.35 : 1.0;
        this.targetRotY += dt * (this.isOverviewHero ? 0.11 : 0.16) * orbitScale;
      }
      this.targetRotY += this.velY;
      this.targetRotX = Math.max(-0.95, Math.min(0.95, this.targetRotX + this.velX));
      this.velY *= 0.92;
      this.velX *= 0.92;
    }

    const lerp = Math.min(1, dt * 7.5);
    this.worldGroup.rotation.y += (this.targetRotY - this.worldGroup.rotation.y) * lerp;
    this.worldGroup.rotation.x += (this.targetRotX - this.worldGroup.rotation.x) * lerp;
    this.camera.position.z += (this.targetZoom - this.camera.position.z) * lerp;

    // Advance traveling light pulses
    for (let i = this.activePulses.length - 1; i >= 0; i -= 1) {
      const p = this.activePulses[i];
      p.t += dt * p.speed;
      if (p.t >= 1) {
        if (p.dest) this._spawnRipple(p.dest.lat, p.dest.lon, p.colorHex, !p.loop);
        if (p.loop) {
          p.t = 0;
        } else {
          this.pulsesGroup.remove(p.mesh);
          this._disposeObjectTree(p.mesh);
          this.activePulses.splice(i, 1);
          continue;
        }
      }
      const idx = Math.min(p.points.length - 1, Math.floor(p.t * (p.points.length - 1)));
      p.mesh.position.copy(p.points[idx]);
    }

    // Advance concentric ripples
    for (let i = this.activeRipples.length - 1; i >= 0; i -= 1) {
      const r = this.activeRipples[i];
      r.age += dt;
      const frac = r.age / r.duration;
      if (frac >= 1) {
        this.ripplesGroup.remove(r.mesh);
        r.mesh.geometry?.dispose?.();
        r.mesh.material?.dispose?.();
        this.activeRipples.splice(i, 1);
        continue;
      }
      const s = 1 + frac * 3.8;
      r.mesh.scale.set(s, s, 1);
      r.mesh.material.opacity = (1 - frac) * 0.72;
    }

    this.renderer.render(this.scene, this.camera);
    this._updateOverlayLabels();
  }

  destroy() {
    this.destroyed = true;
    if (this.rafId) cancelAnimationFrame(this.rafId);
    this._unbind?.();
    this._resizeObserver?.disconnect?.();
    this._themeObserver?.disconnect?.();
    this._clearGroup(this.nodesGroup);
    this._clearGroup(this.arcsGroup);
    this._clearGroup(this.pulsesGroup);
    this._clearGroup(this.ripplesGroup);
    this._clearGroup(this.selectedGroup);
    this.landPoints?.geometry?.dispose?.();
    this.landPoints?.material?.dispose?.();
    this.oceanCore?.geometry?.dispose?.();
    this.oceanCore?.material?.dispose?.();
    this.atmosphereMesh?.geometry?.dispose?.();
    this.atmosphereMesh?.material?.dispose?.();
    this.graticule?.geometry?.dispose?.();
    this.graticule?.material?.dispose?.();
    this.dotTexture?.dispose?.();
    this.renderer?.dispose?.();
  }
}

let topologyInstance = null;
let overviewInstance = null;

function renderFallback2D(canvas, overlayEl) {
  if (!canvas) return;
  const ctx = canvas.getContext('2d');
  if (!ctx) return;
  const w = canvas.clientWidth || 640;
  const h = canvas.clientHeight || 360;
  canvas.width = w;
  canvas.height = h;
  ctx.clearRect(0, 0, w, h);
  const cx = w / 2;
  const cy = h / 2;
  const r = Math.min(w, h) * 0.36;
  const grad = ctx.createRadialGradient(cx, cy, r * 0.15, cx, cy, r * 1.15);
  grad.addColorStop(0, 'rgba(59, 158, 255, 0.22)');
  grad.addColorStop(0.7, 'rgba(14, 21, 35, 0.8)');
  grad.addColorStop(1, 'rgba(59, 158, 255, 0)');
  ctx.fillStyle = grad;
  ctx.beginPath();
  ctx.arc(cx, cy, r * 1.15, 0, Math.PI * 2);
  ctx.fill();
  ctx.strokeStyle = 'rgba(59, 158, 255, 0.4)';
  ctx.lineWidth = 1.5;
  ctx.beginPath();
  ctx.arc(cx, cy, r, 0, Math.PI * 2);
  ctx.stroke();
  if (overlayEl) overlayEl.innerHTML = '';
}

window.zyTopologyMap = {
  mount(canvas, overlayEl, mapData = {}, filterModel = 'all', options = {}) {
    if (!canvas) return;
    if (topologyInstance) topologyInstance.destroy();
    if (overviewInstance) overviewInstance.setPaused(true);
    try {
      topologyInstance = new DotMatrixGlobeController(canvas, overlayEl, {
        ...options,
        isOverviewHero: false,
      });
      topologyInstance.setData(mapData, filterModel);
    } catch (err) {
      console.warn('[zyrouter] WebGL globe fallback:', err);
      renderFallback2D(canvas, overlayEl);
    }
  },
  mountOverview(canvas, overlayEl, mapData = {}, options = {}) {
    if (!canvas) return;
    if (overviewInstance && overviewInstance.canvas === canvas && !overviewInstance.destroyed) {
      overviewInstance.setPaused(false);
      overviewInstance.setData(mapData, 'all');
      return;
    }
    if (overviewInstance) overviewInstance.destroy();
    try {
      overviewInstance = new DotMatrixGlobeController(canvas, overlayEl, {
        ...options,
        isOverviewHero: true,
        autoOrbit: true,
      });
      overviewInstance.setData(mapData, 'all');
    } catch (err) {
      console.warn('[zyrouter] Overview WebGL globe fallback:', err);
      renderFallback2D(canvas, overlayEl);
    }
  },
  pauseOverview() {
    overviewInstance?.setPaused(true);
  },
  resumeOverview() {
    overviewInstance?.setPaused(false);
  },
  updateOverview(mapData = {}) {
    overviewInstance?.setData(mapData, 'all');
  },
  pulseOverviewRequest(ev = {}) {
    return overviewInstance?.pulseLiveRequest(ev) || false;
  },
  update(mapData = {}, filterModel = 'all') {
    topologyInstance?.setData(mapData, filterModel);
  },
  focus(lat, lon) {
    topologyInstance?.focusCoordinates(lat, lon);
  },
  setAutoOrbit(enabled) {
    topologyInstance?.setAutoOrbit(enabled);
  },
  setSelectedRoute(route, focus = false) {
    topologyInstance?.setSelectedRoute(route, focus);
  },
  resetCamera() {
    topologyInstance?.resetCamera();
  },
  showEstimatedRequestPulse(route, tone) {
    return topologyInstance?.showEstimatedRequestPulse(route, tone) || false;
  },
  pulseRequest(ev) {
    const a = topologyInstance?.pulseLiveRequest(ev) || false;
    const b = overviewInstance?.pulseLiveRequest(ev) || false;
    return a || b;
  },
  getActiveCometCount() {
    return topologyInstance ? topologyInstance.getActiveCometCount() : 0;
  },
  getCometOrigins() {
    return topologyInstance ? topologyInstance.getCometOrigins() : [];
  },
  destroy() {
    if (topologyInstance) {
      topologyInstance.destroy();
      topologyInstance = null;
    }
  },
  renderFallback2D,
};
