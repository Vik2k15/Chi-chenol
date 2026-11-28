// Helpers de renderizado DOM y fallbacks modernos para la UI (TypeScript puro).
import type {
  BallisticSolution,
  GridBounds,
  HeightmapMeta,
  MapNote,
  NormPoint,
  TelemetrySnapshot,
  TerrainProfile
} from '../types.ts';
import { canvasToNorm, normToCanvas } from './canvas.ts';
import type { MapViewState } from './canvas.ts';

export interface ApiStateResponse extends TelemetrySnapshot {
  heightmaps: HeightmapMeta[];
  mapNotes: MapNote[];
}

export interface SolveResponse {
  azimuthDeg: number;
  compass: string;
  relativeBearingDeg: number | null;
  terrain: TerrainProfile;
  solution: BallisticSolution;
}

export const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;

export function updateStatusBar(snap: ApiStateResponse): void {
  const box = el('statusBox');
  const txt = el('statusText');
  el('mapSizeLabel').textContent = `Mapa: ${Math.round(snap.mapWidthM)} × ${Math.round(snap.mapHeightM)} m`;
  el('allyCount').textContent = String(snap.objects.allies.length);
  el('enemyCount').textContent = String(snap.objects.scoutedEnemies.length);

  const isDemo = snap.mode === 'demo';
  el('btnModeDemo').classList.toggle('active', isDemo);
  el('btnModeLive').classList.toggle('active', !isDemo);
  el('demoMapSelect').classList.toggle('hidden', !isDemo);
  el('btnDemoPing').classList.toggle('hidden', !isDemo);

  if (snap.status === 'DEMO_MODE') {
    box.dataset.state = 'demo';
    txt.textContent = `DEMO · ${snap.demoMapName || snap.demoMapId}`;
  } else if (snap.status === 'CONNECTED_BATTLE') {
    box.dataset.state = 'battle';
    txt.textContent = `EN BATALLA · ${snap.objects.rawCount} objetos`;
  } else if (snap.status === 'HANGAR_OR_LOADING') {
    box.dataset.state = 'hangar';
    txt.textContent = 'War Thunder en hangar / cargando';
  } else {
    box.dataset.state = 'offline';
    txt.textContent = 'War Thunder cerrado (127.0.0.1:8111)';
  }
}

export function updateHeightmapDropdown(selectEl: HTMLSelectElement, list: HeightmapMeta[]): void {
  const current = selectEl.value;
  if (selectEl.options.length === list.length + 1) return;
  selectEl.innerHTML = '<option value="">Ninguno (desnivel manual / Demo)</option>';
  for (const hm of list) {
    const opt = document.createElement('option');
    opt.value = hm.id;
    opt.textContent = `${hm.name} (${hm.minZ}m..${hm.maxZ}m)`;
    selectEl.appendChild(opt);
  }
  selectEl.value = current;
}

export function renderEnemyList(
  snap: ApiStateResponse,
  lockedEnemyId: string | null,
  onSelect: (target: NormPoint, enemyId: string | null) => void
): void {
  const ul = el('enemyList');
  ul.innerHTML = '';
  const items = [
    ...snap.objects.pingsAndMarkers.map((p) => ({
      id: p.id,
      x: p.x,
      y: p.y,
      label: p.isSquadStyle ? '★ Puntero escuadrón / Ping' : `⚑ Ping (${p.icon})`,
      meta: 'Marcador activo',
      isEnemy: false
    })),
    ...snap.objects.scoutedEnemies.map((e) => ({
      id: e.id,
      x: e.x,
      y: e.y,
      label: `${e.unitClass}${e.blink > 0 ? ' (Scouteado)' : ''}`,
      meta: `${e.distM ?? '--'} m · ${e.azimuthDeg ?? '--'}°`,
      isEnemy: true
    }))
  ];

  if (items.length === 0) {
    const li = document.createElement('li');
    li.className = 'empty-item';
    li.textContent = 'Sin enemigos scouteados ni pings en el minimapa.';
    ul.appendChild(li);
    return;
  }

  for (const item of items) {
    const li = document.createElement('li');
    li.className = `target-item${lockedEnemyId === item.id ? ' selected' : ''}`;
    const left = document.createElement('strong');
    left.textContent = item.label;
    const right = document.createElement('span');
    right.className = 'target-meta';
    right.textContent = item.meta;
    li.append(left, right);
    li.addEventListener('click', () => onSelect({ x: item.x, y: item.y }, item.isEnemy ? item.id : null));
    ul.appendChild(li);
  }
}

export function renderNotesList(
  notes: MapNote[],
  onSelect: (note: MapNote) => void,
  onDelete: (noteId: string) => void
): void {
  const ul = el('notesList');
  ul.innerHTML = '';
  for (const n of notes) {
    const li = document.createElement('li');
    li.className = 'target-item';
    const left = document.createElement('span');
    left.textContent = `${n.label} (${n.z} m)`;
    const delBtn = document.createElement('button');
    delBtn.type = 'button';
    delBtn.className = 'btn btn-xs';
    delBtn.textContent = '✕';
    delBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      onDelete(n.id);
    });
    li.addEventListener('click', () => onSelect(n));
    li.append(left, delBtn);
    ul.appendChild(li);
  }
}

