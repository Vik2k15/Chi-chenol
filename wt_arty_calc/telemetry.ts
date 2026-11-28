// Telemetría solo-lectura de War Thunder (http://127.0.0.1:8111) + delegación al Modo Demo.
import { computeAzimuth } from './ballistics.ts';
import { matchVehicleFromIndicator } from './vehicles.ts';
import { computeMapSignature } from './terrain.ts';
import { DEMO_MAPS, buildDemoSnapshot } from './demo_sim.ts';
import type { ClassifiedMapObjects, GridBounds, PingMarkerObject, TelemetrySnapshot, UnitObject, WtMapInfo } from './types.ts';

export { DEMO_MAPS };

export function computeGridBounds(mapInfo: WtMapInfo | null | undefined): GridBounds | null {
  if (!mapInfo?.valid || !Array.isArray(mapInfo.map_min) || !Array.isArray(mapInfo.map_max)) return null;
  const mapW = Math.max(100, Math.abs(mapInfo.map_max[0] - mapInfo.map_min[0]));
  const mapH = Math.max(100, Math.abs(mapInfo.map_max[1] - mapInfo.map_min[1]));
  const gSize = Array.isArray(mapInfo.grid_size) ? mapInfo.grid_size : [mapW, mapH];
  const gSteps = Array.isArray(mapInfo.grid_steps) ? mapInfo.grid_steps : [mapW / 10, mapH / 10];
  const gZero = Array.isArray(mapInfo.grid_zero) ? mapInfo.grid_zero : [mapInfo.map_min[0], mapInfo.map_max[1]];

  const left = (gZero[0] - mapInfo.map_min[0]) / mapW;
  const top = (mapInfo.map_max[1] - gZero[1]) / mapH;
  const width = Math.max(0.05, Math.min(1, gSize[0] / mapW));
  const height = Math.max(0.05, Math.min(1, gSize[1] / mapH));
  const stepX = Math.max(0.01, gSteps[0] / mapW);
  const stepY = Math.max(0.01, gSteps[1] / mapH);

  return {
    left: Math.max(0, Math.min(0.95, left)),
    top: Math.max(0, Math.min(0.95, top)),
    width,
    height,
    stepX,
    stepY,
    cols: Math.max(1, Math.min(26, Math.round(gSize[0] / Math.max(10, gSteps[0])))),
    rows: Math.max(1, Math.min(26, Math.round(gSize[1] / Math.max(10, gSteps[1]))))
  };
}

export function gridCodeToNorm(code: string, bounds: GridBounds | null): { x: number; y: number } | null {
  if (!bounds) return null;
  const m = code.trim().toUpperCase().match(/^([A-Z])\s*(\d{1,2})$/);
  if (!m) return null;
  const rowIdx = m[1].charCodeAt(0) - 65;
  const colIdx = Number(m[2]) - 1;
  if (rowIdx < 0 || rowIdx >= bounds.rows || colIdx < 0 || colIdx >= bounds.cols) return null;
  return {
    x: bounds.left + (colIdx + 0.5) * bounds.stepX,
    y: bounds.top + (rowIdx + 0.5) * bounds.stepY
  };
}

export function parseChatGridPings(chatMsgs: unknown, bounds: GridBounds | null): PingMarkerObject[] {
  if (!Array.isArray(chatMsgs) || !bounds) return [];
  const out: PingMarkerObject[] = [];
  for (const raw of chatMsgs.slice(-8)) {
    if (!raw || typeof raw !== 'object') continue;
    const item = raw as Record<string, unknown>;
    const msg = String(item.msg || '');
    const m = msg.match(/\[([A-Za-z]\d{1,2})\]/);
    if (!m) continue;
    const pos = gridCodeToNorm(m[1], bounds);
    if (!pos) continue;
    out.push({
      id: `chat_${item.id ?? msg.length}_${m[1].toUpperCase()}`,
      x: pos.x,
      y: pos.y,
      color: '#facc15',
      icon: `Chat [${m[1].toUpperCase()}]`,
      type: 'chat_grid',
      blink: 2,
      isSquadStyle: true
    });
  }
  return out;
}

