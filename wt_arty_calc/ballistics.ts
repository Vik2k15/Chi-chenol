// Motor balístico numérico (RK4) en TypeScript puro para proyectiles de alta caída y cohetes.
// Resuelve impacto exacto por cruce continuo de cota objetivo (y = Δz en descenso): sin saltos ni cortes.
import type {
  ArcSolution,
  BallisticOverrides,
  BallisticParams,
  BallisticSolution,
  TerrainSample,
  TrajectoryPoint,
  VehiclePreset
} from './types.ts';

const GRAVITY = 9.81;
const AIR_DENSITY = 1.225;
const DEG2RAD = Math.PI / 180;
const RAD2DEG = 180 / Math.PI;

export function resolveBallisticParams(
  vehicle: VehiclePreset,
  overrides: BallisticOverrides = {}
): BallisticParams {
  const vScale = clampNum(overrides.velocityScale ?? 1, 0.5, 1.8);
  const dragScale = clampNum(overrides.dragScale ?? 1, 0.2, 2.5);
  const v0 = Math.max(15, Number(overrides.v0 ?? vehicle.v0) * vScale);
  const vBurnTarget = Math.max(v0, Number(overrides.vBurnTarget ?? vehicle.vBurnTarget ?? v0) * vScale);
  const burnTime = clampNum(overrides.burnTime ?? vehicle.burnTime ?? 0, 0, 5);
  const massKg = Math.max(1, Number(overrides.massKg ?? vehicle.massKg ?? 35));
  const caliberM = clampNum(overrides.caliberM ?? vehicle.caliberM ?? 0.15, 0.02, 0.6);
  const dragCd = clampNum(overrides.dragCd ?? vehicle.dragCd ?? 0.36, 0.05, 1.5) * dragScale;
  const minElevDeg = clampNum(overrides.minElevDeg ?? vehicle.minElevDeg ?? -10, -25, 45);
  const maxElevDeg = clampNum(overrides.maxElevDeg ?? vehicle.maxElevDeg ?? 85, 5, 88);

  const area = Math.PI * (caliberM * 0.5) ** 2;
  const dragK = (0.5 * AIR_DENSITY * dragCd * area) / massKg;
  const thrustAccel = burnTime > 0.01 && vBurnTarget > v0 ? (vBurnTarget - v0) / burnTime : 0;

  return { v0, vBurnTarget, burnTime, thrustAccel, massKg, caliberM, dragCd, dragK, minElevDeg, maxElevDeg };
}

interface SimOptions {
  dt?: number;
  maxTime?: number;
  targetY?: number;
  samplePoints?: boolean;
}

interface SimResult {
  hitTargetY: { x: number; y: number; t: number } | null;
  flatRangeX: number;
  apexM: number;
  impactAngleDeg: number;
  points: TrajectoryPoint[] | null;
}

