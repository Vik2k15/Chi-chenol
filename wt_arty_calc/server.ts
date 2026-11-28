// Servidor HTTP en TypeScript nativo (Node 26, cero dependencias, cero node_modules).
// Sirve la UI TypeScript (stripeando tipos al vuelo con node:module) y proxy solo-lectura de 127.0.0.1:8111.

import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { exec } from 'node:child_process';
import { stripTypeScriptTypes } from 'node:module';
import { fileURLToPath } from 'node:url';

import { VEHICLES, getVehicleById } from './vehicles.ts';
import { solveBallisticSolution, computeAzimuth } from './ballistics.ts';
import {
  reloadHeightmaps,
  listHeightmaps,
  buildTerrainProfile,
  sampleDemoTerrainZ,
  loadCustomNotes,
  saveCustomNote,
  deleteCustomNote
} from './terrain.ts';
import { TelemetryBridge, DEMO_MAPS } from './telemetry.ts';
import type { BallisticOverrides, NormPoint } from './types.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const PUBLIC_DIR = path.join(__dirname, 'public');

const MIME_TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.ts': 'application/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png'
};

export interface ServerOptions {
  port?: number;
  host?: string;
  wtBaseUrl?: string;
  startPolling?: boolean;
  pollMs?: number;
}

export function createArtyServer(options: ServerOptions = {}) {
  const port = Number(options.port ?? process.env.PORT ?? 8125);
  const host = options.host ?? '0.0.0.0';
  const wtBaseUrl = options.wtBaseUrl ?? 'http://127.0.0.1:8111';
  const telemetry = new TelemetryBridge(wtBaseUrl);
  reloadHeightmaps();

  if (options.startPolling !== false) telemetry.start(options.pollMs ?? 250);

  const server = http.createServer(async (req, res) => {
    try {
      const url = new URL(req.url || '/', `http://${req.headers.host || '127.0.0.1'}`);
      const pathname = url.pathname;

      if (pathname === '/api/state' && req.method === 'GET') {
        const snap = telemetry.getSnapshot();
        const notes = loadCustomNotes()[snap.mapSignature] || [];
        return sendJson(res, 200, {
          ...snap,
          rawDump: undefined,
          heightmaps: listHeightmaps(),
          demoMaps: Object.values(DEMO_MAPS),
          mapNotes: notes
        });
      }

      if (pathname === '/api/raw' && req.method === 'GET') {
        const snap = telemetry.getSnapshot();
        return sendJson(res, 200, {
          status: snap.status,
          mapSignature: snap.mapSignature,
          rawDump: snap.rawDump
        });
      }

      if (pathname === '/api/vehicles' && req.method === 'GET') {
        return sendJson(res, 200, { vehicles: VEHICLES });
      }

      if (pathname === '/api/mode' && req.method === 'POST') {
        const body = await readJsonBody(req);
        telemetry.setMode(body.mode as 'live' | 'demo', body.demoMapId as string | undefined);
        return sendJson(res, 200, { ok: true, mode: telemetry.mode, demoMapId: telemetry.demoMapId });
      }

      if (pathname === '/api/demo/ping' && req.method === 'POST') {
        const body = await readJsonBody(req);
        telemetry.triggerDemoPing(Number(body.x), Number(body.y));
        return sendJson(res, 200, { ok: true });
      }

      if (pathname === '/api/heightmaps/reload' && req.method === 'POST') {
        return sendJson(res, 200, { heightmaps: reloadHeightmaps() });
      }

      if (pathname === '/api/notes' && req.method === 'POST') {
        const body = await readJsonBody(req);
        const snap = telemetry.getSnapshot();
        const sig = String(body.mapSignature || snap.mapSignature || 'unknown');
        return sendJson(res, 200, { ok: true, mapNotes: saveCustomNote(sig, body) });
      }

      if (pathname === '/api/notes' && req.method === 'DELETE') {
        const body = await readJsonBody(req);
        const snap = telemetry.getSnapshot();
        const sig = String(body.mapSignature || snap.mapSignature || 'unknown');
        return sendJson(res, 200, { ok: true, mapNotes: deleteCustomNote(sig, String(body.noteId || '')) });
      }

      if (pathname === '/api/solve' && req.method === 'POST') {
        const body = await readJsonBody(req);
        const snap = telemetry.getSnapshot();
        const vehicle = getVehicleById(body.vehicleId as string | undefined);
        const mapW = Number(body.mapWidthM || snap.mapWidthM || 2000);
        const mapH = Number(body.mapHeightM || snap.mapHeightM || 2000);

        const from = (body.from as NormPoint | undefined) || snap.objects.player || { x: 0.5, y: 0.5 };
        const to = body.to as NormPoint | undefined;
        if (!to || !Number.isFinite(Number(to.x)) || !Number.isFinite(Number(to.y))) {
          return sendJson(res, 400, { error: 'Falta coordenada objetivo (to.x, to.y)' });
        }

        const dxM = (Number(to.x) - Number(from.x)) * mapW;
        const dyM = (Number(to.y) - Number(from.y)) * mapH;
        const horizontalDistM = Math.max(1, Math.hypot(dxM, dyM));
        const { azimuthDeg, compass } = computeAzimuth(dxM, dyM);

        let relativeBearingDeg: number | null = null;
        if (typeof from.headingDeg === 'number' && Number.isFinite(from.headingDeg)) {
          relativeBearingDeg = Math.round((((azimuthDeg - from.headingDeg) + 540) % 360) - 180);
        }

        const terrain = buildTerrainProfile({
          from: { x: Number(from.x), y: Number(from.y) },
          to: { x: Number(to.x), y: Number(to.y) },
          horizontalDistM,
          mode: snap.mode,
          demoMapId: snap.demoMapId || telemetry.demoMapId,
          heightmapId: (body.heightmapId as string | null) || null,
          manualDeltaZM: Number(body.manualDeltaZM || 0),
          manualRidgeHeightM: Number(body.manualRidgeHeightM || 0),
          manualRidgePos: Number(body.manualRidgePos ?? 0.5)
        });

        const solution = solveBallisticSolution({
          vehicle,
          overrides: (body.overrides as BallisticOverrides) || {},
          horizontalDistM,
          deltaZM: terrain.deltaZM,
          terrainProfile: terrain.samples
        });

        return sendJson(res, 200, {
          vehicle: { id: vehicle.id, name: vehicle.name, shortName: vehicle.shortName, weapon: vehicle.weapon },
          from,
          to,
          azimuthDeg,
          compass,
          relativeBearingDeg,
          terrain,
          solution
        });
      }

      if (pathname === '/api/map.img' && req.method === 'GET') {
        const snap = telemetry.getSnapshot();
        if (snap.mode === 'demo') {
          res.writeHead(200, { 'Content-Type': 'image/svg+xml', 'Cache-Control': 'no-store' });
          return res.end(renderDemoMapSvg(snap.demoMapId || 'carpathians', snap.mapWidthM));
        }
        try {
          const upstream = await fetch(`${wtBaseUrl}/map.img?gen=${snap.mapGeneration || 0}`, {
            signal: AbortSignal.timeout(1500)
          });
          if (!upstream.ok) throw new Error(`HTTP ${upstream.status}`);
          const buf = Buffer.from(await upstream.arrayBuffer());
          res.writeHead(200, {
            'Content-Type': upstream.headers.get('content-type') || 'image/jpeg',
            'Cache-Control': 'no-store'
          });
          return res.end(buf);
        } catch {
          res.writeHead(200, { 'Content-Type': 'image/svg+xml', 'Cache-Control': 'no-store' });
          return res.end(renderOfflineMapSvg());
        }
      }

      // Archivos estáticos de /public (con strip automático de TypeScript para .ts del navegador)
      const safeRel = pathname === '/' ? 'index.html' : pathname.replace(/^\/+/, '');
      const fullPath = path.resolve(PUBLIC_DIR, safeRel);
      if (!fullPath.startsWith(PUBLIC_DIR) || !fs.existsSync(fullPath) || fs.statSync(fullPath).isDirectory()) {
        return sendJson(res, 404, { error: 'Not found' });
      }
      const ext = path.extname(fullPath);
      if (ext === '.ts') {
        const tsSource = fs.readFileSync(fullPath, 'utf8');
        const jsOut = stripTypeScriptTypes(tsSource);
        res.writeHead(200, { 'Content-Type': MIME_TYPES['.ts'], 'Cache-Control': 'no-store' });
        return res.end(jsOut);
      }
      res.writeHead(200, { 'Content-Type': MIME_TYPES[ext] || 'application/octet-stream', 'Cache-Control': 'no-store' });
      fs.createReadStream(fullPath).pipe(res);
    } catch (err) {
      sendJson(res, 500, { error: err instanceof Error ? err.message : 'Internal error' });
    }
  });

  return {
    server,
    telemetry,
    start: () =>
      new Promise<{ port: number; host: string }>((resolve) => {
        server.listen(port, host, () => {
          const addr = server.address();
          const boundPort = typeof addr === 'object' && addr ? addr.port : port;
          resolve({ port: boundPort, host });
        });
      }),
    close: () =>
      new Promise<void>((resolve) => {
        telemetry.stop();
        server.close(() => resolve());
      })
  };
}

