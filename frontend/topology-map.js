import * as THREE from './vendor/three.module.min.js';

// Coarse world continent polygon boxes [latMin, latMax, lonMin, lonMax]
// Produces a clean dotted tech globe with zero external image/GeoJSON fetch.
const LAND_RECTS = [
  // North America & Central America
  [50, 70, -166, -130], [48, 62, -130, -90], [45, 60, -90, -56], [60, 72, -125, -75],
  [30, 50, -125, -70], [24, 38, -116, -80], [16, 28, -106, -88], [8, 18, -92, -77],
  [20, 23, -84, -74],
  // Greenland
  [60, 82, -55, -18],
  // South America
  [-5, 12, -80, -50], [-18, 2, -78, -35], [-35, -15, -72, -40], [-54, -34, -74, -56],
  // Europe & UK
  [50, 59, -10, 2], [36, 54, -9, 25], [44, 60, 10, 40], [56, 70, 5, 32],
  // Africa
  [12, 36, -17, 34], [-4, 15, -16, 48], [-18, 2, 10, 42], [-34, -16, 14, 36],
  [-25, -12, 43, 50],
  // Middle East & Russia/Central Asia
  [14, 34, 34, 60], [34, 56, 40, 88], [52, 74, 38, 170], [36, 54, 88, 138],
  // India & South/East Asia
  [8, 34, 68, 92], [20, 42, 92, 124], [30, 44, 124, 145], [8, 22, 96, 109],
  // Indonesia, Philippines & Oceania
  [-8, 6, 95, 120], [-10, 2, 118, 142], [6, 19, 120, 127],
  [-38, -12, 114, 153], [-46, -35, 166, 178],
];

const OCEAN_HOLES = [
  [18, 30, -98, -81],
  [31, 42, -5, 36],
  [54, 66, 16, 28],
  [12, 29, 33, 44],
  [52, 64, -94, -76],
  [-22, -10, 136, 142],
];

function inBox(lat, lon, box) {
  return lat >= box[0] && lat <= box[1] && lon >= box[2] && lon <= box[3];
}

function isContinentPoint(lat, lon) {
  for (let i = 0; i < OCEAN_HOLES.length; i += 1) {
    if (inBox(lat, lon, OCEAN_HOLES[i])) return false;
  }
  for (let i = 0; i < LAND_RECTS.length; i += 1) {
    if (inBox(lat, lon, LAND_RECTS[i])) return true;
  }
  return false;
}

function latLonToVector3(lat, lon, radius = 1) {
  const phi = (90 - Number(lat || 0)) * (Math.PI / 180);
  const theta = (Number(lon || 0) + 180) * (Math.PI / 180);
  const x = -radius * Math.sin(phi) * Math.cos(theta);
  const z = radius * Math.sin(phi) * Math.sin(theta);
  const y = radius * Math.cos(phi);
  return new THREE.Vector3(x, y, z);
}

// Interpolate between observed or explicitly estimated endpoints only.
function estimatedRoutePoints(origin, destination) {
  if (!origin || !destination) return [];
  const a = latLonToVector3(origin.lat, origin.lon);
  const b = latLonToVector3(destination.lat, destination.lon);
  const angle = a.angleTo(b);
  const sin = Math.sin(angle);
  if (angle <= .012 || Math.abs(sin) <= .0001) return [];
  return Array.from({ length: 65 }, (_, i) => {
    const t = i / 64;
    return a.clone().multiplyScalar(Math.sin((1 - t) * angle) / sin)
      .addScaledVector(b, Math.sin(t * angle) / sin)
      .normalize().multiplyScalar(1.028 + Math.sin(Math.PI * t) * .11);
  });
}

function escapeSafe(str) {
  return String(str ?? '').replace(/[&<>'"]/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;' }[ch]));
}

function createOrbitalSatelliteGroup() {
  const group = new THREE.Group();

  const busGeo = new THREE.CylinderGeometry(0.038, 0.042, 0.095, 8);
  const busMat = new THREE.MeshStandardMaterial({
    color: 0xdbeafe,
    metalness: 0.78,
    roughness: 0.25,
    emissive: 0x0f172a,
  });
  group.add(new THREE.Mesh(busGeo, busMat));

  const dishGeo = new THREE.ConeGeometry(0.052, 0.032, 16, 1, true);
  const dishMat = new THREE.MeshBasicMaterial({
    color: 0x38bdf8,
    wireframe: true,
    transparent: true,
    opacity: 0.85,
  });
  const dish = new THREE.Mesh(dishGeo, dishMat);
  dish.position.y = -0.06;
  dish.rotation.x = Math.PI;
  group.add(dish);

  const wingGeo = new THREE.BoxGeometry(0.24, 0.008, 0.068);
  const wingMat = new THREE.MeshStandardMaterial({
    color: 0x0284c7,
    emissive: 0x0ea5e9,
    emissiveIntensity: 0.45,
    metalness: 0.6,
    roughness: 0.2,
  });
  const wingL = new THREE.Mesh(wingGeo, wingMat);
  wingL.position.x = -0.165;
  const wingR = new THREE.Mesh(wingGeo, wingMat);
  wingR.position.x = 0.165;
  group.add(wingL, wingR);

  const beaconGeo = new THREE.SphereGeometry(0.024, 16, 16);
  const beaconMat = new THREE.MeshBasicMaterial({ color: 0x7dd3fc });
  const beacon = new THREE.Mesh(beaconGeo, beaconMat);
  beacon.position.y = 0.068;
  group.add(beacon);

  const haloGeo = new THREE.RingGeometry(0.065, 0.088, 28);
  const haloMat = new THREE.MeshBasicMaterial({
    color: 0x38bdf8,
    side: THREE.DoubleSide,
    transparent: true,
    opacity: 0.55,
  });
  const halo = new THREE.Mesh(haloGeo, haloMat);
  halo.rotation.x = Math.PI / 2;
  group.add(halo);

  return { group, beacon, halo };
}