export function parseColorRgb(obj: Record<string, unknown>): { r: number; g: number; b: number } {
  const arr = obj['color[]'];
  if (Array.isArray(arr) && arr.length >= 3) {
    return { r: Number(arr[0]) || 0, g: Number(arr[1]) || 0, b: Number(arr[2]) || 0 };
  }
  const hex = String(obj.color || '').replace('#', '').trim();
  if (hex.length !== 6) return { r: 180, g: 180, b: 180 };
  return {
    r: parseInt(hex.slice(0, 2), 16) || 0,
    g: parseInt(hex.slice(2, 4), 16) || 0,
    b: parseInt(hex.slice(4, 6), 16) || 0
  };
}

export function classifyMapObjects(rawList: unknown, mapWidthM: number, mapHeightM: number): ClassifiedMapObjects {
  const result: ClassifiedMapObjects = {
    player: null,
    allies: [],
    scoutedEnemies: [],
    captureZones: [],
    pingsAndMarkers: [],
    airfields: [],
    rawCount: Array.isArray(rawList) ? rawList.length : 0
  };

  if (!Array.isArray(rawList)) return result;

  rawList.forEach((raw, idx) => {
    if (!raw || typeof raw !== 'object') return;
    const obj = raw as Record<string, unknown>;
    const x = Number(obj.x);
    const y = Number(obj.y);

    if (!Number.isFinite(x) || !Number.isFinite(y)) {
      if (obj.type === 'airfield' && Number.isFinite(Number(obj.sx)) && Number.isFinite(Number(obj.sy))) {
        result.airfields.push({
          id: `af_${idx}`,
          sx: Number(obj.sx), sy: Number(obj.sy), ex: Number(obj.ex), ey: Number(obj.ey),
          color: String(obj.color || '#ffffff')
        });
      }
      return;
    }

    const icon = String(obj.icon || '');
    const type = String(obj.type || '');
    const color = String(obj.color || '#cccccc');
    const rgb = parseColorRgb(obj);
    const blink = Number(obj.blink || 0);

    const isRed = rgb.r > 175 && rgb.g < 115 && rgb.b < 115;
    const isBlueOrCyan = rgb.b > 165 && rgb.r < 125;
    const isSquadGreen = rgb.g > 165 && rgb.r < 140 && rgb.b < 140;
    const isYellow = rgb.r > 195 && rgb.g > 165 && rgb.b < 95;

    if (icon === 'Player') {
      const dx = Number(obj.dx || 0);
      const dy = Number(obj.dy || 0);
      const headingDeg = Math.hypot(dx, dy) > 0.001 ? computeAzimuth(dx, dy).azimuthDeg : null;
      result.player = { id: 'player', x, y, dx, dy, headingDeg, color, icon };
      return;
    }

    if (type === 'capture_zone') {
      result.captureZones.push({
        id: `cap_${idx}`,
        x, y, color, icon,
        side: isRed ? 'enemy' : isBlueOrCyan ? 'ally' : 'neutral',
        zoneLabel: typeof obj.zone_label === 'string' ? obj.zone_label : undefined
      });
      return;
    }

    const lowerIcon = icon.toLowerCase();
    const isPingMarker =
      type === 'point' || type === 'attention' ||
      lowerIcon.includes('attention') || lowerIcon.includes('target') ||
      lowerIcon.includes('squad') || lowerIcon.includes('ping') ||
      (isYellow && type !== 'ground_model' && type !== 'aircraft');

    if (isPingMarker) {
      result.pingsAndMarkers.push({
        id: `ping_${idx}_${Math.round(x * 1000)}_${Math.round(y * 1000)}`,
        x, y, color, icon: icon || type || 'Marker', type, blink,
        isSquadStyle: isYellow || lowerIcon.includes('squad')
      });
      return;
    }

    if (type.startsWith('respawn_base')) return;

    if (type === 'ground_model' || type === 'aircraft') {
      const isAlly = isBlueOrCyan || isSquadGreen;
      const entry: UnitObject = {
        id: `${isAlly ? 'al' : 'en'}_${idx}`,
        x, y, color,
        icon: icon || (type === 'aircraft' ? 'Aircraft' : 'Tank'),
        unitClass: mapIconToLabel(icon, type),
        type, blink,
        isAir: type === 'aircraft',
        isSquad: isSquadGreen,
        isScouted: !isAlly
      };

      if (isAlly) result.allies.push(entry);
      else result.scoutedEnemies.push(entry);
      return;
    }

    if (blink > 0 || isYellow) {
      result.pingsAndMarkers.push({
        id: `misc_${idx}`,
        x, y, color, icon: icon || type || 'Ping', type, blink, isSquadStyle: isYellow
      });
    }
  });

  if (result.player) {
    const px = result.player.x * mapWidthM;
    const py = result.player.y * mapHeightM;
    for (const en of result.scoutedEnemies) {
      const dx = en.x * mapWidthM - px;
      const dy = en.y * mapHeightM - py;
      en.distM = Math.round(Math.hypot(dx, dy));
      en.azimuthDeg = computeAzimuth(dx, dy).azimuthDeg;
    }
    result.scoutedEnemies.sort((a, b) => (a.distM ?? 99999) - (b.distM ?? 99999));
  }

  return result;
}