function sendJson(res: http.ServerResponse, code: number, data: unknown): void {
  res.writeHead(code, { 'Content-Type': 'application/json; charset=utf-8', 'Cache-Control': 'no-store' });
  res.end(JSON.stringify(data));
}

function readJsonBody(req: http.IncomingMessage): Promise<Record<string, unknown>> {
  return new Promise((resolve, reject) => {
    let raw = '';
    req.on('data', (chunk: Buffer) => {
      raw += chunk.toString('utf8');
      if (raw.length > 128 * 1024) reject(new Error('Payload too large'));
    });
    req.on('end', () => {
      if (!raw.trim()) return resolve({});
      try {
        resolve(JSON.parse(raw) as Record<string, unknown>);
      } catch {
        reject(new Error('Invalid JSON'));
      }
    });
    req.on('error', reject);
  });
}

function renderDemoMapSvg(demoMapId: string, sizeM: number): string {
  const cells = 28;
  const cellPx = 560 / cells;
  let rects = '';
  for (let iy = 0; iy < cells; iy++) {
    for (let ix = 0; ix < cells; ix++) {
      const z = sampleDemoTerrainZ(demoMapId, (ix + 0.5) / cells, (iy + 0.5) / cells);
      const t = Math.max(0, Math.min(1, z / 80));
      const r = Math.round(32 + t * 62);
      const g = Math.round(46 + t * 54);
      const b = Math.round(35 + t * 24);
      rects += `<rect x="${(ix * cellPx).toFixed(1)}" y="${(iy * cellPx).toFixed(1)}" width="${(cellPx + 0.6).toFixed(1)}" height="${(cellPx + 0.6).toFixed(1)}" fill="rgb(${r},${g},${b})"/>`;
    }
  }
  let grid = '';
  const step = 560 / 10;
  for (let i = 1; i < 10; i++) {
    const p = (i * step).toFixed(1);
    grid += `<line x1="${p}" y1="0" x2="${p}" y2="560" stroke="rgba(255,255,255,0.12)" stroke-width="1"/>`;
    grid += `<line x1="0" y1="${p}" x2="560" y2="${p}" stroke="rgba(255,255,255,0.12)" stroke-width="1"/>`;
  }
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 560">${rects}${grid}<text x="14" y="24" fill="rgba(255,255,255,0.58)" font-family="monospace" font-size="12">TOPOGRAFÍA DEMO · ${sizeM}x${sizeM} m</text></svg>`;
}