export function simulateTrajectory(params: BallisticParams, angleDeg: number, options: SimOptions = {}): SimResult {
  const dt = options.dt ?? 0.025;
  const maxTime = options.maxTime ?? 95;
  const targetY = options.targetY ?? 0;
  const samplePoints = Boolean(options.samplePoints);

  const rad = angleDeg * DEG2RAD;
  let x = 0;
  let y = 0;
  let vx = params.v0 * Math.cos(rad);
  let vy = params.v0 * Math.sin(rad);
  let t = 0;
  let apexM = 0;

  const points: TrajectoryPoint[] | null = samplePoints ? [{ x: 0, y: 0, t: 0 }] : null;
  let hitTargetY: { x: number; y: number; t: number } | null = null;
  let flatRangeX = 0;
  let impactVx = vx;
  let impactVy = vy;

  const deriv = (svx: number, svy: number, st: number, stepDt: number) => {
    const speed = Math.hypot(svx, svy);
    const dragFactor = params.dragK * speed;
    let ax = -dragFactor * svx;
    let ay = -GRAVITY - dragFactor * svy;
    if (params.thrustAccel > 0 && params.burnTime > 0 && st < params.burnTime && speed > 0.001) {
      const burnFrac = Math.max(0, Math.min(1, (params.burnTime - st) / stepDt));
      ax += params.thrustAccel * burnFrac * (svx / speed);
      ay += params.thrustAccel * burnFrac * (svy / speed);
    }
    return { ax, ay };
  };

  const stopFloorY = Math.min(0, targetY) - 20;

  while (t < maxTime) {
    const prev = { x, y, vx, vy, t };
    const k1 = deriv(vx, vy, t, dt);
    const k2 = deriv(vx + 0.5 * dt * k1.ax, vy + 0.5 * dt * k1.ay, t + 0.5 * dt, dt);
    const k3 = deriv(vx + 0.5 * dt * k2.ax, vy + 0.5 * dt * k2.ay, t + 0.5 * dt, dt);
    const k4 = deriv(vx + dt * k3.ax, vy + dt * k3.ay, t + dt, dt);

    x += (dt / 6) * (vx + 2 * (vx + 0.5 * dt * k1.ax) + 2 * (vx + 0.5 * dt * k2.ax) + (vx + dt * k3.ax));
    y += (dt / 6) * (vy + 2 * (vy + 0.5 * dt * k1.ay) + 2 * (vy + 0.5 * dt * k2.ay) + (vy + dt * k3.ay));
    vx += (dt / 6) * (k1.ax + 2 * k2.ax + 2 * k3.ax + k4.ax);
    vy += (dt / 6) * (k1.ay + 2 * k2.ay + 2 * k3.ay + k4.ay);
    t += dt;

    if (y > apexM) apexM = y;

    // Intersección con plano horizontal del tirador (y = 0 en descenso)
    if (prev.y >= 0 && y < 0 && t > dt * 1.5 && flatRangeX === 0) {
      const frac = prev.y / (prev.y - y);
      flatRangeX = prev.x + frac * (x - prev.x);
    }

    if (points && (x - points[points.length - 1].x >= 12 || Math.abs(y - points[points.length - 1].y) >= 8)) {
      points.push({ x, y, t });
    }

    // Cruce con cota del blanco (targetY) en fase descendente o tiro rasante hacia abajo
    const crossedDown = prev.y >= targetY && y <= targetY && prev.y > y && (vy <= 0 || targetY < 0);
    if (crossedDown && (t > dt * 1.5 || targetY < -0.5)) {
      const frac = (prev.y - targetY) / (prev.y - y);
      const hitX = prev.x + frac * (x - prev.x);
      const hitT = prev.t + frac * dt;
      impactVx = prev.vx + frac * (vx - prev.vx);
      impactVy = prev.vy + frac * (vy - prev.vy);
      hitTargetY = { x: hitX, y: targetY, t: hitT };
      if (points) points.push({ x: hitX, y: targetY, t: hitT });
      break;
    }

    if (y < stopFloorY && vy < 0) break;
    if (vx <= 0.1) break;
  }

  return {
    hitTargetY,
    flatRangeX,
    apexM,
    impactAngleDeg: Math.abs(Math.atan2(impactVy, Math.max(0.01, impactVx)) * RAD2DEG),
    points
  };
}

export function elevationToSightDistance(params: BallisticParams, angleDeg: number): number {
  if (angleDeg <= 0) return 0;
  return simulateTrajectory(params, angleDeg, { dt: 0.02, targetY: 0 }).flatRangeX;
}

export interface SolveInput {
  vehicle: VehiclePreset;
  overrides?: BallisticOverrides;
  horizontalDistM: number;
  deltaZM?: number;
  terrainProfile?: TerrainSample[] | null;
}

