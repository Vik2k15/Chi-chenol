// Renderizado del mapa táctico interactivo y el perfil lateral de trayectoria/terreno (TypeScript puro).
import type {
  BallisticSolution,
  ClassifiedMapObjects,
  GridBounds,
  MapNote,
  NormPoint,
  TerrainProfile
} from '../types.ts';

export interface MapViewState {
  zoom: number;
  panX: number;
  panY: number;
}

export interface MapDrawInput {
  ctx: CanvasRenderingContext2D;
  width: number;
  height: number;
  mapImg: HTMLImageElement | null;
  view: MapViewState;
  mapWidthM: number;
  mapHeightM: number;
  gridBounds: GridBounds | null;
  objects: ClassifiedMapObjects;
  origin: NormPoint | null;
  target: NormPoint | null;
  selectedEnemyId: string | null;
  showAllies: boolean;
  showRings: boolean;
  maxRangeM: number;
  mapNotes: MapNote[];
  solution: BallisticSolution | null;
  azimuthDeg: number | null;
}

export function normToCanvas(nx: number, ny: number, size: number, view: MapViewState): { px: number; py: number } {
  const cx = size * 0.5;
  const cy = size * 0.5;
  return {
    px: (nx * size - cx) * view.zoom + cx + view.panX,
    py: (ny * size - cy) * view.zoom + cy + view.panY
  };
}

export function canvasToNorm(px: number, py: number, size: number, view: MapViewState): NormPoint {
  const cx = size * 0.5;
  const cy = size * 0.5;
  const x = ((px - cx - view.panX) / view.zoom + cx) / size;
  const y = ((py - cy - view.panY) / view.zoom + cy) / size;
  return { x: Math.max(0, Math.min(1, x)), y: Math.max(0, Math.min(1, y)) };
}

