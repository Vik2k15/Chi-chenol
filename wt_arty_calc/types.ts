// Tipos compartidos del proyecto (backend Node TS nativo + frontend TS).

export type VehicleCategory = 'rocket_mortar' | 'mortar' | 'howitzer' | 'rocket_mlrs' | 'custom';

export interface VehiclePreset {
  id: string;
  name: string;
  shortName: string;
  nation: string;
  weapon: string;
  category: VehicleCategory;
  v0: number;
  vBurnTarget: number;
  burnTime: number;
  massKg: number;
  caliberM: number;
  dragCd: number;
  minElevDeg: number;
  maxElevDeg: number;
  maxSightM: number;
  matchPatterns: string[];
  notes: string;
}

export interface BallisticOverrides {
  velocityScale?: number;
  dragScale?: number;
  v0?: number;
  vBurnTarget?: number;
  burnTime?: number;
  massKg?: number;
  caliberM?: number;
  dragCd?: number;
  minElevDeg?: number;
  maxElevDeg?: number;
}

export interface BallisticParams {
  v0: number;
  vBurnTarget: number;
  burnTime: number;
  thrustAccel: number;
  massKg: number;
  caliberM: number;
  dragCd: number;
  dragK: number;
  minElevDeg: number;
  maxElevDeg: number;
}

export interface TrajectoryPoint {
  x: number;
  y: number;
  t?: number;
}

export interface ArcSolution {
  reachable: boolean;
  elevationDeg: number;
  elevationMils: number;
  sightDistM: number;
  sightDeltaM: number;
  timeOfFlightS: number;
  apexM: number;
  impactAngleDeg: number;
  terrainBlocked: boolean;
  clearanceMinM: number;
  obstacleAtM: number | null;
  trajectory: TrajectoryPoint[];
}

export interface BallisticSolution {
  horizontalDistM: number;
  slantDistM: number;
  deltaZM: number;
  maxRangeFlatM: number;
  inRange: boolean;
  lowArc: ArcSolution | null;
  highArc: ArcSolution | null;
  paramsUsed: {
    v0: number;
    vBurnTarget: number;
    burnTime: number;
    minElevDeg: number;
    maxElevDeg: number;
  };
}

export interface TerrainSample {
  x: number;
  absZ: number;
  relY: number;
}

export interface TerrainProfile {
  source: string;
  hasRealTerrain: boolean;
  zStart: number;
  zEnd: number;
  deltaZM: number;
  samples: TerrainSample[];
}

export interface HeightmapMeta {
  id: string;
  name: string;
  width: number;
  height: number;
  minZ: number;
  maxZ: number;
  mapSignature: string | null;
}

export interface HeightmapFile extends HeightmapMeta {
  mapMin?: [number, number];
  mapMax?: [number, number];
  grid: number[];
}

export interface MapNote {
  id: string;
  label: string;
  x: number;
  y: number;
  z: number;
}

export interface NormPoint {
  x: number;
  y: number;
  headingDeg?: number | null;
}

export interface PlayerObject {
  id: 'player';
  x: number;
  y: number;
  dx: number;
  dy: number;
  headingDeg: number | null;
  color: string;
  icon: string;
}

export interface UnitObject {
  id: string;
  x: number;
  y: number;
  color: string;
  icon: string;
  unitClass: string;
  type: string;
  blink: number;
  isAir: boolean;
  isSquad: boolean;
  isScouted: boolean;
  distM?: number;
  azimuthDeg?: number;
}

export interface CaptureZoneObject {
  id: string;
  x: number;
  y: number;
  color: string;
  icon: string;
  side: 'enemy' | 'ally' | 'neutral';
  zoneLabel?: string;
}

export interface GridBounds {
  left: number;
  top: number;
  width: number;
  height: number;
  stepX: number;
  stepY: number;
  cols: number;
  rows: number;
}

export interface PingMarkerObject {
  id: string;
  x: number;
  y: number;
  color: string;
  icon: string;
  type: string;
  blink: number;
  isSquadStyle: boolean;
}

export interface AirfieldObject {
  id: string;
  sx: number;
  sy: number;
  ex: number;
  ey: number;
  color: string;
}

export interface ClassifiedMapObjects {
  player: PlayerObject | null;
  allies: UnitObject[];
  scoutedEnemies: UnitObject[];
  captureZones: CaptureZoneObject[];
  pingsAndMarkers: PingMarkerObject[];
  airfields: AirfieldObject[];
  rawCount: number;
}

export interface WtMapInfo {
  valid?: boolean;
  map_min?: [number, number];
  map_max?: [number, number];
  grid_size?: [number, number];
  grid_steps?: [number, number];
  grid_zero?: [number, number];
  map_generation?: number;
}

export interface TelemetrySnapshot {
  status: 'CONNECTED_BATTLE' | 'HANGAR_OR_LOADING' | 'WT_OFFLINE' | 'DEMO_MODE';
  mode: 'live' | 'demo';
  demoMapId?: string;
  demoMapName?: string;
  wtReachable: boolean;
  inMatch: boolean;
  updatedAt: number;
  mapGeneration?: number;
  mapInfo: WtMapInfo | null;
  gridBounds: GridBounds | null;
  mapSignature: string;
  mapWidthM: number;
  mapHeightM: number;
  objects: ClassifiedMapObjects;
  indicatorVehicleRaw: string | null;
  detectedVehicleId: string | null;
  rawDump?: {
    mapInfo: WtMapInfo | null;
    mapObj: unknown[];
    indicators: Record<string, unknown> | null;
    gameChat?: unknown[];
  };
}