export function solveBallisticSolution({
  vehicle,
  overrides = {},
  horizontalDistM,
  deltaZM = 0,
  terrainProfile = null
}: SolveInput): BallisticSolution {
  const params = resolveBallisticParams(vehicle, overrides);
  const dist = Math.max(1, Number(horizontalDistM) || 1);
  const dz = Number(deltaZM) || 0;

  const minA = params.minElevDeg;
  const maxA = params.maxElevDeg;
  const samples: Array<{ angle: number; xHit: number; err: number }> = [];
  let maxRangeFlatM = 0;

  for (let a = minA; a <= maxA + 0.001; a += 1.0) {
    const angle = Math.min(a, maxA);
    const sim = simulateTrajectory(params, angle, { dt: 0.035, targetY: dz });
    if (sim.flatRangeX > maxRangeFlatM) maxRangeFlatM = sim.flatRangeX;
    const xHit = sim.hitTargetY ? sim.hitTargetY.x : -1;
    samples.push({ angle, xHit, err: xHit - dist });
  }

  // Detectar intervalos donde xHit(angle) cruza dist (subiendo = arco bajo, bajando = arco alto)
  const brackets: Array<[number, number, number]> = [];
  for (let i = 0; i < samples.length - 1; i++) {
    const s0 = samples[i];
    const s1 = samples[i + 1];
    if (s0.xHit < 0 && s1.xHit < 0) continue;
    if ((s0.err <= 0 && s1.err >= 0) || (s0.err >= 0 && s1.err <= 0)) {
      brackets.push([s0.angle, s1.angle, s0.err]);
    }
  }

  const refineAngle = (lo: number, hi: number, errLo: number): number => {
    let a = lo;
    let b = hi;
    let ea = errLo;
    for (let iter = 0; iter < 24; iter++) {
      const mid = (a + b) * 0.5;
      const sim = simulateTrajectory(params, mid, { dt: 0.02, targetY: dz });
      const em = (sim.hitTargetY ? sim.hitTargetY.x : -1) - dist;
      if (Math.abs(em) < 0.15) return mid;
      if ((ea <= 0 && em <= 0) || (ea >= 0 && em >= 0)) {
        a = mid;
        ea = em;
      } else {
        b = mid;
      }
    }
    return (a + b) * 0.5;
  };

  const buildArc = (angleDeg: number): ArcSolution | null => {
    const sim = simulateTrajectory(params, angleDeg, { dt: 0.02, targetY: dz, samplePoints: true });
    if (!sim.hitTargetY || Math.abs(sim.hitTargetY.x - dist) > Math.max(5, dist * 0.015)) return null;

    const sightDistM = elevationToSightDistance(params, angleDeg);
    const clearance = evaluateTerrainClearance(sim.points, terrainProfile, dz);

    return {
      reachable: true,
      elevationDeg: round(angleDeg, 2),
      elevationMils: Math.round(angleDeg * (6400 / 360)),
      sightDistM: Math.round(sightDistM),
      sightDeltaM: Math.round(sightDistM - dist),
      timeOfFlightS: round(sim.hitTargetY.t, 2),
      apexM: round(sim.apexM, 1),
      impactAngleDeg: round(sim.impactAngleDeg, 1),
      terrainBlocked: clearance.blocked,
      clearanceMinM: round(clearance.minClearanceM, 1),
      obstacleAtM: clearance.blocked && clearance.obstacleAtM !== null ? Math.round(clearance.obstacleAtM) : null,
      trajectory: downsamplePoints(sim.points, 70)
    };
  };

  let lowArc: ArcSolution | null = null;
  let highArc: ArcSolution | null = null;

  if (brackets.length >= 1) {
    lowArc = buildArc(refineAngle(brackets[0][0], brackets[0][1], brackets[0][2]));
  }
  if (brackets.length >= 2) {
    const last = brackets[brackets.length - 1];
    highArc = buildArc(refineAngle(last[0], last[1], last[2]));
  }

  // Alcance máximo real en terreno plano (Δz = 0)
  for (const probeA of [Math.min(maxA, 12), Math.min(maxA, 25), Math.min(maxA, 38), Math.min(maxA, 44)]) {
    if (probeA <= Math.max(0, minA)) continue;
    const s = simulateTrajectory(params, probeA, { dt: 0.03, targetY: 0 });
    if (s.flatRangeX > maxRangeFlatM) maxRangeFlatM = s.flatRangeX;
  }

  return {
    horizontalDistM: Math.round(dist),
    slantDistM: Math.round(Math.hypot(dist, dz)),
    deltaZM: round(dz, 1),
    maxRangeFlatM: Math.round(maxRangeFlatM),
    inRange: Boolean(lowArc || highArc),
    lowArc,
    highArc,
    paramsUsed: {
      v0: round(params.v0, 1),
      vBurnTarget: round(params.vBurnTarget, 1),
      burnTime: params.burnTime,
      minElevDeg: params.minElevDeg,
      maxElevDeg: params.maxElevDeg
    }
  };
}