function renderOfflineMapSvg(): string {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 560"><rect width="560" height="560" fill="#131816"/><path d="M0 140H560M0 280H560M0 420H560M140 0V560M280 0V560M420 0V560" stroke="#22302a" stroke-width="1"/><text x="280" y="266" text-anchor="middle" fill="#8ea398" font-family="sans-serif" font-size="16">Esperando partida en War Thunder (127.0.0.1:8111)</text><text x="280" y="294" text-anchor="middle" fill="#63786d" font-family="sans-serif" font-size="13">Activá "Modo Demo" arriba para probar todos los controles ahora</text></svg>`;
}

function getLanIpv4(): string | null {
  for (const list of Object.values(os.networkInterfaces())) {
    for (const info of list || []) {
      if (info.family === 'IPv4' && !info.internal) return info.address;
    }
  }
  return null;
}

function openBrowser(url: string): void {
  if (process.platform === 'win32') {
    exec(`start "" "${url}"`, { windowsHide: true });
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === path.resolve(fileURLToPath(import.meta.url))) {
  const autoOpen = process.argv.includes('--open');
  const app = createArtyServer();
  app.server.on('error', (err: NodeJS.ErrnoException) => {
    if (err.code === 'EADDRINUSE') {
      console.log('[WT-Arty TS] Ya hay una instancia abierta en http://127.0.0.1:8125.');
      if (autoOpen) openBrowser('http://127.0.0.1:8125');
      process.exit(0);
    }
    console.error('[WT-Arty TS] Error del servidor:', err.message);
    process.exit(1);
  });
  void app.start().then(({ port }) => {
    const localUrl = `http://127.0.0.1:${port}`;
    const lan = getLanIpv4();
    console.log(`[WT-Arty TS] Listo en ${localUrl}`);
    if (lan) console.log(`[WT-Arty TS] Celular/tablet (Wi-Fi): http://${lan}:${port}`);
    console.log('[WT-Arty TS] Telemetria War Thunder: http://127.0.0.1:8111 (solo lectura).');
    if (autoOpen) openBrowser(localUrl);
  });
}