function mapIconToLabel(icon: string, type: string): string {
  const k = icon.toLowerCase();
  if (type === 'aircraft' || k.includes('fighter') || k.includes('bomber') || k.includes('assault')) return 'Aéreo';
  if (k === 'ifv') return 'VCI / IFV';
  if (k.includes('heavy')) return 'Pesado';
  if (k.includes('light')) return 'Liviano';
  if (k.includes('spaa') || k.includes('aaa')) return 'Antiaéreo';
  if (k.includes('destroyer') || k.includes('td')) return 'Cazatanques';
  if (k.includes('medium') || k.includes('tank')) return 'Tanque';
  return icon || 'Unidad';
}

export class TelemetryBridge {
  wtBaseUrl: string;
  mode: 'live' | 'demo';
  demoMapId: string;
  demoStartTs: number;
  demoPing: { x: number; y: number; expiresAt: number } | null;
  lastMapGen: number;
  state: TelemetrySnapshot;
  private _timer: ReturnType<typeof setInterval> | null;
  private _polling: boolean;

  constructor(wtBaseUrl = 'http://127.0.0.1:8111') {
    this.wtBaseUrl = wtBaseUrl.replace(/\/$/, '');
    this.mode = 'live';
    this.demoMapId = 'carpathians';
    this.demoStartTs = Date.now();
    this.demoPing = null;
    this.lastMapGen = 0;
    this._timer = null;
    this._polling = false;
    this.state = {
      status: 'WT_OFFLINE', mode: 'live', wtReachable: false, inMatch: false,
      updatedAt: Date.now(), mapInfo: null, gridBounds: null, mapSignature: 'unknown',
      mapWidthM: 2000, mapHeightM: 2000, objects: classifyMapObjects([], 2000, 2000),
      indicatorVehicleRaw: null, detectedVehicleId: null,
      rawDump: { mapInfo: null, mapObj: [], indicators: null, gameChat: [] }
    };
  }

  setMode(mode: 'live' | 'demo' | undefined, demoMapId?: string): void {
    if (mode === 'live' || mode === 'demo') this.mode = mode;
    if (demoMapId && DEMO_MAPS[demoMapId]) this.demoMapId = demoMapId;
    if (this.mode === 'demo') {
      const snap = buildDemoSnapshot(this.demoMapId, this.demoStartTs, this.demoPing, classifyMapObjects);
      snap.gridBounds = computeGridBounds(snap.mapInfo);
      this.state = snap;
    }
  }

