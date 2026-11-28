// Controlador cliente en TypeScript puro (Node stripea tipos al vuelo sin bundler ni node_modules).
import { canvasToNorm, drawProfileCanvas, drawTacticalMap, normToCanvas } from './canvas.ts';
import type { MapViewState } from './canvas.ts';
import {
  centerMapOnNorm, clampMapPan, el, fitMapToTankZone, parseGridInput, renderEnemyList,
  renderNotesList, setupLightDismissFallback, setupRangeProgressFallback,
  updateHeightmapDropdown, updateReadoutUI, updateStatusBar, zoomMapAtPoint
} from './ui_helpers.ts';
import type { ApiStateResponse, SolveResponse } from './ui_helpers.ts';
import type { BallisticOverrides, NormPoint, VehiclePreset } from '../types.ts';

const mapCanvas = el<HTMLCanvasElement>('mapCanvas');
const mapCtx = mapCanvas.getContext('2d')!;
const profileCanvas = el<HTMLCanvasElement>('profileCanvas');
const profileCtx = profileCanvas.getContext('2d')!;

const vehicleSelect = el<HTMLSelectElement>('vehicleSelect');
const heightmapSelect = el<HTMLSelectElement>('heightmapSelect');
const demoMapSelect = el<HTMLSelectElement>('demoMapSelect');
const inspectorDialog = el<HTMLDialogElement>('inspectorDialog');

let vehicles: VehiclePreset[] = [];
let stateSnap: ApiStateResponse | null = null;
let lastSolve: SolveResponse | null = null;

let pointerMode: 'target' | 'origin' = 'target';
let customOrigin: NormPoint | null = null;
let targetPoint: NormPoint | null = null;
let lockedEnemyId: string | null = null;
let lastSeenPingId: string | null = null;
let lastMapKey = '';
let mapImg: HTMLImageElement | null = null;

const view: MapViewState = { zoom: 1, panX: 0, panY: 0 };
let drag = { active: false, moved: false, button: 0, clientX: 0, clientY: 0, panX: 0, panY: 0 };
let solvePending = false;

async function init(): Promise<void> {
  setupLightDismissFallback(inspectorDialog);
  setupRangeProgressFallback();
  bindEvents();

  const res = await fetch('/api/vehicles');
  const data = (await res.json()) as { vehicles: VehiclePreset[] };
  vehicles = data.vehicles;
  vehicleSelect.innerHTML = '';
  for (const v of vehicles) {
    const opt = document.createElement('option');
    opt.value = v.id;
    opt.textContent = `${v.shortName} · ${v.nation}`;
    vehicleSelect.appendChild(opt);
  }
  syncVehicleFields(vehicles[0]);

  await pollState();
  setInterval(() => void pollState(), 350);
  requestAnimationFrame(renderLoop);
}

function getSelectedVehicle(): VehiclePreset {
  return vehicles.find((v) => v.id === vehicleSelect.value) || vehicles[0];
}

function syncVehicleFields(v: VehiclePreset): void {
  el('vehicleNotes').textContent = `${v.weapon} — ${v.notes}`;
  el<HTMLInputElement>('inpV0').value = String(v.v0);
  el<HTMLInputElement>('inpVBurn').value = String(v.vBurnTarget);
  el<HTMLInputElement>('inpBurnTime').value = String(v.burnTime);
  el<HTMLInputElement>('inpMaxElev').value = String(v.maxElevDeg);
}

function readOverrides(): BallisticOverrides {
  return {
    v0: Number(el<HTMLInputElement>('inpV0').value),
    vBurnTarget: Number(el<HTMLInputElement>('inpVBurn').value),
    burnTime: Number(el<HTMLInputElement>('inpBurnTime').value),
    maxElevDeg: Number(el<HTMLInputElement>('inpMaxElev').value),
    velocityScale: Number(el<HTMLInputElement>('rngVelScale').value),
    dragScale: Number(el<HTMLInputElement>('rngDragScale').value)
  };
}

function activeOrigin(): NormPoint | null {
  return customOrigin || stateSnap?.objects.player || null;
}

const clampPan = () => clampMapPan(view, mapCanvas.width);
const centerOnNorm = (nx: number, ny: number, z?: number) => centerMapOnNorm(view, mapCanvas.width, nx, ny, z);
const fitToTankZone = () => fitMapToTankZone(view, mapCanvas.width, stateSnap?.gridBounds);
const zoomAtCanvasPoint = (px: number, py: number, f: number) => zoomMapAtPoint(view, mapCanvas.width, px, py, f);