export function drawTacticalMap(input: MapDrawInput): void {
  const { ctx, width, height, mapImg, view, mapWidthM, mapHeightM, objects, origin, target } = input;
  const size = Math.min(width, height);
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = '#0d1210';
  ctx.fillRect(0, 0, width, height);

  // Fondo del mapa real (/api/map.img)
  const tl = normToCanvas(0, 0, size, view);
  const br = normToCanvas(1, 1, size, view);
  const drawW = br.px - tl.px;
  const drawH = br.py - tl.py;

  if (mapImg && mapImg.complete && mapImg.naturalWidth > 0) {
    ctx.drawImage(mapImg, tl.px, tl.py, drawW, drawH);
  }

  // Grilla oficial de War Thunder (A..H, 1..8) alineada con grid_zero y grid_steps
  if (input.gridBounds) {
    const gb = input.gridBounds;
    ctx.save();
    ctx.strokeStyle = 'rgba(240, 248, 242, 0.24)';
    ctx.lineWidth = 1;
    ctx.font = 'bold 11px ui-monospace, Consolas, monospace';
    ctx.fillStyle = 'rgba(255, 255, 255, 0.8)';
    for (let c = 0; c <= gb.cols; c++) {
      const nx = gb.left + c * gb.stepX;
      const a = normToCanvas(nx, gb.top, size, view);
      const b = normToCanvas(nx, gb.top + gb.rows * gb.stepY, size, view);
      ctx.beginPath(); ctx.moveTo(a.px, a.py); ctx.lineTo(b.px, b.py); ctx.stroke();
      if (c < gb.cols) {
        const mid = normToCanvas(nx + gb.stepX * 0.5, gb.top, size, view);
        ctx.fillText(String(c + 1), mid.px - 3, Math.max(14, a.py + 13));
      }
    }
    for (let r = 0; r <= gb.rows; r++) {
      const ny = gb.top + r * gb.stepY;
      const a = normToCanvas(gb.left, ny, size, view);
      const b = normToCanvas(gb.left + gb.cols * gb.stepX, ny, size, view);
      ctx.beginPath(); ctx.moveTo(a.px, a.py); ctx.lineTo(b.px, b.py); ctx.stroke();
      if (r < gb.rows) {
        const mid = normToCanvas(gb.left, ny + gb.stepY * 0.5, size, view);
        ctx.fillText(String.fromCharCode(65 + r), Math.max(4, a.px + 4), mid.py + 4);
      }
    }
    ctx.restore();
  }

  // Anillos de distancia desde el origen
  if (input.showRings && origin) {
    const o = normToCanvas(origin.x, origin.y, size, view);
    const pxPerM = drawW / Math.max(100, mapWidthM);
    const stepM = input.maxRangeM < 450 ? 50 : mapWidthM > 2600 ? 500 : 250;

    ctx.save();
    ctx.font = '11px ui-monospace, Consolas, monospace';
    ctx.textAlign = 'center';
    for (let rM = stepM; rM <= Math.min(mapWidthM * 1.1, input.maxRangeM + stepM); rM += stepM) {
      const rPx = rM * pxPerM;
      ctx.beginPath();
      ctx.arc(o.px, o.py, rPx, 0, Math.PI * 2);
      ctx.strokeStyle = 'rgba(230, 240, 232, 0.16)';
      ctx.lineWidth = 1;
      ctx.stroke();
      ctx.fillStyle = 'rgba(230, 240, 232, 0.55)';
      ctx.fillText(`${rM}m`, o.px, o.py - rPx - 3);
    }

    if (input.maxRangeM > 0) {
      ctx.beginPath();
      ctx.arc(o.px, o.py, input.maxRangeM * pxPerM, 0, Math.PI * 2);
      ctx.setLineDash([6, 4]);
      ctx.strokeStyle = 'rgba(245, 158, 11, 0.65)';
      ctx.lineWidth = 1.5;
      ctx.stroke();
      ctx.setLineDash([]);
    }
    ctx.restore();
  }

  // Zonas de captura (con letra real A/B/C)
  for (const cap of objects.captureZones) {
    const p = normToCanvas(cap.x, cap.y, size, view);
    ctx.save();
    ctx.translate(p.px, p.py);
    ctx.rotate(Math.PI / 4);
    ctx.strokeStyle = cap.side === 'enemy' ? '#f87171' : cap.side === 'ally' ? '#38bdf8' : '#e5e7eb';
    ctx.fillStyle = 'rgba(15, 20, 18, 0.78)';
    ctx.lineWidth = 2;
    ctx.fillRect(-8, -8, 16, 16);
    ctx.strokeRect(-8, -8, 16, 16);
    ctx.restore();
    if (cap.zoneLabel) {
      ctx.font = 'bold 11px ui-monospace, Consolas, monospace';
      ctx.fillStyle = '#ffffff';
      ctx.textAlign = 'center';
      ctx.fillText(cap.zoneLabel, p.px, p.py + 4);
      ctx.textAlign = 'start';
    }
  }

  // Cotas guardadas por el usuario
  for (const note of input.mapNotes) {
    const p = normToCanvas(note.x, note.y, size, view);
    ctx.fillStyle = '#a7f3d0';
    ctx.fillRect(p.px - 3, p.py - 3, 6, 6);
    ctx.font = '10px ui-monospace, Consolas, monospace';
    ctx.fillStyle = '#d1fae5';
    ctx.fillText(`${note.label} (${note.z}m)`, p.px + 6, p.py + 3);
  }

  // Aliados
  if (input.showAllies) {
    for (const al of objects.allies) {
      const p = normToCanvas(al.x, al.y, size, view);
      ctx.beginPath();
      ctx.arc(p.px, p.py, al.isSquad ? 5.5 : 4.2, 0, Math.PI * 2);
      ctx.fillStyle = al.isSquad ? '#4ade80' : '#3b82f6';
      ctx.fill();
      ctx.strokeStyle = '#090d0b';
      ctx.lineWidth = 1.4;
      ctx.stroke();
    }
  }

  // Pings de mapa / puntero de escuadrón
  const pulse = 0.55 + 0.45 * Math.sin(Date.now() * 0.008);
  for (const ping of objects.pingsAndMarkers) {
    const p = normToCanvas(ping.x, ping.y, size, view);
    ctx.save();
    ctx.strokeStyle = `rgba(250, 204, 21, ${0.4 + 0.55 * pulse})`;
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.moveTo(p.px, p.py - 11);
    ctx.lineTo(p.px + 8, p.py + 4);
    ctx.lineTo(p.px, p.py);
    ctx.lineTo(p.px - 8, p.py + 4);
    ctx.closePath();
    ctx.fillStyle = 'rgba(250, 204, 21, 0.35)';
    ctx.fill();
    ctx.stroke();
    ctx.restore();
  }

  // Enemigos scouteados
  for (const en of objects.scoutedEnemies) {
    const p = normToCanvas(en.x, en.y, size, view);
    const isSel = en.id === input.selectedEnemyId;
    ctx.save();
    if (en.blink > 0 || isSel) {
      ctx.beginPath();
      ctx.arc(p.px, p.py, 10 + pulse * 4, 0, Math.PI * 2);
      ctx.strokeStyle = isSel ? '#fbbf24' : `rgba(248, 113, 113, ${0.3 + 0.5 * pulse})`;
      ctx.lineWidth = isSel ? 2 : 1.3;
      ctx.stroke();
    }
    ctx.fillStyle = '#ef4444';
    ctx.strokeStyle = '#111';
    ctx.lineWidth = 1.5;
    ctx.fillRect(p.px - 5, p.py - 5, 10, 10);
    ctx.strokeRect(p.px - 5, p.py - 5, 10, 10);
    if (typeof en.distM === 'number') {
      ctx.font = 'bold 10px ui-monospace, Consolas, monospace';
      ctx.fillStyle = '#fecaca';
      ctx.fillText(`${en.distM}m`, p.px + 8, p.py - 6);
    }
    ctx.restore();
  }

  // Línea de disparo origen -> objetivo
  if (origin && target) {
    const o = normToCanvas(origin.x, origin.y, size, view);
    const t = normToCanvas(target.x, target.y, size, view);
    const blocked = Boolean(input.solution?.lowArc?.terrainBlocked && !input.solution?.highArc);

    ctx.save();
    ctx.beginPath();
    ctx.moveTo(o.px, o.py);
    ctx.lineTo(t.px, t.py);
    ctx.strokeStyle = blocked ? '#f87171' : '#f59e0b';
    ctx.lineWidth = 2.2;
    ctx.setLineDash([7, 4]);
    ctx.stroke();
    ctx.setLineDash([]);

    // Retícula en el blanco
    ctx.strokeStyle = '#fbbf24';
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.arc(t.px, t.py, 11, 0, Math.PI * 2);
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(t.px - 16, t.py); ctx.lineTo(t.px - 6, t.py);
    ctx.moveTo(t.px + 6, t.py); ctx.lineTo(t.px + 16, t.py);
    ctx.moveTo(t.px, t.py - 16); ctx.lineTo(t.px, t.py - 6);
    ctx.moveTo(t.px, t.py + 6); ctx.lineTo(t.px, t.py + 16);
    ctx.stroke();

    if (input.solution) {
      const sightTxt = input.solution.lowArc ? `MIRA ${input.solution.lowArc.sightDistM}m` : 'FUERA ALCANCE';
      const label = `${sightTxt}${input.azimuthDeg !== null ? ` · ${input.azimuthDeg}°` : ''}`;
      ctx.font = 'bold 12px ui-monospace, Consolas, monospace';
      const tw = ctx.measureText(label).width + 12;
      const lx = Math.min(width - tw - 6, t.px + 14);
      const ly = Math.max(22, t.py - 14);
      ctx.fillStyle = 'rgba(12, 16, 14, 0.9)'; ctx.fillRect(lx, ly - 14, tw, 20);
      ctx.strokeStyle = '#f59e0b'; ctx.lineWidth = 1; ctx.strokeRect(lx, ly - 14, tw, 20);
      ctx.fillStyle = '#fde68a'; ctx.fillText(label, lx + 6, ly);
    }
    ctx.restore();
  }

  if (origin) {
    const p = normToCanvas(origin.x, origin.y, size, view);
    ctx.save();
    ctx.translate(p.px, p.py);
    ctx.rotate(((typeof origin.headingDeg === 'number' ? origin.headingDeg : 0) * Math.PI) / 180);
    ctx.beginPath();
    ctx.moveTo(0, -10); ctx.lineTo(7, 8); ctx.lineTo(0, 4); ctx.lineTo(-7, 8);
    ctx.closePath();
    ctx.fillStyle = '#ffffff'; ctx.fill();
    ctx.strokeStyle = '#090d0b'; ctx.lineWidth = 1.6; ctx.stroke();
    ctx.restore();
  }
}