function evaluateTerrainClearance(
  trajPoints: TrajectoryPoint[] | null,
  terrainProfile: TerrainSample[] | null,
  targetDz: number
): { blocked: boolean; minClearanceM: number; obstacleAtM: number | null } {
  if (!trajPoints || trajPoints.length < 3 || !terrainProfile || terrainProfile.length < 2) {
    return { blocked: false, minClearanceM: 999, obstacleAtM: null };
  }
  const totalDist = trajPoints[trajPoints.length - 1].x;
  const margin = Math.min(18, totalDist * 0.06);
  let minClearanceM = Infinity;
  let blocked = false;
  let obstacleAtM: number | null = null;

  for (const pt of trajPoints) {
    if (pt.x < margin || pt.x > totalDist - margin) continue;
    const terrainY = sampleProfileY(terrainProfile, pt.x, targetDz, totalDist);
    const clearance = pt.y - terrainY;
    if (clearance < minClearanceM) minClearanceM = clearance;
    if (clearance < 0.8 && !blocked) {
      blocked = true;
      obstacleAtM = pt.x;
    }
  }

  return { blocked, minClearanceM: Number.isFinite(minClearanceM) ? minClearanceM : 0, obstacleAtM };
}

function sampleProfileY(profile: TerrainSample[], x: number, fallbackEndY: number, totalDist: number): number {
  if (!profile.length) return (x / Math.max(1, totalDist)) * fallbackEndY;
  if (x <= profile[0].x) return profile[0].relY;
  const last = profile[profile.length - 1];
  if (x >= last.x) return last.relY;
  for (let i = 0; i < profile.length - 1; i++) {
    const a = profile[i];
    const b = profile[i + 1];
    if (x >= a.x && x <= b.x) {
      const f = (x - a.x) / Math.max(0.001, b.x - a.x);
      return a.relY + f * (b.relY - a.relY);
    }
  }
  return last.relY;
}

function downsamplePoints(points: TrajectoryPoint[] | null, maxCount: number): TrajectoryPoint[] {
  if (!points) return [];
  if (points.length <= maxCount) return points.map((p) => ({ x: round(p.x, 1), y: round(p.y, 1) }));
  const out: TrajectoryPoint[] = [];
  const step = (points.length - 1) / (maxCount - 1);
  for (let i = 0; i < maxCount; i++) {
    const p = points[Math.round(i * step)];
    out.push({ x: round(p.x, 1), y: round(p.y, 1) });
  }
  return out;
}

export function computeAzimuth(dx: number, dy: number): { azimuthDeg: number; compass: string } {
  const deg = ((Math.atan2(dx, -dy) * RAD2DEG) + 360) % 360;
  const dirs = ['N', 'NNE', 'NE', 'ENE', 'E', 'ESE', 'SE', 'SSE', 'S', 'SSO', 'SO', 'OSO', 'O', 'ONO', 'NO', 'NNO'];
  return { azimuthDeg: round(deg, 1), compass: dirs[Math.round(deg / 22.5) % 16] };
}

function clampNum(v: unknown, lo: number, hi: number): number {
  const n = Number(v);
  if (!Number.isFinite(n)) return lo;
  return Math.max(lo, Math.min(hi, n));
}

function round(v: number, dec: number): number {
  const f = 10 ** dec;
  return Math.round(v * f) / f;
}