function jumpToGridCode(code: string): boolean {
  const pt = parseGridInput(code, stateSnap?.gridBounds);
  if (!pt) return false;
  lockedEnemyId = null;
  targetPoint = pt;
  centerOnNorm(pt.x, pt.y);
  void requestSolve();
  return true;
}

async function pollState(): Promise<void> {
  try {
    const res = await fetch('/api/state');
    const snap = (await res.json()) as ApiStateResponse;
    stateSnap = snap;

    updateStatusBar(snap);
    updateHeightmapDropdown(heightmapSelect, snap.heightmaps);
    renderNotesList(
      snap.mapNotes || [],
      (n) => {
        lockedEnemyId = null; targetPoint = { x: n.x, y: n.y };
        el<HTMLInputElement>('rngDeltaZ').value = String(n.z);
        el('valDeltaZ').textContent = `${n.z} m`;
        void requestSolve();
      },
      async (noteId) => {
        await fetch('/api/notes', {
          method: 'DELETE', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ noteId, mapSignature: stateSnap?.mapSignature })
        });
        void pollState();
      }
    );

    const mapKey = `${snap.mode}_${snap.demoMapId || ''}_${snap.mapGeneration || 0}_${snap.status}`;
    if (mapKey !== lastMapKey) {
      lastMapKey = mapKey;
      const img = new Image();
      img.src = `/api/map.img?t=${Date.now()}`;
      img.onload = () => { mapImg = img; };
      if (snap.gridBounds && (snap.gridBounds.width < 0.9 || snap.gridBounds.height < 0.9)) {
        fitToTankZone();
      } else {
        view.zoom = 1; view.panX = 0; view.panY = 0; clampPan();
      }
    }

    if (el<HTMLInputElement>('chkAutoVehicle').checked && snap.detectedVehicleId) {
      if (vehicleSelect.value !== snap.detectedVehicleId) {
        vehicleSelect.value = snap.detectedVehicleId;
        syncVehicleFields(getSelectedVehicle());
      }
      el('detectedTag').textContent = `Auto: ${snap.indicatorVehicleRaw || snap.detectedVehicleId}`;
    } else {
      el('detectedTag').textContent = snap.indicatorVehicleRaw ? `WT: ${snap.indicatorVehicleRaw}` : 'Manual';
    }

    if (el<HTMLInputElement>('chkAutoPing').checked && snap.objects.pingsAndMarkers.length > 0) {
      const latest = snap.objects.pingsAndMarkers[snap.objects.pingsAndMarkers.length - 1];
      if (latest.id !== lastSeenPingId) {
        lastSeenPingId = latest.id;
        lockedEnemyId = null;
        targetPoint = { x: latest.x, y: latest.y };
      }
    }

    if (lockedEnemyId) {
      const found = snap.objects.scoutedEnemies.find((e) => e.id === lockedEnemyId);
      if (found) targetPoint = { x: found.x, y: found.y };
      else lockedEnemyId = null;
    }

    renderEnemyList(snap, lockedEnemyId, (pt, enemyId) => {
      lockedEnemyId = enemyId; targetPoint = pt; void requestSolve();
    });
    if (targetPoint && activeOrigin()) void requestSolve();
  } catch {
    el('statusText').textContent = 'Servidor local desconectado';
    el('statusBox').dataset.state = 'offline';
  }
}

async function requestSolve(): Promise<void> {
  const origin = activeOrigin();
  if (!origin || !targetPoint || solvePending) return;
  solvePending = true;
  try {
    const res = await fetch('/api/solve', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        vehicleId: vehicleSelect.value, from: origin, to: targetPoint,
        heightmapId: heightmapSelect.value || null,
        manualDeltaZM: Number(el<HTMLInputElement>('rngDeltaZ').value),
        manualRidgeHeightM: Number(el<HTMLInputElement>('rngRidgeH').value),
        manualRidgePos: Number(el<HTMLInputElement>('rngRidgePos').value) / 100,
        overrides: readOverrides()
      })
    });
    if (!res.ok) return;
    lastSolve = (await res.json()) as SolveResponse;
    updateReadoutUI(lastSolve);
  } finally {
    solvePending = false;
  }
}

