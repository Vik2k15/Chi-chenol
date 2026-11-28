// Generador del Modo Demo (mapas de prueba con aliados, enemigos scouteados móviles y ping de escuadrón).
import type { ClassifiedMapObjects, TelemetrySnapshot, WtMapInfo } from './types.ts';

export interface DemoMapDef {
  id: string;
  name: string;
  sizeM: number;
  gridSteps: [number, number];
  playerStart: { x: number; y: number; headingDeg: number };
}

export const DEMO_MAPS: Record<string, DemoMapDef> = {
  carpathians: {
    id: 'carpathians',
    name: 'Cárpatos (Demo con colinas)',
    sizeM: 1800,
    gridSteps: [200, 200],
    playerStart: { x: 0.24, y: 0.72, headingDeg: 48 }
  },
  poland: {
    id: 'poland',
    name: 'Polonia (Demo urbano/colinas)',
    sizeM: 2200,
    gridSteps: [220, 220],
    playerStart: { x: 0.19, y: 0.55, headingDeg: 82 }
  },
  fulda: {
    id: 'fulda',
    name: 'Fulda (Demo largo alcance)',
    sizeM: 3200,
    gridSteps: [320, 320],
    playerStart: { x: 0.16, y: 0.66, headingDeg: 62 }
  },
  tunisia: {
    id: 'tunisia',
    name: 'Túnez (Demo cañón/meseta)',
    sizeM: 2000,
    gridSteps: [200, 200],
    playerStart: { x: 0.21, y: 0.32, headingDeg: 118 }
  }
};

export function buildDemoSnapshot(
  demoMapId: string,
  demoStartTs: number,
  demoPing: { x: number; y: number; expiresAt: number } | null,
  classifier: (raw: unknown, w: number, h: number) => ClassifiedMapObjects
): TelemetrySnapshot {
  const cfg = DEMO_MAPS[demoMapId] || DEMO_MAPS.carpathians;
  const elapsed = (Date.now() - demoStartTs) / 1000;
  const half = cfg.sizeM / 2;

  const mapInfo: WtMapInfo = {
    valid: true,
    map_min: [-half, -half],
    map_max: [half, half],
    grid_steps: cfg.gridSteps,
    grid_zero: [-half, half],
    map_generation: 9001
  };

  const headingRad = (cfg.playerStart.headingDeg * Math.PI) / 180;
  const rawObj: Record<string, unknown>[] = [
    {
      type: 'ground_model',
      icon: 'Player',
      color: '#ffffff',
      x: cfg.playerStart.x,
      y: cfg.playerStart.y,
      dx: Math.sin(headingRad),
      dy: -Math.cos(headingRad)
    },
    { type: 'ground_model', icon: 'MediumTank', color: '#174dff', x: 0.34, y: 0.62, blink: 0 },
    { type: 'ground_model', icon: 'LightTank', color: '#38f300', x: 0.45, y: 0.48, blink: 0 },
    { type: 'ground_model', icon: 'HeavyTank', color: '#174dff', x: 0.38, y: 0.76, blink: 0 },
    { type: 'capture_zone', icon: 'capture_zone', color: '#174dff', x: 0.36, y: 0.35 },
    { type: 'capture_zone', icon: 'capture_zone', color: '#ffffff', x: 0.52, y: 0.50 },
    { type: 'capture_zone', icon: 'capture_zone', color: '#fa0c00', x: 0.69, y: 0.64 },
    {
      type: 'ground_model',
      icon: 'HeavyTank',
      color: '#fa0c00',
      x: 0.63 + 0.012 * Math.sin(elapsed * 0.25),
      y: 0.34 + 0.008 * Math.cos(elapsed * 0.2),
      blink: 1
    },
    {
      type: 'ground_model',
      icon: 'MediumTank',
      color: '#fa0c00',
      x: 0.74,
      y: 0.54 + 0.02 * Math.sin(elapsed * 0.18),
      blink: 1
    },
    { type: 'ground_model', icon: 'TankDestroyer', color: '#fa0c00', x: 0.56, y: 0.26, blink: 2 }
  ];

  if (demoPing && Date.now() < demoPing.expiresAt) {
    rawObj.push({
      type: 'point',
      icon: 'SquadTarget',
      color: '#f5d000',
      x: demoPing.x,
      y: demoPing.y,
      blink: 2
    });
  }

  return {
    status: 'DEMO_MODE',
    mode: 'demo',
    demoMapId: cfg.id,
    demoMapName: cfg.name,
    wtReachable: false,
    inMatch: true,
    updatedAt: Date.now(),
    mapGeneration: 9001,
    mapInfo,
    gridBounds: null,
    mapSignature: `demo_${cfg.id}`,
    mapWidthM: cfg.sizeM,
    mapHeightM: cfg.sizeM,
    objects: classifier(rawObj, cfg.sizeM, cfg.sizeM),
    indicatorVehicleRaw: 'germ_sturmmorser_sturmtiger',
    detectedVehicleId: 'sturmtiger',
    rawDump: { mapInfo, mapObj: rawObj, indicators: { valid: true, type: 'germ_sturmmorser_sturmtiger' } }
  };
}
