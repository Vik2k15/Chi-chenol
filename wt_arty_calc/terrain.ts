// Motor de terreno, heightmaps JSON y cotas guardadas por mapa (todos los mapas de War Thunder).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import type { HeightmapFile, HeightmapMeta, MapNote, NormPoint, TerrainProfile, TerrainSample, WtMapInfo } from './types.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const HEIGHTMAPS_DIR = path.join(__dirname, 'heightmaps');
const NOTES_FILE = path.join(HEIGHTMAPS_DIR, 'custom_notes.json');

const loadedHeightmaps = new Map<string, HeightmapFile>();

export function ensureHeightmapsDir(): void {
  if (!fs.existsSync(HEIGHTMAPS_DIR)) fs.mkdirSync(HEIGHTMAPS_DIR, { recursive: true });
}

export function reloadHeightmaps(): HeightmapMeta[] {
  ensureHeightmapsDir();
  loadedHeightmaps.clear();
  for (const file of fs.readdirSync(HEIGHTMAPS_DIR)) {
    if (!file.endsWith('.json') || file === 'custom_notes.json') continue;
    try {
      const raw = JSON.parse(fs.readFileSync(path.join(HEIGHTMAPS_DIR, file), 'utf8')) as HeightmapFile;
      if (raw && raw.id && Number(raw.width) > 1 && Number(raw.height) > 1 && Array.isArray(raw.grid)) {
        loadedHeightmaps.set(raw.id, raw);
      }
    } catch {
      // Ignora archivos inválidos
    }
  }
  return listHeightmaps();
}

export function listHeightmaps(): HeightmapMeta[] {
  const out: HeightmapMeta[] = [];
  for (const hm of loadedHeightmaps.values()) {
    out.push({
      id: hm.id,
      name: hm.name || hm.id,
      width: hm.width,
      height: hm.height,
      minZ: hm.minZ ?? 0,
      maxZ: hm.maxZ ?? 0,
      mapSignature: hm.mapSignature || null
    });
  }
  return out;
}

export function computeMapSignature(mapInfo: WtMapInfo | null | undefined): string {
  if (!mapInfo || !Array.isArray(mapInfo.map_min) || !Array.isArray(mapInfo.map_max)) return 'unknown';
  const [x0, y0] = mapInfo.map_min.map((n) => Math.round(Number(n) || 0));
  const [x1, y1] = mapInfo.map_max.map((n) => Math.round(Number(n) || 0));
  const [gx, gy] = (mapInfo.grid_steps || [0, 0]).map((n) => Math.round(Number(n) || 0));
  return `wt_${x0}_${y0}_${x1}_${y1}_g${gx}x${gy}`;
}

export function sampleHeightmapZ(mapId: string, normX: number, normY: number): number | null {
  const hm = loadedHeightmaps.get(mapId);
  if (!hm) return null;
  const u = clamp(normX, 0, 1) * (hm.width - 1);
  const v = clamp(normY, 0, 1) * (hm.height - 1);
  const x0 = Math.floor(u);
  const y0 = Math.floor(v);
  const x1 = Math.min(hm.width - 1, x0 + 1);
  const y1 = Math.min(hm.height - 1, y0 + 1);
  const fx = u - x0;
  const fy = v - y0;

  const g = hm.grid;
  const z00 = Number(g[y0 * hm.width + x0]) || 0;
  const z10 = Number(g[y0 * hm.width + x1]) || 0;
  const z01 = Number(g[y1 * hm.width + x0]) || 0;
  const z11 = Number(g[y1 * hm.width + x1]) || 0;

  return (z00 + (z10 - z00) * fx) + ((z01 + (z11 - z01) * fx) - (z00 + (z10 - z00) * fx)) * fy;
}

export function sampleDemoTerrainZ(demoMapId: string, normX: number, normY: number): number {
  const x = clamp(normX, 0, 1);
  const y = clamp(normY, 0, 1);
  if (demoMapId === 'carpathians') {
    const castle = 54 * Math.exp(-(((x - 0.5) ** 2) / 0.04 + ((y - 0.36) ** 2) / 0.035));
    const eastRidge = 34 * Math.exp(-(((x - 0.78) ** 2) / 0.03 + ((y - 0.65) ** 2) / 0.06));
    return Math.max(0, 18 + castle + eastRidge + 8 * Math.sin(x * 9.5) * Math.cos(y * 7.2));
  }
  if (demoMapId === 'fulda') {
    const hillA = 44 * Math.exp(-(((x - 0.42) ** 2) / 0.05 + ((y - 0.52) ** 2) / 0.05));
    const hillB = 38 * Math.exp(-(((x - 0.72) ** 2) / 0.04 + ((y - 0.28) ** 2) / 0.04));
    return Math.max(0, 22 + hillA + hillB + 7 * Math.sin((x + y) * 8));
  }
  if (demoMapId === 'tunisia') {
    const canyon = -18 * Math.exp(-(((x - 0.48) ** 2) / 0.008));
    const plateau = 26 * Math.exp(-(((x - 0.24) ** 2) / 0.06 + ((y - 0.44) ** 2) / 0.08));
    return Math.max(2, 24 + canyon + plateau + 5 * Math.cos(y * 11));
  }
  const northHill = 28 * Math.exp(-(((x - 0.62) ** 2) / 0.05 + ((y - 0.24) ** 2) / 0.035));
  const westHill = 22 * Math.exp(-(((x - 0.22) ** 2) / 0.045 + ((y - 0.66) ** 2) / 0.05));
  const lake = -6 * Math.exp(-(((x - 0.52) ** 2) / 0.03 + ((y - 0.78) ** 2) / 0.025));
  return Math.max(0, 14 + northHill + westHill + lake + 3 * Math.sin(x * 12));
}