  triggerDemoPing(x?: number, y?: number): void {
    this.demoPing = {
      x: Math.max(0.05, Math.min(0.95, Number(x) || 0.64)),
      y: Math.max(0.05, Math.min(0.95, Number(y) || 0.38)),
      expiresAt: Date.now() + 20000
    };
  }

  start(intervalMs = 250): void {
    if (this._timer) return;
    void this._pollOnce();
    this._timer = setInterval(() => void this._pollOnce(), intervalMs);
  }

  stop(): void {
    if (this._timer) { clearInterval(this._timer); this._timer = null; }
  }

  getSnapshot(): TelemetrySnapshot {
    if (this.mode === 'demo') {
      const snap = buildDemoSnapshot(this.demoMapId, this.demoStartTs, this.demoPing, classifyMapObjects);
      snap.gridBounds = computeGridBounds(snap.mapInfo);
      this.state = snap;
    }
    return this.state;
  }

  async fetchJson<T>(endpoint: string, timeoutMs = 800): Promise<T> {
    const res = await fetch(`${this.wtBaseUrl}/${endpoint}`, { signal: AbortSignal.timeout(timeoutMs) });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return (await res.json()) as T;
  }

  private async _pollOnce(): Promise<void> {
    if (this.mode === 'demo' || this._polling) return;
    this._polling = true;
    try {
      const [mapInfo, mapObj, indicators, gameChat] = await Promise.all([
        this.fetchJson<WtMapInfo>('map_info.json', 850),
        this.fetchJson<unknown[]>('map_obj.json', 850),
        this.fetchJson<Record<string, unknown>>('indicators', 850).catch(() => null),
        this.fetchJson<unknown[]>('gamechat?lastId=0', 850).catch(() => [])
      ]);

      const valid = Boolean(mapInfo?.valid && Array.isArray(mapInfo.map_min) && Array.isArray(mapInfo.map_max));
      const mapWidthM = valid && mapInfo.map_min && mapInfo.map_max ? Math.max(200, Math.abs(mapInfo.map_max[0] - mapInfo.map_min[0])) : 2000;
      const mapHeightM = valid && mapInfo.map_min && mapInfo.map_max ? Math.max(200, Math.abs(mapInfo.map_max[1] - mapInfo.map_min[1])) : 2000;
      const gridBounds = valid ? computeGridBounds(mapInfo) : null;
      const mapGen = Number(mapInfo?.map_generation || 0);
      if (mapGen !== this.lastMapGen) this.lastMapGen = mapGen;

      const objects = valid ? classifyMapObjects(mapObj, mapWidthM, mapHeightM) : classifyMapObjects([], mapWidthM, mapHeightM);
      if (valid && gridBounds) {
        objects.pingsAndMarkers.push(...parseChatGridPings(gameChat, gridBounds));
      }

      const rawType = indicators && indicators.valid ? String(indicators.type || '') : null;

      this.state = {
        status: valid ? 'CONNECTED_BATTLE' : 'HANGAR_OR_LOADING',
        mode: 'live', wtReachable: true, inMatch: valid, updatedAt: Date.now(),
        mapGeneration: mapGen, mapInfo: valid ? mapInfo : null, gridBounds,
        mapSignature: valid ? computeMapSignature(mapInfo) : 'hangar',
        mapWidthM, mapHeightM, objects,
        indicatorVehicleRaw: rawType, detectedVehicleId: matchVehicleFromIndicator(rawType),
        rawDump: { mapInfo, mapObj: Array.isArray(mapObj) ? mapObj : [], indicators, gameChat: Array.isArray(gameChat) ? gameChat : [] }
      };
    } catch {
      this.state = { ...this.state, status: 'WT_OFFLINE', mode: 'live', wtReachable: false, inMatch: false, updatedAt: Date.now() };
    } finally {
      this._polling = false;
    }
  }
}