function renderLoop(): void {
  const size = mapCanvas.width;
  if (stateSnap) {
    drawTacticalMap({
      ctx: mapCtx, width: size, height: size, mapImg, view,
      mapWidthM: stateSnap.mapWidthM, mapHeightM: stateSnap.mapHeightM,
      gridBounds: stateSnap.gridBounds || null, objects: stateSnap.objects,
      origin: activeOrigin(), target: targetPoint, selectedEnemyId: lockedEnemyId,
      showAllies: el<HTMLInputElement>('chkShowAllies').checked,
      showRings: el<HTMLInputElement>('chkRangeRings').checked,
      maxRangeM: lastSolve?.solution.maxRangeFlatM || getSelectedVehicle().maxSightM,
      mapNotes: stateSnap.mapNotes || [],
      solution: lastSolve?.solution || null, azimuthDeg: lastSolve?.azimuthDeg ?? null
    });
  }
  drawProfileCanvas(profileCtx, profileCanvas.width, profileCanvas.height, lastSolve?.terrain || null, lastSolve?.solution || null);
  requestAnimationFrame(renderLoop);
}

function bindEvents(): void {
  el('btnModeLive').addEventListener('click', () => void setMode('live'));
  el('btnModeDemo').addEventListener('click', () => void setMode('demo'));
  demoMapSelect.addEventListener('change', () => void setMode('demo', demoMapSelect.value));
  el('btnDemoPing').addEventListener('click', async () => {
    await fetch('/api/demo/ping', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ x: 0.48 + Math.random() * 0.34, y: 0.22 + Math.random() * 0.44 })
    });
    void pollState();
  });

  vehicleSelect.addEventListener('change', () => { syncVehicleFields(getSelectedVehicle()); void requestSolve(); });
  el('btnResetCalib').addEventListener('click', () => {
    syncVehicleFields(getSelectedVehicle());
    el<HTMLInputElement>('rngVelScale').value = '1'; el<HTMLInputElement>('rngDragScale').value = '1';
    el('valVelScale').textContent = '1.00'; el('valDragScale').textContent = '1.00';
    void requestSolve();
  });
  for (const id of ['inpV0', 'inpVBurn', 'inpBurnTime', 'inpMaxElev', 'heightmapSelect']) {
    el(id).addEventListener('change', () => void requestSolve());
  }

  const bindRange = (id: string, outId: string, fmt: (v: number) => string) => {
    el<HTMLInputElement>(id).addEventListener('input', (e) => {
      el(outId).textContent = fmt(Number((e.target as HTMLInputElement).value));
      void requestSolve();
    });
  };
  bindRange('rngVelScale', 'valVelScale', (v) => v.toFixed(2));
  bindRange('rngDragScale', 'valDragScale', (v) => v.toFixed(2));
  bindRange('rngDeltaZ', 'valDeltaZ', (v) => `${v > 0 ? '+' : ''}${v} m`);
  bindRange('rngRidgeH', 'valRidgeH', (v) => `${v} m`);
  bindRange('rngRidgePos', 'valRidgePos', (v) => `${v}%`);

  document.querySelectorAll<HTMLButtonElement>('[data-dz]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const val = Number(btn.dataset.dz || 0);
      el<HTMLInputElement>('rngDeltaZ').value = String(val);
      el('valDeltaZ').textContent = `${val > 0 ? '+' : ''}${val} m`;
      void requestSolve();
    });
  });

  el('btnPointerMode').addEventListener('click', () => {
    pointerMode = pointerMode === 'target' ? 'origin' : 'target';
    el('btnPointerMode').textContent = pointerMode === 'target' ? 'Puntero: Blanco' : 'Puntero: Origen A';
    el('btnPointerMode').classList.toggle('active', pointerMode === 'origin');
  });
  el('btnResetOrigin').addEventListener('click', () => { customOrigin = null; void requestSolve(); });
  el('btnClearTarget').addEventListener('click', () => {
    targetPoint = null; lockedEnemyId = null; lastSolve = null;
    el('outSight').textContent = '-- m';
    el('outSightDelta').textContent = 'Hacé clic en el mapa o en un scouteado';
  });
  el('btnReloadHm').addEventListener('click', async () => { await fetch('/api/heightmaps/reload', { method: 'POST' }); void pollState(); });

  el<HTMLInputElement>('inpGridJump').addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter') return;
    const inp = ev.target as HTMLInputElement;
    if (jumpToGridCode(inp.value)) inp.select();
  });

  el('btnSaveNote').addEventListener('click', async () => {
    if (!targetPoint) return;
    await fetch('/api/notes', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mapSignature: stateSnap?.mapSignature, label: el<HTMLInputElement>('inpNoteLabel').value || 'Cota', x: targetPoint.x, y: targetPoint.y, z: Number(el<HTMLInputElement>('inpNoteZ').value) || 0 })
    });
    el<HTMLInputElement>('inpNoteLabel').value = '';
    void pollState();
  });

  el('btnFitTanks').addEventListener('click', () => fitToTankZone());
  el('btnCenterMe').addEventListener('click', () => { const o = activeOrigin(); if (o) centerOnNorm(o.x, o.y); });
  el('btnZoomIn').addEventListener('click', () => zoomAtCanvasPoint(mapCanvas.width * 0.5, mapCanvas.height * 0.5, 1.3));
  el('btnZoomOut').addEventListener('click', () => zoomAtCanvasPoint(mapCanvas.width * 0.5, mapCanvas.height * 0.5, 0.77));
  el('btnZoomReset').addEventListener('click', () => { view.zoom = 1; view.panX = 0; view.panY = 0; clampPan(); });

  mapCanvas.addEventListener('wheel', (ev) => {
    ev.preventDefault();
    const pt = pointerToCanvasPx(ev);
    zoomAtCanvasPoint(pt.px, pt.py, ev.deltaY < 0 ? 1.2 : 0.83);
  }, { passive: false });

  mapCanvas.addEventListener('contextmenu', (ev) => {
    ev.preventDefault();
    const pt = pointerToCanvasPx(ev);
    customOrigin = canvasToNorm(pt.px, pt.py, mapCanvas.width, view);
    void requestSolve();
  });

  // Pointer Events unificados: arrastrar izq/táctil mueve el mapa, clic corto marca blanco
  mapCanvas.addEventListener('pointerdown', (ev) => {
    if (ev.button !== 0 && ev.button !== 1) return;
    drag = { active: true, moved: ev.button === 1, button: ev.button, clientX: ev.clientX, clientY: ev.clientY, panX: view.panX, panY: view.panY };
    mapCanvas.setPointerCapture(ev.pointerId);
  });

  mapCanvas.addEventListener('pointermove', (ev) => {
    if (!drag.active) return;
    const dx = ev.clientX - drag.clientX;
    const dy = ev.clientY - drag.clientY;
    if (!drag.moved && Math.hypot(dx, dy) > 5) {
      drag.moved = true;
      mapCanvas.style.cursor = 'grabbing';
    }
    if (drag.moved) {
      const scale = mapCanvas.width / mapCanvas.getBoundingClientRect().width;
      view.panX = drag.panX + dx * scale;
      view.panY = drag.panY + dy * scale;
      clampPan();
    }
  });

  mapCanvas.addEventListener('pointerup', (ev) => {
    if (!drag.active) return;
    const wasMoved = drag.moved;
    const btn = drag.button;
    drag.active = false;
    mapCanvas.style.cursor = 'crosshair';
    if (!wasMoved && btn === 0) {
      const pt = pointerToCanvasPx(ev);
      const norm = canvasToNorm(pt.px, pt.py, mapCanvas.width, view);
      if (pointerMode === 'origin') { customOrigin = norm; void requestSolve(); return; }
      const hitEnemy = findNearbyEnemy(pt.px, pt.py);
      lockedEnemyId = hitEnemy ? hitEnemy.id : null;
      targetPoint = hitEnemy ? { x: hitEnemy.x, y: hitEnemy.y } : norm;
      void requestSolve();
    }
  });

  el('btnOpenInspector').addEventListener('click', () => { inspectorDialog.showModal(); void refreshRawDump(); });
  el('btnRefreshRaw').addEventListener('click', () => void refreshRawDump());
}