export interface BuildTerrainInput {
  from: NormPoint;
  to: NormPoint;
  horizontalDistM: number;
  mode?: 'live' | 'demo';
  demoMapId?: string;
  heightmapId?: string | null;
  manualDeltaZM?: number;
  manualRidgeHeightM?: number;
  manualRidgePos?: number;
  steps?: number;
}

export function buildTerrainProfile({
  from,
  to,
  horizontalDistM,
  mode = 'live',
  demoMapId = 'carpathians',
  heightmapId = null,
  manualDeltaZM = 0,
  manualRidgeHeightM = 0,
  manualRidgePos = 0.5,
  steps = 56
}: BuildTerrainInput): TerrainProfile {
  const samples: TerrainSample[] = [];
  const useLoadedHm = Boolean(heightmapId && loadedHeightmaps.has(heightmapId));
  const useDemoHm = mode === 'demo' && !useLoadedHm;

  if (useLoadedHm || useDemoHm) {
    const sampler = (nx: number, ny: number): number =>
      useLoadedHm && heightmapId ? (sampleHeightmapZ(heightmapId, nx, ny) ?? 0) : sampleDemoTerrainZ(demoMapId, nx, ny);

    const zStart = sampler(from.x, from.y);
    const zEnd = sampler(to.x, to.y);
    const extraOffset = Number(manualDeltaZM) || 0;

    for (let i = 0; i <= steps; i++) {
      const f = i / steps;
      const absZ = sampler(from.x + (to.x - from.x) * f, from.y + (to.y - from.y) * f) + extraOffset * f;
      samples.push({ x: round(f * horizontalDistM, 1), absZ: round(absZ, 1), relY: round(absZ - zStart, 1) });
    }

    return {
      source: useLoadedHm ? `heightmap:${heightmapId}` : `demo_terrain:${demoMapId}`,
      hasRealTerrain: true,
      zStart: round(zStart, 1),
      zEnd: round(zEnd + extraOffset, 1),
      deltaZM: round((zEnd - zStart) + extraOffset, 1),
      samples
    };
  }

  const dz = Number(manualDeltaZM) || 0;
  const ridgeH = Math.max(0, Number(manualRidgeHeightM) || 0);
  const ridgePos = clamp(Number(manualRidgePos ?? 0.5), 0.12, 0.88);

  for (let i = 0; i <= steps; i++) {
    const f = i / steps;
    const bump = ridgeH > 0 ? ridgeH * Math.exp(-(((f - ridgePos) ** 2) / 0.018)) : 0;
    const relY = dz * f + bump;
    samples.push({ x: round(f * horizontalDistM, 1), absZ: round(relY, 1), relY: round(relY, 1) });
  }

  return {
    source: ridgeH > 0 ? 'manual_with_ridge' : 'manual_slope',
    hasRealTerrain: false,
    zStart: 0,
    zEnd: round(dz, 1),
    deltaZM: round(dz, 1),
    samples
  };
}

export function loadCustomNotes(): Record<string, MapNote[]> {
  ensureHeightmapsDir();
  if (!fs.existsSync(NOTES_FILE)) return {};
  try {
    return JSON.parse(fs.readFileSync(NOTES_FILE, 'utf8')) as Record<string, MapNote[]>;
  } catch {
    return {};
  }
}

export function saveCustomNote(mapSignature: string, note: Partial<MapNote>): MapNote[] {
  ensureHeightmapsDir();
  const all = loadCustomNotes();
  if (!all[mapSignature]) all[mapSignature] = [];
  all[mapSignature].push({
    id: `n_${Date.now()}`,
    label: String(note.label || 'Cota').slice(0, 48),
    x: clamp(Number(note.x) || 0.5, 0, 1),
    y: clamp(Number(note.y) || 0.5, 0, 1),
    z: Number(note.z) || 0
  });
  fs.writeFileSync(NOTES_FILE, JSON.stringify(all, null, 2), 'utf8');
  return all[mapSignature];
}

export function deleteCustomNote(mapSignature: string, noteId: string): MapNote[] {
  ensureHeightmapsDir();
  const all = loadCustomNotes();
  if (!all[mapSignature]) return [];
  all[mapSignature] = all[mapSignature].filter((n) => n.id !== noteId);
  fs.writeFileSync(NOTES_FILE, JSON.stringify(all, null, 2), 'utf8');
  return all[mapSignature];
}

function clamp(v: number, lo: number, hi: number): number {
  return Math.max(lo, Math.min(hi, v));
}

function round(v: number, dec: number): number {
  const f = 10 ** dec;
  return Math.round(v * f) / f;
}