class OrbitalTopologyController {
  constructor(canvas, overlayEl, options = {}) {
    this.canvas = canvas;
    this.overlayEl = overlayEl;
    this.statusHudEl = options.statusHudEl || null;
    this.autoOrbit = false;
    this.orbitVelocity = 0;
    this.onManualInput = options.onManualInput || null;
    this.destroyed = false;
    this.rafId = null;

    this.scene = new THREE.Scene();
    this.camera = new THREE.PerspectiveCamera(42, 1, 0.1, 100);
    this.camera.position.set(0, 0.10, 4.25);

    this.renderer = new THREE.WebGLRenderer({
      canvas,
      antialias: true,
      alpha: true,
      powerPreference: 'high-performance',
    });
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 1.5));

    this.worldGroup = new THREE.Group();
    this.scene.add(this.worldGroup);

    this.satAnchorLat = 30;
    this.satAnchorLon = 138;
    this.satRadius = 1.66;
    this.satCurrentPos = latLonToVector3(this.satAnchorLat, this.satAnchorLon, this.satRadius);

    const initCenter = latLonToVector3(10, 95, 1);
    this.defaultRotY = Math.atan2(-initCenter.x, initCenter.z);
    this.defaultRotX = 0.28;
    this.defaultZoom = 4.25;
    this.targetRotY = this.defaultRotY;
    this.targetRotX = this.defaultRotX;
    this.worldGroup.rotation.y = this.targetRotY;
    this.worldGroup.rotation.x = this.targetRotX;
    this.targetZoom = this.defaultZoom;
    this.camera.position.z = this.defaultZoom;

    this.cometsGroup = new THREE.Group();
    this.worldGroup.add(this.cometsGroup);

    this.comets = [];
    this._cometSeq = 0;
    this.satBoost = 0;
    this._introPlayed = false;
    this._scheduledTimers = [];

    this._buildLights();
    this._buildStars();
    this._buildEarth();
    this._buildSatellite();
    this._bindInteractions();
    this._handleResize();

    this.resizeObserver = typeof ResizeObserver !== 'undefined'
      ? new ResizeObserver(() => this._handleResize())
      : null;
    if (this.resizeObserver && canvas.parentElement) {
      this.resizeObserver.observe(canvas.parentElement);
    }

    this._lastTime = performance.now();
    this._animate = this._animate.bind(this);
    this.rafId = window.requestAnimationFrame(this._animate);
  }

  _buildLights() {
    const amb = new THREE.AmbientLight(0xdbeafe, 1.15);
    const dir = new THREE.DirectionalLight(0x7dd3fc, 1.9);
    dir.position.set(4, 3, 5);
    const rim = new THREE.DirectionalLight(0x38bdf8, 0.9);
    rim.position.set(-4, -2, -3);
    this.scene.add(amb, dir, rim);
  }

  _buildStars() {
    const starCount = 310;
    const positions = new Float32Array(starCount * 3);
    for (let i = 0; i < starCount; i += 1) {
      const r = 10 + Math.random() * 18;
      const theta = Math.random() * Math.PI * 2;
      const phi = Math.acos(2 * Math.random() - 1);
      positions[i * 3] = r * Math.sin(phi) * Math.cos(theta);
      positions[i * 3 + 1] = r * Math.sin(phi) * Math.sin(theta);
      positions[i * 3 + 2] = r * Math.cos(phi);
    }
    const geo = new THREE.BufferGeometry();
    geo.setAttribute('position', new THREE.BufferAttribute(positions, 3));
    const mat = new THREE.PointsMaterial({
      color: 0xcbe4ff,
      size: 0.055,
      transparent: true,
      opacity: 0.72,
    });
    this.starsMat = mat;
    this.stars = new THREE.Points(geo, mat);
    this.scene.add(this.stars);
  }

  _buildEarth() {
    const globeGeo = new THREE.SphereGeometry(0.992, 48, 48);
    const globeMat = new THREE.MeshPhongMaterial({
      color: 0x061022,
      emissive: 0x040b18,
      specular: 0x1d4ed8,
      shininess: 18,
      transparent: true,
      opacity: 0.96,
    });
    this.earthMat = globeMat;
    this.earthMesh = new THREE.Mesh(globeGeo, globeMat);
    this.worldGroup.add(this.earthMesh);

    const wireGeo = new THREE.SphereGeometry(0.998, 24, 16);
    const wireMat = new THREE.MeshBasicMaterial({
      color: 0x1e40af,
      wireframe: true,
      transparent: true,
      opacity: 0.16,
    });
    this.wireMat = wireMat;
    this.worldGroup.add(new THREE.Mesh(wireGeo, wireMat));

    const landCoords = [];
    for (let lat = -60; lat <= 78; lat += 2.6) {
      const cosLat = Math.max(0.22, Math.cos((lat * Math.PI) / 180));
      const lonStep = 2.6 / cosLat;
      for (let lon = -180; lon <= 180; lon += lonStep) {
        if (isContinentPoint(lat, lon)) {
          const p = latLonToVector3(lat, lon, 1.006);
          landCoords.push(p.x, p.y, p.z);
        }
      }
    }
    const landGeo = new THREE.BufferGeometry();
    landGeo.setAttribute('position', new THREE.Float32BufferAttribute(landCoords, 3));
    const landMat = new THREE.PointsMaterial({
      color: 0x60a5fa,
      size: 0.022,
      transparent: true,
      opacity: 0.88,
    });
    this.landMat = landMat;
    this.landPoints = new THREE.Points(landGeo, landMat);
    this.worldGroup.add(this.landPoints);

    // Bundled Natural Earth land mask. No runtime map requests or API key.
    this.earthTexture = new THREE.TextureLoader().load(new URL('./assets/earth-land.png', import.meta.url).href, (texture) => {
      if (this.destroyed) { texture.dispose(); return; }
      texture.colorSpace = THREE.SRGBColorSpace;
      this.earthMat.map = texture;
      this.earthMat.needsUpdate = true;
      this.landPoints.visible = false;
      this._applyThemePalette();
    }, undefined, () => { /* keep the low-resolution local fallback */ });
    this._applyThemePalette();
    if (!this._themeObserver && typeof MutationObserver !== 'undefined') {
      this._themeObserver = new MutationObserver(() => this._applyThemePalette());
      this._themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    }

    const atmoGeo = new THREE.SphereGeometry(1.06, 42, 42);
    const atmoMat = new THREE.ShaderMaterial({
      vertexShader: `
        varying vec3 vNormal;
        varying vec3 vView;
        void main() {
          vec4 mv = modelViewMatrix * vec4(position, 1.0);
          vNormal = normalize(normalMatrix * normal);
          vView = normalize(-mv.xyz);
          gl_Position = projectionMatrix * mv;
        }
      `,
      fragmentShader: `
        varying vec3 vNormal;
        varying vec3 vView;
        void main() {
          float rim = pow(1.0 - max(dot(vNormal, vView), 0.0), 2.8);
          gl_FragColor = vec4(0.24, 0.76, 1.0, rim * 0.17);
        }
      `,
      transparent: true,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
      side: THREE.BackSide,
    });
    this.worldGroup.add(new THREE.Mesh(atmoGeo, atmoMat));
  }

  _buildSatellite() {
    const orbitRingGeo = new THREE.TorusGeometry(this.satRadius, 0.0045, 8, 120);
    const orbitRingMat = new THREE.MeshBasicMaterial({
      color: 0x38bdf8,
      transparent: true,
      opacity: 0.13,
    });
    this.orbitRing = new THREE.Mesh(orbitRingGeo, orbitRingMat);
    this.orbitRing.rotation.x = Math.PI / 2 - 0.14;
    this.orbitRing.rotation.y = 0.22;
    this.worldGroup.add(this.orbitRing);

    const sat = createOrbitalSatelliteGroup();
    this.satGroup = sat.group;
    this.satBeacon = sat.beacon;
    this.satHalo = sat.halo;
    this.satGroup.position.copy(this.satCurrentPos);
    this.satGroup.lookAt(new THREE.Vector3(0, 0, 0));
    this.worldGroup.add(this.satGroup);
  }

  _bindInteractions() {
    this._dragging = false;
    this._prevX = 0;
    this._prevY = 0;

    this._onPointerDown = (e) => {
      if (this.autoOrbit) {
        this.setAutoOrbit(false);
        this.onManualInput?.();
      }
      this._dragging = true;
      this._prevX = e.clientX;
      this._prevY = e.clientY;
      this.canvas.style.cursor = 'grabbing';
    };
    this._onPointerMove = (e) => {
      if (!this._dragging) return;
      const dx = e.clientX - this._prevX;
      const dy = e.clientY - this._prevY;
      this._prevX = e.clientX;
      this._prevY = e.clientY;
      this.targetRotY += dx * 0.0065;
      this.targetRotX = Math.max(-1.15, Math.min(1.15, this.targetRotX + dy * 0.0055));
    };
    this._onPointerUp = () => {
      this._dragging = false;
      this.canvas.style.cursor = 'grab';
    };
    this._onWheel = (e) => {
      e.preventDefault();
      this.targetZoom = Math.max(2.1, Math.min(5.6, this.targetZoom + (e.deltaY > 0 ? 0.22 : -0.22)));
    };

    this.canvas.style.cursor = 'grab';
    this.canvas.addEventListener('pointerdown', this._onPointerDown);
    window.addEventListener('pointermove', this._onPointerMove);
    window.addEventListener('pointerup', this._onPointerUp);
    window.addEventListener('pointercancel', this._onPointerUp);
    this.canvas.addEventListener('wheel', this._onWheel, { passive: false });
  }

  _handleResize() {
    if (this.destroyed || !this.canvas) return;
    const parent = this.canvas.parentElement;
    const width = Math.max((parent ? parent.clientWidth : this.canvas.clientWidth) || 640, 260);
    const height = Math.max((parent ? parent.clientHeight : this.canvas.clientHeight) || 440, 1);
    this.camera.aspect = width / height;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(width, height, false);
  }

  setAutoOrbit(enabled) {
    this.autoOrbit = Boolean(enabled);
  }

  resetCamera() {
    const center = latLonToVector3(10, 95, 1);
    this.targetRotY = this._shortestYaw(Math.atan2(-center.x, center.z));
    this.targetRotX = this.defaultRotX || 0.28;
    this.targetZoom = this.defaultZoom || 4.25;
  }

  _shortestYaw(target) {
    const current = this.worldGroup.rotation.y;
    return current + Math.atan2(Math.sin(target - current), Math.cos(target - current));
  }

  focusCoordinates(lat, lon) {
    const pt = latLonToVector3(lat, lon, 1);
    this.targetRotY = this._shortestYaw(Math.atan2(-pt.x, pt.z));
    this.targetRotX = Math.max(-0.95, Math.min(0.95, (Number(lat || 0) * Math.PI) / 180 * 0.65));
  }

  _clearScheduled() {
    this._scheduledTimers.forEach((id) => window.clearTimeout(id));
    this._scheduledTimers = [];
  }

  setData(mapData = {}, filterModel = 'all') {
    if (this.destroyed) return;
    if (mapData?.satellite) {
      this.satAnchorLat = Number(mapData.satellite.orbitLat ?? 30);
      this.satAnchorLon = Number(mapData.satellite.orbitLon ?? 138);
      this.satRadius = Number(mapData.satellite.altitudeRatio ?? 1.66);
    }

  }


  setSelectedRoute(route, focus = false) {
    const signature = JSON.stringify(route || null);
    if (signature !== this.routeSignature) {
      this.routeSignature = signature;
      if (this.selectionGroup) {
        this.worldGroup.remove(this.selectionGroup);
        this.selectionGroup.traverse((mesh) => { mesh.geometry?.dispose(); mesh.material?.dispose(); });
      }
      const group = new THREE.Group();
      const color = 0x85e8c2;
      const a = route?.origin ? latLonToVector3(route.origin.lat, route.origin.lon, 1) : null;
      const b = route?.destination ? latLonToVector3(route.destination.lat, route.destination.lon, 1) : null;
      for (const p of [a, b].filter(Boolean)) {
        const mark = new THREE.Mesh(new THREE.SphereGeometry(0.022, 14, 10),
          new THREE.MeshBasicMaterial({ color }));
        mark.position.copy(p).multiplyScalar(1.025);
        group.add(mark);
      }
      const points = estimatedRoutePoints(route?.origin, route?.destination);
      if (points.length) {
        const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints(points),
          new THREE.LineDashedMaterial({ color, dashSize: .028, gapSize: .015, transparent: true, opacity: .92 }));
        line.computeLineDistances();
        group.add(line);
      }
      this.selectionGroup = group;
      this.worldGroup.add(group);
    }
    const point = route?.origin || route?.destination;
    if (focus && point) this.focusCoordinates(point.lat, point.lon);
    if (this.statusHudEl) {
      this.statusHudEl.textContent = !route ? 'No request selected'
        : route.origin && route.destination ? 'Selected route · Approximate geography'
          : 'Both locations are needed to draw a route';
    }
  }

  showEstimatedRequestPulse(route, tone) {
    this.clearEstimatedRequestPulse();
    const points = estimatedRoutePoints(route?.origin, route?.destination);
    if (!points.length || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return false;
    const color = tone === 'error' ? 0xfda4af : tone === 'ok' ? 0x74efc9 : 0xa5cfff;
    const trail = new THREE.Line(new THREE.BufferGeometry().setFromPoints(points),
      new THREE.LineDashedMaterial({ color, dashSize: .035, gapSize: .012, transparent: true, opacity: .78 }));
    trail.computeLineDistances();
    const mark = new THREE.Mesh(new THREE.SphereGeometry(.033, 12, 8),
      new THREE.MeshBasicMaterial({ color, transparent: true }));
    mark.position.copy(points[0]);
    this.worldGroup.add(trail, mark);
    this.estimatedPulse = { trail, mark, points, elapsed: 0 };
    return true;
  }

  clearEstimatedRequestPulse() {
    if (!this.estimatedPulse) return;
    const { trail, mark } = this.estimatedPulse;
    this.worldGroup.remove(trail, mark);
    for (const item of [trail, mark]) {
      item.geometry.dispose();
      item.material.dispose();
    }
    this.estimatedPulse = null;
  }

  spawnComet(ev = {}) {
    if (this.destroyed) return;
    // Cap concurrent active comets to avoid visual pileup under bursts
    if (this.comets.length >= 10) {
      const oldest = this.comets.shift();
      this._disposeComet(oldest);
    }

    this._cometSeq = (this._cometSeq + 1) % 3600;
    const isErr = String(ev.status) === 'error' || String(ev.status).startsWith('4') || String(ev.status).startsWith('5');
    if (!ev.geo?.resolved || ev.geo.isPrivate || ev.geo.lat == null || ev.geo.lon == null ||
        ev.providerGeo?.lat == null || ev.providerGeo?.lon == null) return;
    const clientLat = Number(ev.geo.lat), clientLon = Number(ev.geo.lon);
    const provLat = Number(ev.providerGeo.lat), provLon = Number(ev.providerGeo.lon);
    if (![clientLat, clientLon, provLat, provLon].every(Number.isFinite)) return;

    const clientPos = latLonToVector3(clientLat, clientLon, 1.015);
    const provPos = latLonToVector3(provLat, provLon, 1.015);
    const satVec = this.satCurrentPos.clone();

    // True cosmic comet origin: scatter entry azimuth & elevation across deep space
    // via golden-angle sequence + model hash so repeated same-IP requests never stack on one spot.
    let modelHash = 0;
    const seedStr = `${ev.id || ''}|${ev.model || ''}|${ev.clientIp || ''}`;
    for (let k = 0; k < seedStr.length; k += 1) {
      modelHash = ((modelHash * 31) + seedStr.charCodeAt(k)) % 360;
    }
    const goldenAngleDeg = (this._cometSeq * 137.508 + modelHash) % 360;
    const cosmicLon = ((clientLon + (goldenAngleDeg - 180) * 0.85) + 540) % 360 - 180;
    const cosmicLat = Math.max(-68, Math.min(72, clientLat * 0.3 + Math.sin((goldenAngleDeg * Math.PI) / 180) * 58));
    const entryDist = 2.95 + (this._cometSeq % 4) * 0.18;
    const spaceOrigin = latLonToVector3(cosmicLat, cosmicLon, entryDist);

    // Sweeping parabolic slingshot control point around Earth & Satellite
    const swingAxis = new THREE.Vector3(
      Math.cos((goldenAngleDeg * Math.PI) / 180),
      Math.sin((goldenAngleDeg * Math.PI) / 180) * 0.65,
      Math.sin(((goldenAngleDeg + 45) * Math.PI) / 180) * 0.5
    ).normalize();
    const midUp = spaceOrigin.clone().add(satVec).multiplyScalar(0.5);
    midUp.addScaledVector(swingAxis, 0.55);
    if (midUp.length() < this.satRadius * 1.15) {
      midUp.normalize().multiplyScalar(this.satRadius * 1.18);
    }
    const curveUp = new THREE.QuadraticBezierCurve3(spaceOrigin, midUp, satVec);

    const midDown = satVec.clone().add(provPos).multiplyScalar(0.5);
    midDown.normalize().multiplyScalar(Math.max(this.satRadius * 0.96, midDown.length() + 0.18));
    const curveDown = new THREE.QuadraticBezierCurve3(satVec, midDown, provPos);

    // Pre-sample curve points for sleek sweeping comet tail
    const segCount = 42;
    const upPoints = curveUp.getPoints(segCount);
    const downPoints = curveDown.getPoints(segCount);

    const trailUpMat = new THREE.LineBasicMaterial({
      color: isErr ? 0xfb7185 : 0x38bdf8,
      transparent: true,
      opacity: 0.92,
    });
    const trailUpGeo = new THREE.BufferGeometry().setFromPoints([spaceOrigin, spaceOrigin]);
    const trailUpLine = new THREE.Line(trailUpGeo, trailUpMat);

    const trailDownMat = new THREE.LineBasicMaterial({
      color: isErr ? 0xf59e0b : 0x34d399,
      transparent: true,
      opacity: 0,
    });
    const trailDownGeo = new THREE.BufferGeometry().setFromPoints([satVec, satVec]);
    const trailDownLine = new THREE.Line(trailDownGeo, trailDownMat);

    const headMat = new THREE.MeshBasicMaterial({
      color: isErr ? 0xfda4af : 0xe0f2fe,
      transparent: true,
      opacity: 1,
    });
    const headMesh = new THREE.Mesh(new THREE.SphereGeometry(0.034, 12, 12), headMat);
    headMesh.position.copy(spaceOrigin);

    const haloMat = new THREE.MeshBasicMaterial({
      color: isErr ? 0xfb7185 : 0x38bdf8,
      transparent: true,
      opacity: 0.50,
    });
    const haloMesh = new THREE.Mesh(new THREE.SphereGeometry(0.068, 12, 12), haloMat);
    haloMesh.position.copy(spaceOrigin);

    // Long tapered luminous wake beads so cosmic comet tail reads unmistakably across space
    const tailBeads = [];
    const beadRadii = [0.025, 0.021, 0.018, 0.015, 0.0125, 0.010, 0.0085, 0.007, 0.0055];
    const beadOpacities = [0.82, 0.70, 0.58, 0.46, 0.36, 0.27, 0.19, 0.13, 0.08];
    for (let b = 0; b < beadRadii.length; b += 1) {
      const bMat = new THREE.MeshBasicMaterial({
        color: isErr ? 0xfb7185 : 0x38bdf8,
        transparent: true,
        opacity: beadOpacities[b],
      });
      const bMesh = new THREE.Mesh(new THREE.SphereGeometry(beadRadii[b], 8, 8), bMat);
      bMesh.position.copy(spaceOrigin);
      tailBeads.push({ mesh: bMesh, mat: bMat, baseOpacity: beadOpacities[b] });
    }

    // Subtle ground beacon ring at the Client IP's Earth coordinate while the cosmic comet approaches
    const originRingMat = new THREE.MeshBasicMaterial({
      color: isErr ? 0xfb7185 : 0x38bdf8,
      side: THREE.DoubleSide,
      transparent: true,
      opacity: 0.72,
    });
    const originRing = new THREE.Mesh(new THREE.RingGeometry(0.025, 0.04, 24), originRingMat);
    originRing.position.copy(clientPos);
    originRing.lookAt(clientPos.clone().multiplyScalar(2));

    const destRingMat = new THREE.MeshBasicMaterial({
      color: isErr ? 0xf59e0b : 0x34d399,
      side: THREE.DoubleSide,
      transparent: true,
      opacity: 0,
    });
    const destRing = new THREE.Mesh(new THREE.RingGeometry(0.025, 0.042, 24), destRingMat);
    destRing.position.copy(provPos);
    destRing.lookAt(provPos.clone().multiplyScalar(2));

    this.cometsGroup.add(trailUpLine, trailDownLine, headMesh, haloMesh, originRing, destRing, ...tailBeads.map((b) => b.mesh));

    const shortModel = String(ev.model || 'route').split('/').pop();
    const cityTag = ev.geo?.isPrivate
      ? (ev.geo?.city || 'Local')
      : (ev.geo?.countryCode ? `${ev.geo?.city || ''}, ${ev.geo.countryCode}`.replace(/^,\s*/, '') : (ev.geo?.city || ev.clientIp || 'Client'));

    this.comets.push({
      model: shortModel,
      fullModel: String(ev.model || 'model'),
      cityTag,
      region: ev.providerGeo?.region || ev.provider || 'Upstream',
      isErr,
      spaceOrigin: spaceOrigin.clone(),
      elapsed: 0,
      duration: 3.4, // 1.4s cosmic approach + 1.3s slingshot delivery + 0.7s fade-out
      upPoints,
      downPoints,
      curveUp,
      curveDown,
      trailUpLine,
      trailUpGeo,
      trailUpMat,
      trailDownLine,
      trailDownGeo,
      trailDownMat,
      headMesh,
      headMat,
      haloMesh,
      haloMat,
      tailBeads,
      originRing,
      originRingMat,
      destRing,
      destRingMat,
      satTriggered: false,
      headWorldPos: spaceOrigin.clone(),
    });
    this._syncLiveHud();
  }

  pulseLiveRequest(ev = {}) {
    this.spawnComet(ev);
  }

  _disposeComet(comet) {
    if (!comet) return;
    const beadMeshes = Array.isArray(comet.tailBeads) ? comet.tailBeads.map((b) => b.mesh) : [];
    [comet.trailUpLine, comet.trailDownLine, comet.headMesh, comet.haloMesh, comet.originRing, comet.destRing, ...beadMeshes].forEach((obj) => {
      if (!obj) return;
      this.cometsGroup.remove(obj);
      obj.geometry?.dispose?.();
      obj.material?.dispose?.();
    });
  }

  _syncLiveHud() {
    if (!this.statusHudEl) return;
    const flying = this.comets.filter((c) => c.elapsed / c.duration < 0.86);
    if (flying.length === 0) {
      this.statusHudEl.innerHTML = `<span class="topo3d-hud-idle">Orbital Relay Standby · Waiting for requests</span>`;
      return;
    }
    this.statusHudEl.innerHTML = flying.slice(0, 2).map((c) => `
      <span class="topo3d-hud-comet ${c.isErr ? 'is-err' : ''}">
        <b>${escapeSafe(c.model)}</b>
        <small>${escapeSafe(c.cityTag)} &rarr; Sat &rarr; ${escapeSafe(c.region)}</small>
      </span>
    `).join('');
  }

  _updateOverlayLabels() {
    if (!this.overlayEl || this.destroyed) return;
    const width = this.canvas.clientWidth;
    const height = this.canvas.clientHeight;
    if (!width || !height) return;

    const placed = [];
    const overlaps = (x, y) => placed.some((p) => Math.abs(p.x - x) < 116 && Math.abs(p.y - y) < 26);

    const items = [];

    // Only project labels for active comets currently in flight (max 3 labels, collision-free)
    const camPos = this.camera.position.clone();
    let labelCount = 0;
    for (let i = this.comets.length - 1; i >= 0 && labelCount < 3; i -= 1) {
      const c = this.comets[i];
      const t = c.elapsed / c.duration;
      if (t > 0.92) continue;

      const worldPos = c.headWorldPos.clone().applyMatrix4(this.worldGroup.matrixWorld);
      // Skip if tucked firmly behind Earth sphere
      const camDir = camPos.clone().normalize();
      if (worldPos.length() < 1.15 && worldPos.clone().normalize().dot(camDir) < -0.15) continue;

      const proj = worldPos.project(this.camera);
      if (proj.z >= 1) continue;

      const rawX = (proj.x * 0.5 + 0.5) * width;
      const rawY = (-proj.y * 0.5 + 0.5) * height - 14;
      const labelText = `${c.model} · ${c.cityTag}`;
      const halfW = Math.min(width * 0.42, Math.max(76, labelText.length * 3.25 + 16));
      let cx = Math.max(halfW, Math.min(width - halfW, rawX));
      let cy = Math.max(24, Math.min(height - 24, rawY));

      if (overlaps(cx, cy)) {
        if (!overlaps(cx, Math.max(24, cy - 30))) cy = Math.max(24, cy - 30);
        else if (!overlaps(cx, Math.min(height - 24, cy + 30))) cy = Math.min(height - 24, cy + 30);
        else if (!overlaps(Math.max(halfW, cx - 108), cy)) cx = Math.max(halfW, cx - 108);
        else continue;
      }

      const opacity = t > 0.72 ? Math.max(0, 1 - (t - 0.72) / 0.20) : 1;
      placed.push({ x: cx, y: cy });
      items.push({
        x: cx,
        y: cy,
        text: labelText,
        kind: c.isErr ? 'err' : (t < 0.42 ? 'client' : 'provider'),
        opacity,
      });
      labelCount += 1;
    }

    this.overlayEl.innerHTML = items.map((item) => `
      <span class="topo3d-pin-label is-${item.kind}" style="left:${item.x.toFixed(1)}px;top:${item.y.toFixed(1)}px;opacity:${item.opacity.toFixed(2)};">${escapeSafe(item.text)}</span>
    `).join('');
  }

  _animate(now) {
    if (this.destroyed) return;
    const dt = Math.min(0.15, Math.max(0.001, (now - this._lastTime) / 1000));
    this._lastTime = now;

    const targetSpeed = this.autoOrbit && !this._dragging ? 0.075 : 0;
    this.orbitVelocity += (targetSpeed - this.orbitVelocity) * (1 - Math.exp(-dt * 4.2));
    if (!this._dragging) this.targetRotY += dt * this.orbitVelocity;
    const blend = 1 - Math.exp(-dt * 8);
    this.worldGroup.rotation.y += (this.targetRotY - this.worldGroup.rotation.y) * blend;
    this.worldGroup.rotation.x += (this.targetRotX - this.worldGroup.rotation.x) * blend;
    this.camera.position.z += (this.targetZoom - this.camera.position.z) * blend;

    const bob = Math.sin(now * 0.002) * 0.018;
    const hoverVec = latLonToVector3(this.satAnchorLat, this.satAnchorLon, this.satRadius + bob);
    this.satCurrentPos.copy(hoverVec);
    this.satGroup.position.copy(hoverVec);
    this.satGroup.lookAt(new THREE.Vector3(0, 0, 0));

    this.satBoost = Math.max(0, this.satBoost - dt * 1.8);
    const haloCycle = (now * 0.0011) % 1;
    const haloScale = 1 + (0.35 + this.satBoost * 0.55) * haloCycle;
    this.satHalo.scale.set(haloScale, haloScale, haloScale);
    this.satHalo.material.opacity = Math.max(0, (0.65 + this.satBoost * 0.35) * (1 - haloCycle));

    let hudDirty = false;
    for (let i = this.comets.length - 1; i >= 0; i -= 1) {
      const c = this.comets[i];
      c.elapsed += dt;
      const t = c.elapsed / c.duration;

      if (t >= 1) {
        this._disposeComet(c);
        this.comets.splice(i, 1);
        hudDirty = true;
        continue;
      }

      // Phase 1 (0..0.42): Cosmic comet streaks in from deep outer space -> Orbital Satellite
      if (t <= 0.42) {
        const u = Math.min(1, t / 0.42);
        const headIdx = Math.max(1, Math.floor(u * (c.upPoints.length - 1)));
        const tailIdx = Math.max(0, headIdx - 18);
        c.trailUpGeo.setFromPoints(c.upPoints.slice(tailIdx, headIdx + 1));
        const pos = c.curveUp.getPoint(u);
        c.headMesh.position.copy(pos);
        c.haloMesh.position.copy(pos);
        c.headWorldPos.copy(pos);
        if (c.tailBeads) {
          c.tailBeads.forEach((b, idx) => {
            const bu = Math.max(0, u - (idx + 1) * 0.032);
            b.mesh.position.copy(c.curveUp.getPoint(bu));
            b.mat.color.setHex(c.isErr ? 0xfb7185 : 0x38bdf8);
            b.mat.opacity = b.baseOpacity;
          });
        }

        const ringScale = 1 + u * 1.4;
        c.originRing.scale.set(ringScale, ringScale, ringScale);
        c.originRingMat.opacity = Math.max(0, 0.72 * (1 - u));
      } else if (t <= 0.80) {
        // Phase 2 (0.42..0.80): Satellite slingshot pulse + Downlink comet drops to Provider cloud
        if (!c.satTriggered) {
          c.satTriggered = true;
          this.satBoost = 1;
          c.originRingMat.opacity = 0;
        }
        const d = Math.min(1, (t - 0.42) / 0.38);
        c.trailUpMat.opacity = Math.max(0, 0.92 * (1 - d * 1.45));

        const headIdx = Math.max(1, Math.floor(d * (c.downPoints.length - 1)));
        const tailIdx = Math.max(0, headIdx - 18);
        c.trailDownGeo.setFromPoints(c.downPoints.slice(tailIdx, headIdx + 1));
        c.trailDownMat.opacity = 0.95;

        const pos = c.curveDown.getPoint(d);
        c.headMesh.position.copy(pos);
        c.haloMesh.position.copy(pos);
        c.headMat.color.setHex(c.isErr ? 0xfcd34d : 0xd1fae5);
        c.haloMat.color.setHex(c.isErr ? 0xf59e0b : 0x34d399);
        c.headWorldPos.copy(pos);
        if (c.tailBeads) {
          c.tailBeads.forEach((b, idx) => {
            const bd = Math.max(0, d - (idx + 1) * 0.034);
            b.mesh.position.copy(c.curveDown.getPoint(bd));
            b.mat.color.setHex(c.isErr ? 0xf59e0b : 0x34d399);
            b.mat.opacity = b.baseOpacity;
          });
        }

        if (d > 0.78) {
          const hit = (d - 0.78) / 0.22;
          const rScale = 1 + hit * 1.5;
          c.destRing.scale.set(rScale, rScale, rScale);
          c.destRingMat.opacity = 0.9 * hit;
        }
      } else {
        // Phase 3 (0.80..1.00): Gentle fade-out and cleanup back to clean Earth
        const fade = Math.max(0, 1 - (t - 0.80) / 0.20);
        c.trailUpMat.opacity = 0;
        c.trailDownMat.opacity = 0.85 * fade;
        c.headMat.opacity = fade;
        c.haloMat.opacity = 0.45 * fade;
        if (c.tailBeads) {
          c.tailBeads.forEach((b) => {
            b.mat.opacity = b.baseOpacity * fade;
          });
        }
        c.destRingMat.opacity = 0.9 * fade;
        const rScale = 2.5 + (1 - fade) * 1.1;
        c.destRing.scale.set(rScale, rScale, rScale);
      }
    }

    if (hudDirty) {
      this._syncLiveHud();
    }
    if (this.stars) {
      this.stars.rotation.y += dt * 0.012;
    }

    if (this.estimatedPulse) {
      const { mark, points, trail } = this.estimatedPulse;
      this.estimatedPulse.elapsed += dt;
      const t = this.estimatedPulse.elapsed / 2.25;
      if (t >= 1) this.clearEstimatedRequestPulse();
      else {
        const step = Math.min(points.length - 1, (t / .82) * (points.length - 1));
        mark.position.copy(points[Math.floor(step)]).lerp(points[Math.ceil(step)], step % 1);
        const fade = Math.min(1, (1 - t) / .18);
        mark.material.opacity = fade;
        trail.material.opacity = .78 * fade;
      }
    }
    this.renderer.render(this.scene, this.camera);
    this._updateOverlayLabels();
    this.rafId = window.requestAnimationFrame(this._animate);
  }

  _applyThemePalette() {
    const isLight = document.documentElement.dataset.theme === 'light';
    if (this.starsMat) {
      this.starsMat.color.setHex(0xcbe4ff);
      this.starsMat.opacity = isLight ? 0.33 : 0.44;
    }
    if (this.earthMat) {
      this.earthMat.color.setHex(this.earthMat.map ? 0xffffff : 0x152a3a);
      this.earthMat.emissive.setHex(0x040a12);
      this.earthMat.specular.setHex(0x17272e);
      this.earthMat.opacity = 1;
    }
    if (this.wireMat) {
      this.wireMat.color.setHex(isLight ? 0x38bdf8 : 0x1e40af);
      this.wireMat.opacity = 0.035;
    }
    if (this.landMat) {
      this.landMat.color.setHex(isLight ? 0x7dd3fc : 0x60a5fa);
      this.landMat.opacity = 0.48;
    }
  }

  destroy() {
    this.destroyed = true;
    this._themeObserver?.disconnect?.();
    this._clearScheduled();
    if (this.rafId !== null) {
      window.cancelAnimationFrame(this.rafId);
      this.rafId = null;
    }
    this.resizeObserver?.disconnect?.();
    this.canvas?.removeEventListener('pointerdown', this._onPointerDown);
    window.removeEventListener('pointermove', this._onPointerMove);
    window.removeEventListener('pointerup', this._onPointerUp);
    window.removeEventListener('pointercancel', this._onPointerUp);
    this.canvas?.removeEventListener('wheel', this._onWheel);
    this.comets.forEach((c) => this._disposeComet(c));
    this.comets = [];
    this.clearEstimatedRequestPulse();
    this.scene?.traverse((obj) => {
      if (obj.geometry) obj.geometry.dispose?.();
      if (obj.material) {
        if (Array.isArray(obj.material)) obj.material.forEach((m) => m.dispose?.());
        else obj.material.dispose?.();
      }
    });
    this.earthTexture?.dispose();
    this.renderer?.dispose?.();
  }
}