async function setMode(mode: 'live' | 'demo', demoMapId?: string): Promise<void> {
  customOrigin = null; lockedEnemyId = null;
  await fetch('/api/mode', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mode, demoMapId }) });
  await pollState();
  if (mode === 'demo' && stateSnap?.objects.scoutedEnemies[0]) {
    const first = stateSnap.objects.scoutedEnemies[0];
    lockedEnemyId = first.id; targetPoint = { x: first.x, y: first.y }; void requestSolve();
  }
}

async function refreshRawDump(): Promise<void> {
  const res = await fetch('/api/raw');
  const data = (await res.json()) as { mapSignature: string; rawDump: unknown };
  el('rawSigLabel').textContent = `Firma mapa: ${data.mapSignature}`;
  el('rawJsonOutput').textContent = JSON.stringify(data.rawDump, null, 2);
}

function pointerToCanvasPx(ev: MouseEvent): { px: number; py: number } {
  const rect = mapCanvas.getBoundingClientRect();
  return {
    px: ((ev.clientX - rect.left) / rect.width) * mapCanvas.width,
    py: ((ev.clientY - rect.top) / rect.height) * mapCanvas.height
  };
}

function findNearbyEnemy(px: number, py: number) {
  if (!stateSnap) return null;
  return stateSnap.objects.scoutedEnemies.find((en) => {
    const ep = normToCanvas(en.x, en.y, mapCanvas.width, view);
    return Math.hypot(ep.px - px, ep.py - py) <= 18;
  }) || null;
}

void init();
