// Pruebas automatizadas en TypeScript nativo (node --test test_arty.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import fs from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';

import { getVehicleById, matchVehicleFromIndicator } from './vehicles.ts';
import { computeAzimuth, solveBallisticSolution } from './ballistics.ts';
import { classifyMapObjects, computeGridBounds, gridCodeToNorm, parseChatGridPings } from './telemetry.ts';
import { buildTerrainProfile } from './terrain.ts';
import { createArtyServer } from './server.ts';

test('Balística Sturmtiger: compensa Δz positivo subiendo mira y resuelve arco bajo + arco alto', () => {
  const sturm = getVehicleById('sturmtiger');
  // A 1500 m, Sturmtiger (+85° máx) tiene tanto arco bajo (~9°) como arco alto (~78°)
  const flat = solveBallisticSolution({ vehicle: sturm, horizontalDistM: 1500, deltaZM: 0 });
  const uphill = solveBallisticSolution({ vehicle: sturm, horizontalDistM: 1500, deltaZM: 45 });

  assert.equal(flat.inRange, true);
  assert.ok(flat.lowArc, 'Debe existir solución de arco bajo');
  assert.ok(flat.highArc, 'Sturmtiger (+85°) debe tener solución de arco alto a 1500 m');
  assert.ok(uphill.lowArc && uphill.lowArc.sightDistM > flat.lowArc.sightDistM, 'Blanco más alto exige mayor mira');
  assert.ok(flat.highArc.elevationDeg > 45, 'Arco alto debe superar 45°');
  assert.ok(flat.highArc.timeOfFlightS > flat.lowArc.timeOfFlightS, 'Arco alto tarda más en volar');
});

test('Balística Petard y detección de bloqueo por colina intermedia', () => {
  const petard = getVehicleById('churchill_petard');
  const near = solveBallisticSolution({ vehicle: petard, horizontalDistM: 90, deltaZM: 0 });
  const far = solveBallisticSolution({ vehicle: petard, horizontalDistM: 600, deltaZM: 0 });
  assert.equal(near.inRange, true);
  assert.equal(far.inRange, false);

  // Loma de 140 m bloquea arco bajo del Sturmtiger a 1500 m, pero el arco alto pasa sobrado
  const sturm = getVehicleById('sturmtiger');
  const profile = buildTerrainProfile({
    from: { x: 0.2, y: 0.7 },
    to: { x: 0.6, y: 0.3 },
    horizontalDistM: 1500,
    mode: 'live',
    manualDeltaZM: 0,
    manualRidgeHeightM: 140,
    manualRidgePos: 0.5
  });
  const blockedSol = solveBallisticSolution({
    vehicle: sturm,
    horizontalDistM: 1500,
    deltaZM: profile.deltaZM,
    terrainProfile: profile.samples
  });
  assert.ok(blockedSol.lowArc?.terrainBlocked, 'Arco bajo debe detectar colisión contra loma de 140 m');
  assert.equal(blockedSol.highArc?.terrainBlocked, false, 'Arco alto debe pasar por encima de la loma');
});

test('Clasificación de /map_obj.json: jugador, aliados, escuadrón, scouteados y pings amarillos', () => {
  const raw = [
    { type: 'ground_model', icon: 'Player', color: '#ffffff', x: 0.2, y: 0.8, dx: 1, dy: 0 },
    { type: 'ground_model', icon: 'MediumTank', color: '#174dff', x: 0.3, y: 0.7, blink: 0 },
    { type: 'ground_model', icon: 'LightTank', color: '#38f300', x: 0.35, y: 0.65, blink: 0 },
    { type: 'ground_model', icon: 'HeavyTank', color: '#fa0c00', x: 0.6, y: 0.4, blink: 1 },
    { type: 'point', icon: 'SquadTarget', color: '#f5d000', x: 0.55, y: 0.45, blink: 2 },
    { type: 'capture_zone', icon: 'capture_zone', color: '#fa0c00', x: 0.5, y: 0.5 }
  ];

  const cls = classifyMapObjects(raw, 2000, 2000);
  assert.ok(cls.player);
  assert.equal(cls.player.headingDeg, 90);
  assert.equal(cls.allies.length, 2);
  assert.equal(cls.allies.some((a) => a.isSquad), true);
  assert.equal(cls.scoutedEnemies.length, 1);
  assert.equal(cls.scoutedEnemies[0].distM, 1131);
  assert.equal(cls.pingsAndMarkers.length, 1);
  assert.equal(cls.pingsAndMarkers[0].isSquadStyle, true);
  assert.equal(computeAzimuth(0, -100).compass, 'N');
  assert.equal(matchVehicleFromIndicator('germ_sturmmorser_sturmtiger'), 'sturmtiger');
  assert.equal(matchVehicleFromIndicator('tankModels/germ_pzkpfw_Maus'), 'maus_75');
  assert.equal(matchVehicleFromIndicator('tankModels/ussr_bmp_3'), 'bmp3_bmd4');
});