export function updateReadoutUI(res: SolveResponse): void {
  const sol = res.solution;
  el('outAzimuth').textContent = `${res.azimuthDeg.toFixed(1)}° ${res.compass}`;
  el('outBearingRel').textContent =
    res.relativeBearingDeg === null
      ? 'Rumbo relativo: sin dato de casco'
      : `Giro: ${res.relativeBearingDeg >= 0 ? '+' : ''}${res.relativeBearingDeg}° ${res.relativeBearingDeg >= 0 ? 'DER' : 'IZQ'}`;

  el('outDist').textContent = `${sol.horizontalDistM} m`;
  el('outDeltaZ').textContent = `Δz: ${sol.deltaZM >= 0 ? '+' : ''}${sol.deltaZM} m · Inclinada: ${sol.slantDistM} m`;

  const ter = res.terrain;
  el('terrainStatus').textContent = ter.hasRealTerrain
    ? `Relieve activo (${ter.source}) · Z ${ter.zStart}m → ${ter.zEnd}m`
    : ter.source === 'manual_with_ridge'
      ? `Manual + loma ${el<HTMLInputElement>('rngRidgeH').value} m`
      : 'Terreno manual (Δz)';

  if (sol.lowArc) {
    const a = sol.lowArc;
    el('outSight').textContent = `${a.sightDistM} m`;
    const deltaSign = a.sightDeltaM >= 0 ? '+' : '';
    el('outSightDelta').textContent = a.terrainBlocked
      ? `⚠ BLOQUEADO a ${a.obstacleAtM} m (probá arco alto)`
      : `Corrección Δz: ${deltaSign}${a.sightDeltaM} m · Libre (+${a.clearanceMinM} m)`;
    el('outFlight').textContent = `${a.timeOfFlightS} s`;
    el('outElev').textContent = `Ángulo: ${a.elevationDeg}° (${a.elevationMils} mil) · Apogeo: ${a.apexM} m`;
  } else {
    el('outSight').textContent = 'FUERA';
    el('outSightDelta').textContent = `Alcance máx plano: ~${sol.maxRangeFlatM} m`;
    el('outFlight').textContent = '-- s';
    el('outElev').textContent = 'Fuera de envolvente balística';
  }

  if (sol.highArc) {
    const h = sol.highArc;
    el('outHighArc').textContent = `${h.elevationDeg}°`;
    el('outHighArcSub').textContent = h.terrainBlocked
      ? `⚠ Bloqueado a ${h.obstacleAtM} m · ${h.timeOfFlightS} s`
      : `Vuelo ${h.timeOfFlightS} s · Apogeo ${h.apexM} m · Libre`;
  } else {
    el('outHighArc').textContent = 'N/D';
    el('outHighArcSub').textContent = 'Sin solución >45° para este cañón/distancia';
  }
}

// Fallback obligatorio para navegadores sin <dialog closedby="any"> (Safari)
export function setupLightDismissFallback(dialog: HTMLDialogElement): void {
  if ('closedBy' in HTMLDialogElement.prototype) return;
  dialog.addEventListener('click', (event) => {
    if (event.target !== dialog) return;
    const rect = dialog.getBoundingClientRect();
    const inside =
      rect.top <= event.clientY &&
      event.clientY <= rect.top + rect.height &&
      rect.left <= event.clientX &&
      event.clientX <= rect.left + rect.width;
    if (!inside) dialog.close();
  });
}

// Fallback de progreso visual en sliders solo cuando accent-color no está soportado
export function setupRangeProgressFallback(): void {
  if (CSS.supports('accent-color', 'auto')) return;
  document.querySelectorAll<HTMLInputElement>('input[type="range"]').forEach((slider) => {
    const sync = () => {
      const min = Number(slider.min || 0);
      const max = Number(slider.max || 100);
      const pct = ((Number(slider.value) - min) / Math.max(1, max - min)) * 100;
      slider.style.setProperty('--progress', `${pct}%`);
    };
    sync();
    slider.addEventListener('input', sync);
  });
}

export function clampMapPan(view: MapViewState, size: number): void {
  const maxPan = size * 0.55 * view.zoom;
  view.panX = Math.max(-maxPan, Math.min(maxPan, view.panX));
  view.panY = Math.max(-maxPan, Math.min(maxPan, view.panY));
  el('btnZoomReset').textContent = `${Math.round(view.zoom * 100)}%`;
}

export function centerMapOnNorm(view: MapViewState, size: number, nx: number, ny: number, newZoom?: number): void {
  if (typeof newZoom === 'number') view.zoom = Math.max(1, Math.min(12, newZoom));
  view.panX = (0.5 - nx) * size * view.zoom;
  view.panY = (0.5 - ny) * size * view.zoom;
  clampMapPan(view, size);
}

export function fitMapToTankZone(view: MapViewState, size: number, gb: GridBounds | null | undefined): void {
  if (!gb || (gb.width >= 0.92 && gb.height >= 0.92)) {
    view.zoom = 1; view.panX = 0; view.panY = 0;
    clampMapPan(view, size);
    return;
  }
  centerMapOnNorm(view, size, gb.left + gb.width * 0.5, gb.top + gb.height * 0.5, 0.92 / Math.max(gb.width, gb.height));
}

export function zoomMapAtPoint(view: MapViewState, size: number, px: number, py: number, factor: number): void {
  const before = canvasToNorm(px, py, size, view);
  view.zoom = Math.max(1, Math.min(12, view.zoom * factor));
  const after = normToCanvas(before.x, before.y, size, view);
  view.panX += px - after.px;
  view.panY += py - after.py;
  clampMapPan(view, size);
}

export function parseGridInput(code: string, gb: GridBounds | null | undefined): NormPoint | null {
  if (!gb) return null;
  const m = code.trim().toUpperCase().match(/^([A-Z])\s*(\d{1,2})$/);
  if (!m) return null;
  const r = m[1].charCodeAt(0) - 65;
  const c = Number(m[2]) - 1;
  if (r < 0 || r >= gb.rows || c < 0 || c >= gb.cols) return null;
  return { x: gb.left + (c + 0.5) * gb.stepX, y: gb.top + (r + 0.5) * gb.stepY };
}