let activeController = null;
let latestMapPayload = null;

window.zyTopologyMap = {
  mount(canvas, overlayEl, mapData, filterModel = 'all', options = {}) {
    this.destroy();
    latestMapPayload = mapData || null;
    try {
      activeController = new OrbitalTopologyController(canvas, overlayEl, options);
      activeController.setData(mapData, filterModel);
      document.documentElement.dataset.topologyWebgl = 'active';
      return activeController;
    } catch (err) {
      document.documentElement.dataset.topologyWebgl = 'fallback';
      console.warn('[zyrouter] topology 3D WebGL unavailable, using 2D fallback', err?.message || err);
      this.renderFallback2D(canvas, overlayEl);
      return null;
    }
  },
  update(mapData, filterModel = 'all') {
    latestMapPayload = mapData || latestMapPayload;
    if (activeController) {
      activeController.setData(latestMapPayload, filterModel);
    }
  },
  focus(lat, lon) {
    activeController?.focusCoordinates(lat, lon);
  },
  setAutoOrbit(enabled) {
    activeController?.setAutoOrbit(enabled);
  },
  setSelectedRoute(route, focus = false) {
    activeController?.setSelectedRoute(route, focus);
  },
  resetCamera() {
    activeController?.resetCamera();
  },
  showEstimatedRequestPulse(route, tone) {
    return activeController?.showEstimatedRequestPulse(route, tone) ?? false;
  },
  pulseRequest(ev) {
    activeController?.pulseLiveRequest(ev);
  },
  getActiveCometCount() {
    return activeController ? activeController.comets.length : 0;
  },
  getCometOrigins() {
    if (!activeController) return [];
    return activeController.comets.map((c) => {
      const o = c.spaceOrigin;
      return o ? { r: Math.round(o.length() * 100) / 100, x: Math.round(o.x * 100) / 100, y: Math.round(o.y * 100) / 100, z: Math.round(o.z * 100) / 100 } : null;
    });
  },
  destroy() {
    if (activeController) {
      activeController.destroy();
      activeController = null;
    }
  },
  renderFallback2D(canvas, overlayEl) {
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const w = canvas.parentElement?.clientWidth || 720;
    const h = canvas.parentElement?.clientHeight || 420;
    canvas.width = w;
    canvas.height = h;
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = getComputedStyle(document.documentElement).getPropertyValue('--geo-fallback-fill').trim() || '#061022';
    ctx.fillRect(0, 0, w, h);
    ctx.fillStyle = 'rgba(96, 165, 250, 0.55)';
    for (let lat = -58; lat <= 76; lat += 4) {
      for (let lon = -180; lon <= 180; lon += 4) {
        if (isContinentPoint(lat, lon)) {
          const x = ((lon + 180) / 360) * w;
          const y = ((90 - lat) / 180) * (h * 0.78) + h * 0.18;
          ctx.fillRect(x, y, 2, 2);
        }
      }
    }
    if (overlayEl) {
      overlayEl.innerHTML = `<span class="topo3d-pin-label is-satellite" style="left:${w / 2}px;top:36px;">2D map</span>`;
    }
  },
};

if (window.__pendingTopologyMount && document.contains(window.__pendingTopologyMount.canvas)) {
  const pending = window.__pendingTopologyMount;
  window.__pendingTopologyMount = null;
  window.zyTopologyMap.mount(pending.canvas, pending.overlay, pending.payload, pending.filterModel, { statusHudEl: pending.statusHudEl, onManualInput: pending.onManualInput });
  window.zyTopologyMap.setAutoOrbit(Boolean(pending.autoOrbit));
  window.zyTopologyMap.setSelectedRoute(pending.route, true);
}