test('Grilla real War Thunder (4096 m / zona tanques 1500 m), colores reales y pings por /gamechat', () => {
  const info = {
    valid: true,
    map_min: [0, 0] as [number, number],
    map_max: [4096, 4096] as [number, number],
    grid_size: [1500, 1500] as [number, number],
    grid_steps: [200, 200] as [number, number],
    grid_zero: [1338.85, 2729.35] as [number, number]
  };
  const gb = computeGridBounds(info);
  assert.ok(gb);
  assert.ok(gb.left > 0.32 && gb.left < 0.34);
  assert.ok(gb.top > 0.33 && gb.top < 0.34);
  assert.equal(gb.cols, 8);

  const d5 = gridCodeToNorm('D5', gb);
  assert.ok(d5 && d5.x > 0.5 && d5.y > 0.45);

  const chatPings = parseChatGridPings([{ id: 12, msg: '¡Atención al cuadrante designado! [D5]' }], gb);
  assert.equal(chatPings.length, 1);
  assert.equal(chatPings[0].icon, 'Chat [D5]');

  const cls = classifyMapObjects([
    { type: 'ground_model', icon: 'IFV', color: '#17FEFF', 'color[]': [23, 254, 255], x: 0.40, y: 0.52 },
    { type: 'ground_model', icon: 'SPAA', color: '#67D756', 'color[]': [103, 215, 86], x: 0.48, y: 0.48 },
    { type: 'capture_zone', icon: 'capture_zone', color: '#17FEFF', x: 0.37, y: 0.51, zone_label: 'A' }
  ], 4096, 4096);
  assert.equal(cls.allies.length, 2);
  assert.equal(cls.allies[0].unitClass, 'VCI / IFV');
  assert.equal(cls.captureZones[0].zoneLabel, 'A');
});

test('Stripping de todos los .ts del navegador no deja imports de ../types.ts', () => {
  for (const file of ['public/canvas.ts', 'public/ui_helpers.ts', 'public/app.ts']) {
    const js = stripTypeScriptTypes(fs.readFileSync(file, 'utf8'));
    assert.ok(js.length > 500, `${file} debe producir JS`);
    assert.equal(js.includes('../types.ts'), false, `${file} no debe conservar import type ../types.ts`);
  }
});

test('Loopback HTTP completo: servidor TS + proxy 8111 simulado + stripping de app.ts + /api/solve', async () => {
  const mockWt = http.createServer((req, res) => {
    if (req.url?.startsWith('/map_info.json')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ valid: true, map_min: [-1000, -1000], map_max: [1000, 1000], grid_steps: [200, 200], map_generation: 7 }));
    }
    if (req.url?.startsWith('/map_obj.json')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify([
        { type: 'ground_model', icon: 'Player', color: '#ffffff', x: 0.25, y: 0.75, dx: 0.7, dy: -0.7 },
        { type: 'ground_model', icon: 'HeavyTank', color: '#fa0c00', x: 0.60, y: 0.40, blink: 1 }
      ]));
    }
    if (req.url?.startsWith('/indicators')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ valid: true, type: 'germ_sturmmorser_sturmtiger' }));
    }
    res.writeHead(200, { 'Content-Type': 'image/svg+xml' });
    res.end('<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>');
  });

  await new Promise<void>((r) => mockWt.listen(0, '127.0.0.1', r));
  const wtPort = (mockWt.address() as { port: number }).port;

  const app = createArtyServer({ port: 0, host: '127.0.0.1', wtBaseUrl: `http://127.0.0.1:${wtPort}`, pollMs: 60 });
  const { port } = await app.start();

  try {
    await new Promise((r) => setTimeout(r, 150));

    const stRes = await fetch(`http://127.0.0.1:${port}/api/state`);
    assert.equal(stRes.status, 200);
    const st = (await stRes.json()) as { status: string; detectedVehicleId: string; objects: { scoutedEnemies: unknown[] } };
    assert.equal(st.status, 'CONNECTED_BATTLE');
    assert.equal(st.detectedVehicleId, 'sturmtiger');
    assert.equal(st.objects.scoutedEnemies.length, 1);

    const appJsRes = await fetch(`http://127.0.0.1:${port}/app.ts`);
    assert.equal(appJsRes.status, 200);
    assert.match(appJsRes.headers.get('content-type') || '', /javascript/);
    const appJs = await appJsRes.text();
    assert.doesNotMatch(appJs, /interface ApiStateResponse/);

    const solveRes = await fetch(`http://127.0.0.1:${port}/api/solve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ vehicleId: 'sturmtiger', to: { x: 0.6, y: 0.4 }, manualDeltaZM: 20 })
    });
    assert.equal(solveRes.status, 200);
    const sol = (await solveRes.json()) as { azimuthDeg: number; solution: { inRange: boolean; lowArc: { sightDistM: number } } };
    assert.equal(sol.solution.inRange, true);
    assert.ok(sol.solution.lowArc.sightDistM > 900);
    assert.equal(sol.azimuthDeg, 45);
  } finally {
    await app.close();
    await new Promise<void>((r) => mockWt.close(() => r()));
  }
});
