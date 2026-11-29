"use client";

import * as React from "react";

type Vector = [number, number, number];
type Ring = [height: number, radiusX: number, radiusZ: number];
type Color = [number, number, number];
type CubeSurface = "front" | "side" | "top";
type Face = { vertices: Vector[]; color: Color; surface?: CubeSurface };
export type AgentRole = "main" | "planner" | "worker";

const width = 124;
const height = 168;
const groundY = 145;
const towerBase = 9;
const plannerTowerTop = 141;
const silverBlue: Color = [70, 156, 222];
const coreBlue: Color = [29, 71, 109];
const camera: Vector = [0.64, 0.43, 0.64];
const light: Vector = [-0.24, 0.83, 0.5];

function project([x, y, z]: Vector): [number, number] {
  return [width / 2 + (x - z) * 0.71, groundY + (x + z) * 0.31 - y * 0.9];
}

function dot([x, y, z]: Vector, [a, b, c]: Vector) {
  return x * a + y * b + z * c;
}

function faceLighting([a, b, c]: Vector[]) {
  const u = b.map((value, index) => value - a[index]);
  const v = c.map((value, index) => value - a[index]);
  const normal: Vector = [
    u[1] * v[2] - u[2] * v[1],
    u[2] * v[0] - u[0] * v[2],
    u[0] * v[1] - u[1] * v[0],
  ];
  const length = Math.hypot(...normal);
  if (length === 0 || dot(normal, camera) <= 0) return null;
  return 0.61 + 0.55 * Math.max(0, dot(normal, light) / length);
}

function loft(faces: Face[], x: number, z: number, rings: Ring[], sides: number, color: Color, rotation = Math.PI / 8, cube = false) {
  const vertices = rings.map(([y, rx, rz]) => Array.from({ length: sides }, (_, index): Vector => {
    const angle = index * 2 * Math.PI / sides + rotation;
    return [x + Math.cos(angle) * rx, y, z + Math.sin(angle) * rz];
  }));
  vertices.slice(1).forEach((top, ring) => {
    const bottom = vertices[ring];
    top.forEach((point, side) => {
      const next = (side + 1) % sides;
      faces.push({
        vertices: [bottom[side], point, top[next], bottom[next]],
        color,
        surface: cube ? (side === 0 ? "front" : "side") : undefined,
      });
    });
  });
  faces.push({ vertices: vertices[vertices.length - 1].slice().reverse(), color, surface: cube ? "top" : undefined });
}

function buildPlannerTower(faces: Face[]) {
  const tiers = [
    { x: 0, z: 0, low: towerBase, high: 33, radius: 18 },
    { x: -1, z: 1, low: 33, high: 56, radius: 15 },
    { x: -2, z: 0, low: 56, high: 76, radius: 12 },
    { x: -1, z: -1, low: 76, high: 93, radius: 9 },
    { x: 0, z: -1, low: 93, high: 108, radius: 6.5 },
    { x: 0, z: -1, low: 108, high: 122, radius: 3.8 },
  ];
  tiers.forEach(({ x, z, low, high, radius }, index) => {
    const color: Color = index % 2 ? [61, 169, 222] : silverBlue;
    loft(faces, x, z, [[low, radius, radius * 0.83], [high, radius * 0.94, radius * 0.77]], 8, color);
  });
  loft(faces, 0, -1, [[122, 2, 2], [plannerTowerTop, 0.6, 0.6]], 8, [154, 219, 246]);
}

function buildCoreCube(faces: Face[], central: boolean) {
  const sideLength = central ? 43 : 30;
  const cornerRadius = sideLength / Math.SQRT2;
  loft(faces, 0, 0, [
    [towerBase, cornerRadius, cornerRadius],
    [towerBase + sideLength, cornerRadius, cornerRadius],
  ], 4, coreBlue, Math.PI / 4, true);
}

function drawInnerCore(context: CanvasRenderingContext2D) {
  const x = 0.49;
  const y = 0.52;
  const glow = context.createRadialGradient(x, y, 0, x, y, 0.43);
  glow.addColorStop(0, "#d9fdff");
  glow.addColorStop(0.16, "#39dcffda");
  glow.addColorStop(0.47, "#119ada67");
  glow.addColorStop(1, "#1d80df00");
  context.fillStyle = glow;
  context.fillRect(0.06, 0.06, 0.88, 0.88);

  for (let index = 0; index < 14; index++) {
    const angle = index * Math.PI / 7;
    const reach = 0.29 + (index % 3) * 0.038;
    const tipX = x + Math.cos(angle) * reach;
    const tipY = y + Math.sin(angle) * reach;
    context.strokeStyle = index % 3 === 0 ? "#bafaff" : "#52e5ffa5";
    context.lineWidth = 0.009;
    context.beginPath();
    context.moveTo(x, y);
    context.quadraticCurveTo(x + Math.cos(angle - 0.53) * 0.23, y + Math.sin(angle - 0.53) * 0.23, tipX, tipY);
    context.stroke();
    context.fillStyle = "#c9faff";
    context.fillRect(tipX - 0.013, tipY - 0.013, 0.026, 0.026);
  }

  context.beginPath();
  context.arc(x, y, 0.041, 0, Math.PI * 2);
  context.fillStyle = "#ecffff";
  context.fill();
}