export function drawProfileCanvas(
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  terrain: TerrainProfile | null,
  solution: BallisticSolution | null
): void {
  ctx.clearRect(0, 0, width, height);
  const padL = 42;
  const padR = 16;
  const padT = 16;
  const padB = 24;
  const plotW = width - padL - padR;
  const plotH = height - padT - padB;

  if (!terrain || !solution) {
    ctx.fillStyle = '#7e9487';
    ctx.font = '12px ui-monospace, Consolas, monospace';
    ctx.fillText('Marcá un punto en el mapa para ver el perfil de elevación y la parábola del disparo.', 18, height * 0.5);
    return;
  }

  const maxX = Math.max(10, solution.horizontalDistM);
  let minY = 0;
  let maxY = 20;

  for (const s of terrain.samples) {
    if (s.relY < minY) minY = s.relY;
    if (s.relY > maxY) maxY = s.relY;
  }
  const lowPts = solution.lowArc?.trajectory || [];
  const highPts = solution.highArc?.trajectory || [];
  for (const p of [...lowPts, ...highPts]) {
    if (p.y < minY) minY = p.y;
    if (p.y > maxY) maxY = p.y;
  }
  minY -= 8;
  maxY = Math.max(maxY + 12, minY + 30);

  const sx = (x: number) => padL + (x / maxX) * plotW;
  const sy = (y: number) => padT + plotH - ((y - minY) / (maxY - minY)) * plotH;

  // Grilla de referencia
  ctx.strokeStyle = 'rgba(140, 165, 150, 0.16)';
  ctx.lineWidth = 1;
  ctx.font = '10px ui-monospace, Consolas, monospace';
  ctx.fillStyle = '#8da396';
  for (let i = 0; i <= 4; i++) {
    const yy = padT + (plotH * i) / 4;
    const valY = Math.round(maxY - ((maxY - minY) * i) / 4);
    ctx.beginPath();
    ctx.moveTo(padL, yy);
    ctx.lineTo(padL + plotW, yy);
    ctx.stroke();
    ctx.fillText(`${valY}m`, 4, yy + 3);
  }

  // Línea de horizonte del tirador (y = 0)
  ctx.beginPath();
  ctx.setLineDash([4, 4]);
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.22)';
  ctx.moveTo(padL, sy(0));
  ctx.lineTo(padL + plotW, sy(0));
  ctx.stroke();
  ctx.setLineDash([]);

  // Silueta del terreno
  ctx.beginPath();
  ctx.moveTo(sx(0), padT + plotH);
  for (const s of terrain.samples) ctx.lineTo(sx(s.x), sy(s.relY));
  ctx.lineTo(sx(maxX), padT + plotH);
  ctx.closePath();
  ctx.fillStyle = 'rgba(72, 114, 86, 0.35)';
  ctx.fill();
  ctx.strokeStyle = '#5f9470';
  ctx.lineWidth = 1.6;
  ctx.stroke();

  // Arco alto (cyan punteado)
  if (highPts.length > 1) {
    ctx.beginPath();
    highPts.forEach((p, i) => (i === 0 ? ctx.moveTo(sx(p.x), sy(p.y)) : ctx.lineTo(sx(p.x), sy(p.y))));
    ctx.strokeStyle = solution.highArc?.terrainBlocked ? '#f87171' : '#38bdf8';
    ctx.lineWidth = 1.6;
    ctx.setLineDash([5, 3]);
    ctx.stroke();
    ctx.setLineDash([]);
  }

  // Arco bajo (ámbar o rojo si está bloqueado)
  if (lowPts.length > 1) {
    ctx.beginPath();
    lowPts.forEach((p, i) => (i === 0 ? ctx.moveTo(sx(p.x), sy(p.y)) : ctx.lineTo(sx(p.x), sy(p.y))));
    ctx.strokeStyle = solution.lowArc?.terrainBlocked ? '#ef4444' : '#f59e0b';
    ctx.lineWidth = 2.4;
    ctx.stroke();
  }

  // Marca de obstáculo si choca contra loma
  if (solution.lowArc?.terrainBlocked && solution.lowArc.obstacleAtM !== null) {
    const ox = sx(solution.lowArc.obstacleAtM);
    const sample = terrain.samples.reduce((best, s) =>
      Math.abs(s.x - solution.lowArc!.obstacleAtM!) < Math.abs(best.x - solution.lowArc!.obstacleAtM!) ? s : best
    );
    const oy = sy(sample.relY);
    ctx.fillStyle = '#ef4444';
    ctx.font = 'bold 11px ui-monospace, Consolas, monospace';
    ctx.fillText(`✕ BLOQUEO ${solution.lowArc.obstacleAtM}m`, Math.min(width - 135, ox + 6), Math.max(22, oy - 6));
  }

  // Etiquetas de distancia en eje X
  ctx.fillStyle = '#8da396';
  ctx.font = '10px ui-monospace, Consolas, monospace';
  ctx.fillText('0 m (Vos)', padL, height - 6);
  ctx.fillText(`${Math.round(maxX / 2)} m`, padL + plotW * 0.47, height - 6);
  ctx.fillText(`${Math.round(maxX)} m (Blanco)`, Math.max(padL + 100, padL + plotW - 92), height - 6);
}