function drawCubeSurface(context: CanvasRenderingContext2D, points: [number, number][], surface: CubeSurface) {
  const top = surface === "top";
  const shaded = surface === "side";
  const [origin, horizontal, vertical] = top
    ? [points[0], points[1], points[3]]
    : [points[1], points[2], points[0]];
  context.save();
  context.transform(horizontal[0] - origin[0], horizontal[1] - origin[1],
    vertical[0] - origin[0], vertical[1] - origin[1], origin[0], origin[1]);

  const glass = context.createLinearGradient(0, 0, 1, 1);
  glass.addColorStop(0, top ? "#468ec9" : shaded ? "#285f9c" : "#4083b6");
  glass.addColorStop(0.55, top ? "#14365d" : "#071c43");
  glass.addColorStop(1, top ? "#469dce" : shaded ? "#104c80" : "#1a639a");
  context.fillStyle = glass;
  context.fillRect(0.015, 0.015, 0.97, 0.97);

  const gridSize = 8;
  const spacing = 0.106;
  for (let column = 0; column < gridSize; column++) {
    const x = 0.095 + column * spacing;
    context.fillStyle = shaded ? "#63bce03b" : "#bcecff4d";
    context.fillRect(x - 0.012, 0.078, 0.009, 0.844);
    for (let row = 0; row < gridSize; row++) {
      const y = 0.095 + row * spacing;
      const pattern = (column * 13 + row * 17 + column * row * 7 + (top ? 3 : 0)) % 19;
      context.fillStyle = pattern < 3 ? "#c8faff" : pattern < 8 ? "#71daf1a6" : "#3488b460";
      context.fillRect(x, y, 0.049, top || shaded ? 0.027 : 0.019);
    }
  }

  if (surface === "front") drawInnerCore(context);
  context.fillStyle = shaded ? "#77c6e9d4" : "#b1f2ffe2";
  context.fillRect(0.025, 0.03, 0.95, 0.025);
  context.fillRect(0.025, 0.945, 0.95, 0.025);
  context.fillRect(0.026, 0.03, 0.023, 0.94);
  context.fillRect(0.951, 0.03, 0.023, 0.94);
  context.restore();
}

function drawWorkerSphere(context: CanvasRenderingContext2D) {
  const [x, y] = project([0, 24, 0]);
  const sphere = context.createRadialGradient(x - 8, y - 11, 0, x + 2, y + 3, 26);
  sphere.addColorStop(0, "#d9fcff");
  sphere.addColorStop(0.19, "#6edaff");
  sphere.addColorStop(0.48, "#279dcc");
  sphere.addColorStop(0.8, "#2279aa");
  sphere.addColorStop(1, "#28578a");
  context.beginPath();
  context.arc(x, y, 22, 0, 2 * Math.PI);
  context.fillStyle = sphere;
  context.fill();
}

function drawModel(canvas: HTMLCanvasElement, role: AgentRole, central: boolean, selected: boolean) {
  const context = canvas.getContext("2d");
  if (!context) return;
  const scale = canvas.width / width;
  context.setTransform(scale, 0, 0, scale, 0, 0);
  context.clearRect(0, 0, width, height);
  if (role === "worker") {
    drawWorkerSphere(context);
    return;
  }

  context.save();
  context.translate(width / 2 + 2, groundY + 4);
  context.scale(1, 0.41);
  const shadow = context.createRadialGradient(0, 0, 5, 0, 0, 37);
  shadow.addColorStop(0, "rgba(32, 67, 106, .30)");
  shadow.addColorStop(1, "rgba(32, 67, 106, 0)");
  context.fillStyle = shadow;
  context.fillRect(-37, -37, 74, 74);
  context.restore();

  const faces: Face[] = [];
  const radius = role === "main" && central ? 31 : 28;
  loft(faces, 0, 0, [[0, radius, radius], [4, radius, radius], [7, radius - 2, radius - 2]], 20, [49, 93, 143]);
  loft(faces, 0, 0, [[7, radius - 2, radius - 2], [8.5, radius - 2, radius - 2]], 20,
    selected ? [69, 188, 236] : [107, 147, 185]);
  if (role === "main") buildCoreCube(faces, central);
  else buildPlannerTower(faces);

  const visibleFaces = faces.flatMap(({ vertices, color, surface }) => {
    const lighting = faceLighting(vertices);
    return lighting === null ? [] : [{
      points: vertices.map(project),
      surface,
      depth: vertices.reduce((total, point) => total + dot(point, camera), 0) / vertices.length,
      color: `rgb(${color.map((channel) => Math.min(255, Math.round(channel * lighting))).join(" ")})`,
    }];
  }).sort((a, b) => a.depth - b.depth);

  visibleFaces.forEach(({ points, color, surface }) => {
    context.beginPath();
    points.forEach(([x, y], index) => {
      if (index === 0) context.moveTo(x, y);
      else context.lineTo(x, y);
    });
    context.closePath();
    context.fillStyle = color;
    context.strokeStyle = color;
    context.lineWidth = 0.45;
    context.fill();
    context.stroke();
    if (surface) drawCubeSurface(context, points, surface);
  });
}

export function AgentModel({ role, central, selected }: { role: AgentRole; central: boolean; selected: boolean }) {
  const ref = React.useRef<HTMLCanvasElement>(null);
  React.useEffect(() => {
    if (ref.current) drawModel(ref.current, role, central, selected);
  }, [role, central, selected]);
  return <canvas ref={ref} width={width * 3} height={height * 3} aria-hidden="true"
    className="pointer-events-none absolute left-0 top-0 h-[168px] w-[124px]" />;
}
