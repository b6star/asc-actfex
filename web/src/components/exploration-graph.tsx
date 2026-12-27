"use client";
"use no memo";

import * as React from "react";
import {
  Background,
  BackgroundVariant,
  Controls,
  type Edge as RFEdge,
  Handle,
  MarkerType,
  MiniMap,
  type Node as RFNode,
  type NodeProps,
  Panel,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useEdgesState,
  useNodesState,
  useNodesInitialized,
  useReactFlow,
  useViewport,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  Bug,
  CircleDot,
  Compass,
  FileArchive,
  FileSearch,
  Flag,
  FlaskConical,
  Globe2,
  Layers,
  Lightbulb,
  Play,
  Server,
  type LucideIcon,
  Target,
} from "lucide-react";

import { cn } from "@/lib/utils";
import { api } from "@/lib/api";
import { Badge } from "@/components/ui/badge";
import { StatusBadge } from "@/components/status-badge";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { toneClasses, type Tone } from "@/lib/status";
import type { Edge, ExploreKind, TaskNode } from "@/lib/types";

export const relLabel: Record<string, string> = {
  derived_from: "intent chain",
  yields: "yields",
  proves: "proves",
};

export const relColor: Record<string, string> = {
  derived_from: "#6366f1",
  yields: "#f59e0b",
  proves: "#ef4444",
};

type TypeMeta = {
  label: string;
  icon: LucideIcon;
  iconBg: string;
  chip: string;
  hex: string;
};

const typeMeta: Record<ExploreKind, TypeMeta> = {
  task: { label: "Root task", icon: Flag, iconBg: "bg-slate-500", chip: "bg-slate-500/15 text-slate-600 dark:text-slate-300", hex: "#64748b" },
  begin: { label: "Start", icon: Flag, iconBg: "bg-slate-500", chip: "bg-slate-500/15 text-slate-600 dark:text-slate-300", hex: "#64748b" },
  goal: { label: "Goal", icon: Target, iconBg: "bg-emerald-500", chip: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400", hex: "#10b981" },
  hint: { label: "Hint", icon: Lightbulb, iconBg: "bg-violet-500", chip: "bg-violet-500/15 text-violet-600 dark:text-violet-400", hex: "#8b5cf6" },
  intent: { label: "Intent", icon: Compass, iconBg: "bg-blue-500", chip: "bg-blue-500/15 text-blue-600 dark:text-blue-400", hex: "#3b82f6" },
  fact: { label: "Fact", icon: FlaskConical, iconBg: "bg-amber-500", chip: "bg-amber-500/15 text-amber-600 dark:text-amber-400", hex: "#f59e0b" },
  finding: { label: "Vulnerability", icon: Bug, iconBg: "bg-rose-500", chip: "bg-rose-500/15 text-rose-600 dark:text-rose-400", hex: "#f43f5e" },
  digest: { label: "Digest", icon: Layers, iconBg: "bg-teal-500", chip: "bg-teal-500/15 text-teal-600 dark:text-teal-400", hex: "#14b8a6" },
};

// The task root is an origin fact (kind='fact', state='origin'); render it as "Start".
function viewKind(n: TaskNode): ExploreKind {
  return n.type === "fact" && n.state === "origin" ? "begin" : n.type;
}

function prioTone(p: number): Tone {
  return p >= 8 ? "red" : p >= 5 ? "amber" : "slate";
}

const summaryFields: Record<ExploreKind, string[]> = {
  task: ["summary", "description"],
  begin: ["summary", "description"],
  goal: ["text"],
  hint: [],
  intent: ["summary"],
  fact: ["summary"],
  finding: ["name", "summary"],
  digest: ["body"],
};

function parseNodePayload(raw: string): unknown {
  if (!raw.trim()) return undefined;
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

function payloadFields(payload: unknown): Record<string, unknown> {
  return payload && typeof payload === "object" && !Array.isArray(payload)
    ? payload as Record<string, unknown>
    : {};
}

function summaryField(n: TaskNode, fields: Record<string, unknown>): string | undefined {
  return (summaryFields[viewKind(n)] ?? []).find((field) => {
    const value = fields[field];
    return typeof value === "string" && value.trim();
  });
}

function nodeSummary(n: TaskNode, payload = parseNodePayload(n.payload ?? "")): string {
  const fields = payloadFields(payload);
  const field = summaryField(n, fields);
  return field ? String(fields[field]) : typeof payload === "string" ? payload : "";
}

function cardSummary(n: TaskNode): string {
  const kind = viewKind(n);
  const payload = parseNodePayload(n.payload ?? "");
  const fields = payloadFields(payload);
  const source = kind === "begin" && typeof fields.description === "string"
    ? fields.description
    : nodeSummary(n, payload);
  let text = source.trim().replace(/\s+/g, " ");
  if (kind === "begin") text = text.replace(/^(?:Task origin:\s*)?(?:---\s*)?/i, "");
  if (kind === "intent") text = text.replace(/^Serve goal #\d+ by\s+/i, "");
  if (kind !== "digest") {
    // Cards are an overview. Keep the complete wording in the detail sheet.
    text = text.split(/(?<=[.!?])\s+(?=[A-Z])|;\s+|,\s+then\s+/i, 1)[0];
    if (text.length > 115) {
      const end = text.lastIndexOf(" ", 112);
      text = `${text.slice(0, end > 65 ? end : 112).trimEnd()}…`;
    }
  }
  text = text.charAt(0).toUpperCase() + text.slice(1);
  return text;
}

// digestMemberIds reads the fact/intent ids a digest folds from its payload
// (member_ids.{facts,intents}); ids are numbers in JSON, node ids are strings.
function digestMemberIds(n: TaskNode): string[] {
  if (n.type !== "digest" || !n.payload) return [];
  try {
    const p = JSON.parse(n.payload) as {
      member_ids?: { facts?: Array<string | number>; intents?: Array<string | number> };
    };
    return [...(p.member_ids?.facts ?? []), ...(p.member_ids?.intents ?? [])].map(String);
  } catch {
    return [];
  }
}

// collapseDigestGraph contracts each active digest's covered members into the
// digest super-node: the members are dropped from the rendered set and every
// edge touching a member is rewired onto its digest (member→member internal
// edges collapse to a self-loop and are dropped; the resulting edges are
// deduped by src+rel+dst). covers edges are structural and never drawn.
// Superseded digests (no covers edges) are dropped entirely. A graph with no
// active digest passes through unchanged. The full node list is kept by the
// caller so the detail drawer can still resolve a folded member by id.
function collapseDigestGraph(nodes: TaskNode[], edges: Edge[]): { viewNodes: TaskNode[]; viewEdges: Edge[] } {
  const activeDigests = new Set(
    nodes.filter((n) => n.type === "digest" && n.state === "active").map((n) => n.id),
  );
  const memberToDigest = new Map<string, string>();
  for (const e of edges) {
    if (e.rel === "covers" && activeDigests.has(e.src)) memberToDigest.set(e.dst, e.src);
  }
  const viewNodes = nodes.filter((n) =>
    n.type === "digest" ? n.state === "active" : !memberToDigest.has(n.id),
  );
  const remap = (id: string) => memberToDigest.get(id) ?? id;
  const seen = new Set<string>();
  const rewired: Edge[] = [];
  // src+dst of every rewired yields edge, so the inverse derived_from can be dropped.
  const produced = new Set<string>();
  for (const e of edges) {
    if (e.rel === "covers" || e.rel === "spawns") continue;
    const src = remap(e.src);
    const dst = remap(e.dst);
    if (src === dst) continue;
    const key = `${src}\u0000${e.rel}\u0000${dst}`;
    if (seen.has(key)) continue;
    seen.add(key);
    if (e.rel === "yields") produced.add(`${src} ${dst}`);
    rewired.push(src === e.src && dst === e.dst ? e : { ...e, src, dst });
  }
  // yields(A→B) and derived_from(B→A) are inverse relations: a finding is
  // yielded by one intent but derived_from other intents, so the raw graph has
  // no 2-cycle. Folding those distinct intents into one digest collapses both
  // onto the digest↔member pair, leaving a redundant reverse edge the layered
  // layout draws as an overlapping back-edge. Drop each derived_from whose
  // reverse yields exists, keeping the production direction (→member).
  const viewEdges = rewired.filter(
    (e) => !(e.rel === "derived_from" && produced.has(`${e.dst} ${e.src}`)),
  );
  return { viewNodes, viewEdges };
}

// Fold successive completed intent/result pairs. Every original node and edge
// remains in the input and is restored when the segment is opened.
function foldCompletedRuns(nodes: TaskNode[], edges: Edge[], expanded: Set<string>) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const yields = new Map<string, string[]>();
  const links = new Set(edges.map((edge) => `${edge.src}:${edge.dst}`));
  for (const edge of edges) {
    if (edge.rel !== "yields" || byId.get(edge.dst)?.type !== "fact") continue;
    const list = yields.get(edge.src) ?? [];
    list.push(edge.dst);
    yields.set(edge.src, list);
  }
  const pairs = nodes
    .filter((node) => node.type === "intent" && node.state === "done" && yields.get(node.id)?.length === 1)
    .map((node) => ({ intent: node.id, fact: yields.get(node.id)![0] }))
    .sort((a, b) => Number(a.intent) - Number(b.intent));
  const segments = new Map<string, string[]>();
  let run: typeof pairs = [];
  const flush = () => {
    if (run.length >= 3) {
      for (let start = 0; start < run.length; start += 8) {
        const part = run.slice(start, start + 8);
        if (part.length < 2) continue;
        segments.set(`segment-${part[0].intent}-${part[part.length - 1].fact}`,
          part.flatMap((pair) => [pair.intent, pair.fact]));
      }
    }
    run = [];
  };
  for (const pair of pairs) {
    if (run.length && !links.has(`${run[run.length - 1].fact}:${pair.intent}`)) flush();
    run.push(pair);
  }
  flush();
  const folded = new Map<string, string>();
  const segmentNodes: TaskNode[] = [];
  for (const [id, members] of segments) {
    if (expanded.has(id)) continue;
    members.forEach((member) => folded.set(member, id));
    const first = byId.get(members[0])!;
    segmentNodes.push({ ...first, id, type: "digest", state: "active",
      payload: JSON.stringify({ body: `Completed work · ${members.length / 2} steps · #${members[0]}–#${members[members.length - 1]}` }) });
  }
  const visibleNodes = [...nodes.filter((node) => !folded.has(node.id)), ...segmentNodes];
  const seen = new Set<string>();
  const visibleEdges = edges.flatMap((edge) => {
    const src = folded.get(edge.src) ?? edge.src;
    const dst = folded.get(edge.dst) ?? edge.dst;
    const key = `${src}:${edge.rel}:${dst}`;
    if (src === dst || seen.has(key)) return [];
    seen.add(key);
    return [{ ...edge, src, dst }];
  });
  return { viewNodes: visibleNodes, viewEdges: visibleEdges, segments };
}

const COL_W = 360;
const ROW_H = 154;

type ExploreNodeData = { node: TaskNode };
type ExploreRFNode = RFNode<ExploreNodeData, "explore">;

export type ChallengeRecord = {
  id: number;
  kind: "artifact" | "instance" | "resource" | "web_asset" | "attempt" | "evidence" | "fact" | "flag_candidate";
  title: string;
  description: string;
  parent_id?: number;
  asset_record_id?: number;
  web_asset_id?: number;
  metadata: Record<string, string | number | boolean | null | ArtifactMember[]>;
};
type ArtifactMember = { name: string; path: string; sha256: string; bytes: number; source: string };
type ChallengeViewRecord = ChallengeRecord;
type ChallengeRFNode = RFNode<{ record: ChallengeViewRecord }, "challenge">;
type GuideRFNode = RFNode<{ title: string }, "guide">;
const challengeKinds: Record<ChallengeViewRecord["kind"], { label: string; icon: LucideIcon; color: string }> = {
  artifact: { label: "Artifact", icon: FileArchive, color: "#0891b2" },
  instance: { label: "Instance", icon: Server, color: "#2563eb" },
  resource: { label: "Resource", icon: Layers, color: "#7c3aed" },
  web_asset: { label: "Web asset", icon: Globe2, color: "#2563eb" },
  attempt: { label: "Attempt", icon: Play, color: "#d97706" },
  evidence: { label: "Evidence", icon: FileSearch, color: "#eab308" },
  fact: { label: "Challenge fact", icon: FlaskConical, color: "#f59e0b" },
  flag_candidate: { label: "Flag candidate", icon: CircleDot, color: "#db2777" },
};

function artifactName(record: ChallengeViewRecord): string {
  if (record.kind !== "artifact") return record.title;
  if (Array.isArray(record.metadata.members)) return record.title;
  const path = record.metadata.path;
  return typeof path === "string" && path.trim() ? path.split(/[\\/]/).pop() || record.title : record.title;
}

function hexPreview(bytes: Uint8Array): string {
  const lines: string[] = [];
  for (let offset = 0; offset < bytes.length; offset += 16) {
    const chunk = bytes.slice(offset, offset + 16);
    const hex = Array.from(chunk, (byte) => byte.toString(16).padStart(2, "0")).join(" ").padEnd(47);
    const ascii = Array.from(chunk, (byte) => byte >= 32 && byte < 127 ? String.fromCharCode(byte) : ".").join("");
    lines.push(`${offset.toString(16).padStart(8, "0")}  ${hex}  ${ascii}`);
  }
  return lines.join("\n");
}

function pushMap(m: Map<string, string[]>, k: string, v: string) {
  const a = m.get(k);
  if (a) a.push(v);
  else m.set(k, [v]);
}

// computeLayout auto-layers nodes by longest path along edges (cycle-safe DFS
// break + barycenter ordering), so origin → … → finding reads left-to-right.
function computeLayout(
  nodes: TaskNode[],
  edges: Edge[],
): Map<string, { x: number; y: number }> {
  const order = nodes.map((n) => n.id);
  const idset = new Set(order);
  const valid = edges.filter((e) => idset.has(e.src) && idset.has(e.dst));
  const key = (s: string, d: string) => `${s}->${d}`;

  const out = new Map<string, string[]>();
  for (const e of valid) pushMap(out, e.src, e.dst);

  const seen = new Map<string, 0 | 1 | 2>();
  const back = new Set<string>();
  for (const root of order) {
    if ((seen.get(root) ?? 0) !== 0) continue;
    const stack: Array<{ u: string; i: number }> = [{ u: root, i: 0 }];
    seen.set(root, 1);
    while (stack.length) {
      const top = stack[stack.length - 1];
      const nbrs = out.get(top.u) ?? [];
      if (top.i >= nbrs.length) {
        seen.set(top.u, 2);
        stack.pop();
        continue;
      }
      const v = nbrs[top.i++];
      const s = seen.get(v) ?? 0;
      if (s === 1) back.add(key(top.u, v));
      else if (s === 0) {
        seen.set(v, 1);
        stack.push({ u: v, i: 0 });
      }
    }
  }

  const dagSucc = new Map<string, string[]>();
  const indeg = new Map<string, number>(order.map((id) => [id, 0]));
  for (const e of valid) {
    if (back.has(key(e.src, e.dst))) continue;
    pushMap(dagSucc, e.src, e.dst);
    indeg.set(e.dst, (indeg.get(e.dst) ?? 0) + 1);
  }
  const layer = new Map<string, number>(order.map((id) => [id, 0]));
  const queue = order.filter((id) => (indeg.get(id) ?? 0) === 0);
  for (let qi = 0; qi < queue.length; qi++) {
    const u = queue[qi];
    for (const v of dagSucc.get(u) ?? []) {
      layer.set(v, Math.max(layer.get(v) ?? 0, (layer.get(u) ?? 0) + 1));
      const d = (indeg.get(v) ?? 0) - 1;
      indeg.set(v, d);
      if (d === 0) queue.push(v);
    }
  }

  const maxLayer = Math.max(0, ...layer.values());
  const columns: string[][] = Array.from({ length: maxLayer + 1 }, () => []);
  for (const id of order) columns[layer.get(id) ?? 0].push(id);

  const colIndexOf = new Map<string, number>();
  columns.forEach((ids, c) => ids.forEach((id) => colIndexOf.set(id, c)));
  const neighbors = new Map<string, string[]>();
  for (const e of valid) {
    const cs = colIndexOf.get(e.src);
    const cd = colIndexOf.get(e.dst);
    if (cs === undefined || cd === undefined || Math.abs(cs - cd) !== 1) continue;
    pushMap(neighbors, e.src, e.dst);
    pushMap(neighbors, e.dst, e.src);
  }
  const sweep = (dir: 1 | -1) => {
    const start = dir === 1 ? 1 : columns.length - 2;
    const end = dir === 1 ? columns.length : -1;
    for (let c = start; c !== end; c += dir) {
      const ref = c - dir;
      const refIndex = new Map(columns[ref].map((id, i) => [id, i]));
      const scored = columns[c].map((id, i) => {
        const ns = (neighbors.get(id) ?? [])
          .map((nid) => refIndex.get(nid))
          .filter((v): v is number => v !== undefined);
        const bary = ns.length ? ns.reduce((a, b) => a + b, 0) / ns.length : i;
        return { id, bary, i };
      });
      scored.sort((a, b) => a.bary - b.bary || a.i - b.i);
      columns[c] = scored.map((s) => s.id);
    }
  };
  for (let iter = 0; iter < 4; iter++) {
    sweep(1);
    sweep(-1);
  }

  const maxCount = Math.max(1, ...columns.map((c) => c.length));
  const midline = ((maxCount - 1) * ROW_H) / 2;
  const pos = new Map<string, { x: number; y: number }>();
  columns.forEach((ids, c) => {
    const startY = midline - ((ids.length - 1) * ROW_H) / 2;
    ids.forEach((id, i) => pos.set(id, { x: c * COL_W, y: startY + i * ROW_H }));
  });
  return pos;
}

// Dify-style node card.
function ExploreNode({ data, selected }: NodeProps<ExploreRFNode>) {
  const n = data.node;
  const kind = viewKind(n);
  const meta = typeMeta[kind] ?? typeMeta.intent;
  const Icon = meta.icon;
  const showState = n.type === "goal" || n.type === "intent";
  const showPriority = (n.type === "goal" || n.type === "intent") && n.priority > 0;
  const isLive = !n.inherited && n.type === "intent" && n.state === "running";
  const summary = cardSummary(n);

  return (
    <div
      className={cn(
        "w-[240px] cursor-pointer rounded-2xl border-2 transition-colors",
        selected ? "border-blue-500" : isLive ? "border-blue-400/70" : "border-transparent",
      )}
    >
      <div className="group relative rounded-[14px] border border-black/[0.06] bg-white shadow-sm transition-shadow hover:shadow-lg dark:border-white/10 dark:bg-neutral-900">
        <Handle
          type="target"
          position={Position.Left}
          className="!size-2 !border-2 !border-neutral-300 !bg-white opacity-0 transition-opacity group-hover:opacity-100 dark:!border-neutral-600 dark:!bg-neutral-800"
        />
        <div className="flex items-center gap-2 px-3 pt-3 pb-1.5">
          <span className={cn("flex size-6 shrink-0 items-center justify-center rounded-lg shadow-sm", meta.iconBg)}>
            <Icon className="size-3.5 text-white" />
          </span>
          <span className="grow truncate text-[13px] font-semibold text-neutral-700 dark:text-neutral-100">
            {meta.label}
          </span>
          {isLive && (
            <span className="relative flex size-2 shrink-0">
              <span className="absolute inline-flex size-full animate-ping rounded-full bg-blue-400 opacity-70" />
              <span className="relative inline-flex size-2 rounded-full bg-blue-500" />
            </span>
          )}
          {showPriority && (
            <span className={cn("shrink-0 rounded-md px-1.5 py-0.5 text-[10px] font-semibold tabular-nums", toneClasses[prioTone(n.priority)])}>
              P{n.priority}
            </span>
          )}
        </div>
        {summary && (
          <div className="px-3 pb-2">
            <p className="line-clamp-3 break-words text-[13px] leading-snug text-neutral-600 dark:text-neutral-300">
              {summary}
            </p>
          </div>
        )}
        <div className="flex items-center justify-between gap-2 px-3 pb-2.5">
          {n.inherited && n.source_task_id ? (
            <Badge variant="outline" className="max-w-32 truncate" title={`Inherited from task #${n.source_task_id}, read-only`}>
              Source #{n.source_task_id}
            </Badge>
          ) : showState ? (
            <StatusBadge domain={n.type === "goal" ? "goal" : "intent"} value={n.state} dot className="px-1.5 py-0 text-[10px]" />
          ) : null}
          <span className="ml-auto shrink-0 font-mono text-[10px] text-neutral-400 dark:text-neutral-500">#{n.id}</span>
        </div>
        <Handle
          type="source"
          position={Position.Right}
          className="!size-2 !border-2 !border-neutral-300 !bg-white opacity-0 transition-opacity group-hover:opacity-100 dark:!border-neutral-600 dark:!bg-neutral-800"
        />
      </div>
    </div>
  );
}

function ChallengeNode({ data, selected }: NodeProps<ChallengeRFNode>) {
  const record = data.record;
  const meta = challengeKinds[record.kind];
  const Icon = meta.icon;
  const state = record.metadata.state;
  return (
    <div className={cn("w-[240px] cursor-pointer rounded-2xl border-2", selected ? "border-blue-500" : "border-transparent")}>
      <div className="group relative rounded-[14px] border border-black/[0.06] bg-white p-3 shadow-sm hover:shadow-lg dark:border-white/10 dark:bg-neutral-900">
        <Handle type="target" position={Position.Left} className="!size-2 !border-0 !bg-slate-400 opacity-0 group-hover:opacity-100" />
        <div className="flex items-center gap-2 text-xs font-semibold" style={{ color: meta.color }}>
          <Icon className="size-4 shrink-0" />{meta.label}
        </div>
        <div className="mt-2 line-clamp-2 break-words text-[13px] font-medium text-foreground" title={record.title}>{artifactName(record)}</div>
        {record.kind === "artifact" && artifactName(record) !== record.title && <div className="mt-1 truncate text-[11px] text-muted-foreground" title={record.title}>{record.title}</div>}
        <div className="mt-2 flex justify-between gap-2 text-[10px] text-muted-foreground">
          <span className="truncate">{typeof state === "string" ? state : record.kind === "artifact" ? String(record.metadata.origin ?? "") : ""}</span>
          {record.id > 0 && <span>#{record.id}</span>}
        </div>
        <Handle type="source" position={Position.Right} className="!size-2 !border-0 !bg-slate-400 opacity-0 group-hover:opacity-100" />
      </div>
    </div>
  );
}

function GuideNode({ data }: NodeProps<GuideRFNode>) {
  return <div className="pointer-events-none whitespace-nowrap rounded-md bg-card/90 px-2 py-1 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground shadow-sm">{data.title}</div>;
}

const nodeTypes = { explore: ExploreNode, challenge: ChallengeNode, guide: GuideNode };

function DetailRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-3 py-1.5 text-sm">
      <span className="text-muted-foreground w-24 shrink-0">{label}</span>
      <div className="text-foreground min-w-0 flex-1 break-words">{children}</div>
    </div>
  );
}

const payloadLabels: Record<string, string> = {
  asset_ids: "Linked assets",
  parent_ids: "Parent nodes",
  vulnclass: "Vulnerability class",
  detail: "Details",
  evidence: "Evidence",
  confidence: "Confidence",
  source: "Source",
};

function fieldLabel(field: string): string {
  return payloadLabels[field] ?? field.replaceAll("_", " ").replace(/^./, (letter) => letter.toUpperCase());
}

function PayloadValue({ field, value }: { field: string; value: unknown }) {
  if (typeof value === "string") {
    const trimmed = value.trim();
    if ((trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"))) {
      try { return <PayloadValue field={field} value={JSON.parse(trimmed)} />; } catch { /* Show ordinary text. */ }
    }
  }
  if (Array.isArray(value) && value.every((item) => typeof item === "string" || typeof item === "number")) {
    return (
      <span className="flex flex-wrap gap-1.5">
        {value.map((item, index) => (
          <Badge key={index} variant="outline" className="max-w-full whitespace-normal break-all">
            {field.endsWith("_ids") ? "#" : ""}{item}
          </Badge>
        ))}
        {value.length === 0 && "None"}
      </span>
    );
  }
  if (Array.isArray(value)) {
    return <div className="space-y-2">{value.map((item, index) => (
      <div key={index} className="rounded-md border bg-muted/30 p-2">
        <PayloadValue field={field} value={item} />
      </div>
    ))}{value.length === 0 && "None"}</div>;
  }
  if (value && typeof value === "object") {
    return <div className="space-y-2 rounded-md border bg-muted/30 p-2.5">
      {Object.entries(value).map(([key, item]) => (
        <div key={key} className="space-y-0.5">
          <div className="text-muted-foreground text-xs font-medium">{fieldLabel(key)}</div>
          <div className="text-sm leading-relaxed"><PayloadValue field={key} value={item} /></div>
        </div>
      ))}
    </div>;
  }
  return <span className="whitespace-pre-wrap leading-relaxed">{value === null ? "—" : String(value)}</span>;
}

function NodeDetailSheet({
  node,
  nodesById,
  onSelect,
  onOpenChange,
}: {
  node: TaskNode | null;
  nodesById: Map<string, TaskNode>;
  onSelect: (n: TaskNode) => void;
  onOpenChange: (open: boolean) => void;
}) {
  const meta = node ? (typeMeta[viewKind(node)] ?? typeMeta.intent) : null;
  const Icon = meta?.icon;
  const payload = parseNodePayload(node?.payload ?? "");
  const fields = payloadFields(payload);
  const kind = node ? viewKind(node) : undefined;
  const primary = kind === "begin" && typeof fields.description === "string"
    ? "description"
    : node ? summaryField(node, fields) : undefined;
  const description = primary ? String(fields[primary]) : typeof payload === "string" ? payload : "";
  const extra = Object.entries(fields).filter(([key]) =>
    key !== primary && !(kind === "begin" && primary === "description" && key === "summary")
    && !(node?.type === "digest" && key === "member_ids"),
  );
  const memberIds = node ? digestMemberIds(node) : [];
  const members = memberIds.map((id) => nodesById.get(id)).filter((m): m is TaskNode => !!m);

  return (
    <Sheet open={node !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 data-[side=right]:sm:max-w-md">
        {node && meta && Icon && (
          <>
            <SheetHeader className="border-b p-4">
              <div className="flex items-center gap-2.5 pr-8">
                <span className={cn("flex size-8 shrink-0 items-center justify-center rounded-lg shadow-sm", meta.iconBg)}>
                  <Icon className="size-4 text-white" />
                </span>
                <div className="min-w-0">
                  <SheetTitle className="leading-tight">{meta.label}</SheetTitle>
                  <span className="text-muted-foreground font-mono text-xs">#{node.id}</span>
                </div>
                {node.inherited && node.source_task_id && (
                  <Badge variant="outline" className="ml-auto shrink-0">
                    Source task #{node.source_task_id} · read-only
                  </Badge>
                )}
              </div>
            </SheetHeader>

            <ScrollArea className="min-h-0 flex-1">
              <div className="flex w-full min-w-0 flex-col gap-4 p-4">
                {description && (
                  <section className="space-y-1.5">
                    <h4 className="text-sm font-semibold">{node.type === "digest" ? "Conclusions" : "Summary"}</h4>
                    <p className="whitespace-pre-wrap break-words text-sm leading-relaxed">{description}</p>
                  </section>
                )}
                <section>
                  <h4 className="text-muted-foreground mb-1 text-xs font-medium">Properties</h4>
                  <DetailRow label="Status">
                    {node.type === "goal" || node.type === "intent" ? (
                      <StatusBadge domain={node.type === "goal" ? "goal" : "intent"} value={node.state} dot className="px-1.5 py-0 text-[10px]" />
                    ) : (
                      <span className="font-mono text-xs">{node.state}</span>
                    )}
                  </DetailRow>
                  <DetailRow label="Priority">
                    <span className="tabular-nums">{node.priority}</span>
                  </DetailRow>
                  <DetailRow label="Source">
                    <span className="font-mono text-xs">{node.origin}</span>
                  </DetailRow>
                  {node.inherited && node.source_task_id && (
                    <DetailRow label="Source task">
                      <span className="font-mono text-xs">#{node.source_task_id} (inherited, read-only)</span>
                    </DetailRow>
                  )}
                  <DetailRow label="Time">{new Date(node.ts).toLocaleString("en-US")}</DetailRow>
                  {node.delete_reason && <DetailRow label="Delete reason">{node.delete_reason}</DetailRow>}
                </section>

                {extra.length > 0 && (
                  <section className="border-t pt-3">
                    <h4 className="mb-1 text-sm font-semibold">Details</h4>
                    {extra.map(([field, value]) => (
                      <DetailRow key={field} label={fieldLabel(field)}>
                        <PayloadValue field={field} value={value} />
                      </DetailRow>
                    ))}
                  </section>
                )}

                {node.type === "digest" && (
                    <section className="border-t pt-3">
                      <h4 className="text-muted-foreground mb-1.5 text-xs font-medium">
                        Compressed nodes ({memberIds.length})
                      </h4>
                      <div className="flex flex-col gap-1.5">
                        {members.map((m) => {
                          const mMeta = typeMeta[viewKind(m)] ?? typeMeta.intent;
                          const MIcon = mMeta.icon;
                          return (
                            <button
                              key={m.id}
                              type="button"
                              onClick={() => onSelect(m)}
                              className="hover:bg-accent flex items-start gap-2 rounded-md border p-2 text-left transition-colors"
                            >
                              <span className={cn("mt-0.5 flex size-5 shrink-0 items-center justify-center rounded", mMeta.iconBg)}>
                                <MIcon className="size-3 text-white" />
                              </span>
                              <span className="min-w-0 flex-1">
                                <span className="text-foreground line-clamp-2 text-xs leading-snug">
                                  {nodeSummary(m) || mMeta.label}
                                </span>
                                <span className="text-muted-foreground block font-mono text-[10px]">
                                  {mMeta.label} · #{m.id}
                                </span>
                              </span>
                            </button>
                          );
                        })}
                        {members.length < memberIds.length && (
                          <span className="text-muted-foreground text-[10px]">
                            {memberIds.length - members.length} more member nodes not loaded with the current graph
                          </span>
                        )}
                      </div>
                    </section>
                )}

              </div>
            </ScrollArea>
          </>
        )}
      </SheetContent>
    </Sheet>
  );
}

function ChallengeDetailSheet({ record, records, taskId, onOpenChange }: {
  record: ChallengeViewRecord | null;
  records: ChallengeRecord[];
  taskId?: string;
  onOpenChange: (open: boolean) => void;
}) {
  const linked = (id?: number) => id === undefined ? "" : records.find((item) => item.id === id)?.title ?? `#${id}`;
  const meta = record ? challengeKinds[record.kind] : null;
  const [preview, setPreview] = React.useState<{ type: string; text?: string; url?: string; error?: string; loading?: boolean }>({ type: "" });
  const [memberIndex, setMemberIndex] = React.useState<number>();
  const [activity, setActivity] = React.useState<{ id: number; tool: string; summary: string; detail: string } | null>(null);
  const [activityError, setActivityError] = React.useState("");
  React.useEffect(() => {
    if (!taskId || record?.kind !== "artifact" || record.id <= 0) { setPreview({ type: "" }); return; }
    let cancelled = false;
    let objectURL = "";
    setPreview({ type: "", loading: true });
    api.challengeArtifact(taskId, record.id, "preview", memberIndex).catch(async () => {
      const head = await api.challengeArtifact(taskId, record.id, "head", memberIndex);
      return { binaryHead: head };
    }).then(async (result) => {
      if (cancelled) return;
      if ("binaryHead" in result) {
        setPreview({ type: "hex", text: hexPreview(new Uint8Array(await result.binaryHead.arrayBuffer())) });
        return;
      }
      const blob = result;
      if (blob.type.startsWith("text/")) setPreview({ type: "text", text: await blob.text() });
      else {
        objectURL = URL.createObjectURL(blob);
        setPreview({ type: blob.type.startsWith("audio/") ? "audio" : blob.type.startsWith("image/") ? "image" : blob.type.startsWith("video/") ? "video" : blob.type === "application/pdf" ? "pdf" : "unsupported", url: objectURL });
      }
    }).catch((error: Error) => { if (!cancelled) setPreview({ type: "", error: error.message }); });
    return () => { cancelled = true; if (objectURL) URL.revokeObjectURL(objectURL); };
  }, [taskId, record?.id, record?.kind, memberIndex]);
  React.useEffect(() => setMemberIndex(undefined), [record?.id]);
  React.useEffect(() => {
    const activityId = record?.metadata.activity_id;
    if (!taskId || !record || typeof activityId !== "number") { setActivity(null); setActivityError(""); return; }
    let cancelled = false;
    setActivity(null); setActivityError("");
    api.challengeActivity(taskId, record.id).then((entry) => { if (!cancelled) setActivity(entry); })
      .catch((error: Error) => { if (!cancelled) setActivityError(error.message); });
    return () => { cancelled = true; };
  }, [taskId, record?.id, record?.metadata.activity_id]);
  const download = async () => {
    if (!taskId || !record) return;
    const blob = await api.challengeArtifact(taskId, record.id, "download", memberIndex);
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    const members = record.metadata.members;
    anchor.download = memberIndex !== undefined && Array.isArray(members)
      ? members[memberIndex]?.name ?? artifactName(record) : artifactName(record);
    anchor.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  return (
    <Sheet open={record !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 data-[side=right]:sm:w-[50vw] data-[side=right]:sm:max-w-[50vw]">
        {record && meta && <>
          <SheetHeader className="border-b p-4">
            <SheetTitle>{artifactName(record)}</SheetTitle>
            <span className="text-xs text-muted-foreground">{meta.label}{record.id > 0 ? ` · #${record.id}` : ""}{record.kind === "artifact" && record.metadata.bytes !== undefined ? ` · ${Number(record.metadata.bytes).toLocaleString("en-US")} bytes` : ""}</span>
          </SheetHeader>
          <ScrollArea className="min-h-0 flex-1">
            <div className="space-y-4 p-4 text-sm">
              {record.kind === "artifact" && Array.isArray(record.metadata.members) && (
                <section className="space-y-2">
                  <h4 className="font-semibold">Supplied files</h4>
                  <button type="button" onClick={() => setMemberIndex(undefined)}
                    className="block text-blue-600 hover:underline dark:text-blue-400">Bundle manifest</button>
                  {record.metadata.members.map((member, index) => (
                    <button key={`${member.path}-${index}`} type="button" onClick={() => setMemberIndex(index)}
                      className="block text-left text-blue-600 hover:underline dark:text-blue-400">
                      {member.name} · {member.bytes.toLocaleString("en-US")} bytes
                    </button>
                  ))}
                </section>
              )}
              {record.kind === "artifact" && <section className="space-y-2">
                <div className="flex items-center justify-between"><h4 className="font-semibold">{memberIndex === undefined ? "Bundle preview" : "File preview"}</h4><button type="button" onClick={() => void download()} className="text-blue-600 hover:underline dark:text-blue-400">Download</button></div>
                {preview.loading && <p className="text-muted-foreground">Loading preview…</p>}
                {preview.error && <p className="text-muted-foreground">{preview.error}. Download is available for files in the task workspace.</p>}
                {preview.type === "text" && <pre className="max-h-[55vh] overflow-auto rounded-md border bg-muted/40 p-3 font-mono text-xs whitespace-pre-wrap break-all">{preview.text}</pre>}
                {preview.type === "hex" && <><p className="text-xs text-muted-foreground">Binary preview · first 64 KiB</p><pre className="max-h-[55vh] overflow-auto rounded-md border bg-muted/40 p-3 font-mono text-xs whitespace-pre">{preview.text}</pre></>}
                {preview.type === "image" && preview.url && <img src={preview.url} alt={artifactName(record)} className="max-h-[55vh] w-full rounded-md border object-contain" />}
                {preview.type === "audio" && preview.url && <audio controls preload="metadata" className="w-full" src={preview.url}>Audio preview is unavailable in this browser.</audio>}
                {preview.type === "video" && preview.url && <video controls preload="metadata" className="max-h-[55vh] w-full rounded-md border" src={preview.url}>Video preview is unavailable in this browser.</video>}
                {preview.type === "pdf" && preview.url && <iframe title={artifactName(record)} src={preview.url} className="h-[60vh] w-full rounded-md border" />}
              </section>}
              {record.description && <p className="whitespace-pre-wrap break-words">{record.description}</p>}
              {activity && <section className="space-y-2 border-t pt-3">
                <h4 className="font-semibold">Full execution evidence · activity #{activity.id}{activity.tool ? ` · ${activity.tool}` : ""}</h4>
                <pre className="max-h-[60vh] overflow-auto rounded-md border bg-muted/40 p-3 font-mono text-xs whitespace-pre-wrap break-all">{activity.detail || activity.summary}</pre>
              </section>}
              {activityError && <p className="text-destructive">{activityError}</p>}
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
                {record.parent_id !== undefined && <><dt className="text-muted-foreground">Parent</dt><dd>{linked(record.parent_id)}</dd></>}
                {record.asset_record_id !== undefined && <><dt className="text-muted-foreground">Linked asset</dt><dd>{linked(record.asset_record_id)}</dd></>}
                {record.web_asset_id !== undefined && <><dt className="text-muted-foreground">Web asset ID</dt><dd>#{record.web_asset_id}</dd></>}
                {Object.entries(record.metadata).filter(([key]) => key !== "members").map(([key, value]) => <React.Fragment key={key}>
                  <dt className="text-muted-foreground">{key.replaceAll("_", " ")}</dt>
                  <dd className="break-all whitespace-pre-wrap">{String(value)}</dd>
                </React.Fragment>)}
              </dl>
            </div>
          </ScrollArea>
        </>}
      </SheetContent>
    </Sheet>
  );
}

function buildChallengeLayer(records: ChallengeRecord[], legacy: TaskNode[], legacyLayout: Map<string, { x: number; y: number }>) {
  const assets = records.filter((record) => ["artifact", "instance", "resource", "web_asset"].includes(record.kind));
  const review = records.filter((record) => !assets.includes(record));
  const assetIDs = new Set(assets.map((record) => record.id));
  const assetDepth = new Map<number, number>();
  const assetRows = new Map<number, number>();
  const positions = new Map<number, { x: number; y: number }>();
  const ctfNodes: RFNode[] = [];
  const ctfEdges: RFEdge[] = [];
  const edge = (source: string, target: string, label: string, color: string, bidirectional = false) => {
    ctfEdges.push({ id: `${source}-${target}-${label}`, source, target, label, labelShowBg: false,
      labelStyle: { fontSize: 10, fontWeight: 600, fill: color },
      style: { stroke: color, strokeWidth: 2, strokeOpacity: 0.75 },
      ...(bidirectional ? { markerStart: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 } } : {}),
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 } });
  };
  const assetStartY = 80;
  for (const record of assets) {
    const parentDepth = record.parent_id && assetIDs.has(record.parent_id) ? assetDepth.get(record.parent_id) : undefined;
    const depth = (parentDepth ?? -1) + 1;
    assetDepth.set(record.id, depth);
    const row = assetRows.get(depth) ?? 0;
    assetRows.set(depth, row + 1);
    positions.set(record.id, { x: depth * 300, y: assetStartY + row * 155 });
    ctfNodes.push({ id: `ctf-${record.id}`, type: "challenge", position: positions.get(record.id)!, data: { record } });
    if (record.parent_id && assetIDs.has(record.parent_id)) {
      edge(`ctf-${record.parent_id}`, `ctf-${record.id}`, record.kind === "artifact" ? "derived" : "contains", "#0891b2");
    }
  }
  const assetMaxY = Math.max(assetStartY, ...Array.from(positions.values(), (pos) => pos.y));
  const boundaryY = assetMaxY + 210;
  const legacyOffsetY = boundaryY + 170;
  const legacyMaxY = Math.max(0, ...Array.from(legacyLayout.values(), (pos) => pos.y));
  const reviewStartY = legacyOffsetY + legacyMaxY + 320;
  const reviewDepth = new Map<number, number>();
  const reviewRows = new Map<number, number>();
  const reviewIDs = new Set(review.map((record) => record.id));
  const visibleLegacyIDs = new Set(legacy.map((node) => node.id));
  for (const record of review) {
    const parentDepth = record.parent_id && reviewIDs.has(record.parent_id) ? reviewDepth.get(record.parent_id) : undefined;
    const depth = (parentDepth ?? -1) + 1;
    reviewDepth.set(record.id, depth);
    const row = reviewRows.get(depth) ?? 0;
    reviewRows.set(depth, row + 1);
    const y = reviewStartY + row * 155;
    ctfNodes.push({ id: `ctf-${record.id}`, type: "challenge", position: { x: depth * 300, y }, data: { record } });
    if (record.parent_id && reviewIDs.has(record.parent_id)) edge(`ctf-${record.parent_id}`, `ctf-${record.id}`, "produces", "#d97706");
    if (record.asset_record_id && assetIDs.has(record.asset_record_id)) {
      edge(`ctf-${record.asset_record_id}`, `ctf-${record.id}`, record.kind === "attempt" ? "targets" : "source", "#0d9488", record.metadata.link_direction === "both");
    }
    const intent = record.metadata.intent_id;
    if (record.kind === "attempt" && typeof intent === "number") {
      const intentID = String(intent);
      const source = visibleLegacyIDs.has(intentID) ? intentID : legacy.find((node) => node.type === "digest" && digestMemberIds(node).includes(intentID))?.id;
      if (source) edge(source, `ctf-${record.id}`, "executes", "#6366f1");
    }
  }
  // Older exploration nodes have no challenge-record references. Link only
  // when their own text names an actual supplied artifact; never infer a link
  // merely because the challenge contains one file.
  for (const asset of assets.filter((record) => record.kind === "artifact")) {
    const name = artifactName(asset);
    if (!name || name.length < 4) continue;
    for (const node of legacy) {
      if (nodeSummary(node).includes(name)) edge(`ctf-${asset.id}`, node.id, "source", "#0d9488");
    }
  }
  ctfNodes.push(
    { id: "ctf-assets-label", type: "guide", position: { x: 0, y: 0 }, data: { title: "Challenge assets" }, draggable: false, selectable: false },
    { id: "ctf-exploration-label", type: "guide", position: { x: 0, y: boundaryY + 55 }, data: { title: "Exploration" }, draggable: false, selectable: false },
  );
  // Node-level extents prevent dragging either kind of node across the divider.
  const assetExtent: [[number, number], [number, number]] = [[-100000, -100000], [100000, boundaryY - 130]];
  const exploreExtent: [[number, number], [number, number]] = [[-100000, boundaryY + 12], [100000, 100000]];
  for (const node of ctfNodes) {
    if (node.type !== "challenge") continue;
    node.extent = assetIDs.has(Number(node.id.slice(4))) ? assetExtent : exploreExtent;
  }
  return { ctfNodes, ctfEdges, legacyOffsetY, exploreExtent, boundaryY };
}

function withinRegion(position: { x: number; y: number }, extent: [[number, number], [number, number]]) {
  return { x: Math.max(extent[0][0], Math.min(position.x, extent[1][0])),
    y: Math.max(extent[0][1], Math.min(position.y, extent[1][1])) };
}

// ExplorationGraphInner renders the given nodes/edges as a React Flow canvas.
// Positions are auto-laid-out and preserved across prop updates (so a polling
// caller's graph doesn't jump); click a node to open its detail drawer.
function ExplorationGraphInner({
  nodes,
  edges,
  challengeRecords = [],
  taskId,
  emptyHint = "No exploration data",
}: {
  nodes: TaskNode[];
  edges: Edge[];
  challengeRecords?: ChallengeRecord[];
  taskId?: string;
  emptyHint?: string;
}) {
  const [rfNodes, setRfNodes, onNodesChange] = useNodesState<RFNode>([]);
  const [rfEdges, setRfEdges, onEdgesChange] = useEdgesState<RFEdge>([]);
  const [selected, setSelected] = React.useState<TaskNode | null>(null);
  const [selectedChallenge, setSelectedChallenge] = React.useState<ChallengeViewRecord | null>(null);
  const [expandedSegments, setExpandedSegments] = React.useState<Set<string>>(() => new Set());
  const [boundaryY, setBoundaryY] = React.useState<number | null>(null);
  const hadChallenge = React.useRef<boolean | null>(null);
  const fittedKey = React.useRef("");
  const pendingExpansion = React.useRef<{ members: string[]; anchor: { x: number; y: number } } | null>(null);
  const nodesInitialized = useNodesInitialized();
  const flow = useReactFlow();
  const viewport = useViewport();
  // Full node index (incl. folded members) so the digest drawer can resolve
  // covered members even though they are not rendered on the canvas.
  const nodesById = React.useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  // Collapsed view: folded members removed, their edges rewired onto the digest.
  const digestView = React.useMemo(() => collapseDigestGraph(nodes, edges), [nodes, edges]);
  const { viewNodes, viewEdges, segments } = React.useMemo(
    () => foldCompletedRuns(digestView.viewNodes, digestView.viewEdges, expandedSegments),
    [digestView, expandedSegments],
  );
  const isEmpty = viewNodes.length === 0 && !taskId;

  React.useEffect(() => {
    const expansion = pendingExpansion.current;
    pendingExpansion.current = null;
    setSelected((cur) => (cur ? (nodesById.get(cur.id) ?? cur) : cur));
    const liveTargets = new Set(
      viewNodes.filter((n) => !n.inherited && n.type === "intent" && n.state === "running").map((n) => n.id),
    );
    const layout = computeLayout(viewNodes, viewEdges);
    const hasChallenge = !!taskId;
    const challenge = hasChallenge ? buildChallengeLayer(challengeRecords, viewNodes, layout) : null;
    setBoundaryY(challenge?.boundaryY ?? null);
    const preserve = hadChallenge.current === hasChallenge;
    hadChallenge.current = hasChallenge;
    const targets = new Map<string, { x: number; y: number }>();
    setRfNodes((prev) => {
      const prevPos = preserve ? new Map(prev.map((p) => [p.id, p.position])) : new Map<string, { x: number; y: number }>();
      const members = new Set(expansion?.members ?? []);
      const legacyNodes: RFNode[] = viewNodes.map((n) => {
        const calculated = { x: layout.get(n.id)?.x ?? 0, y: (layout.get(n.id)?.y ?? 0) + (challenge?.legacyOffsetY ?? 0) };
        const target = challenge ? withinRegion(calculated, challenge.exploreExtent) : calculated;
        targets.set(n.id, target);
        return {
          id: n.id,
          type: "explore" as const,
          position: expansion && members.has(n.id) ? expansion.anchor : prevPos.get(n.id) ?? target,
          style: expansion ? { transition: "transform 600ms ease, opacity 350ms ease", opacity: members.has(n.id) ? 0 : 1 } : undefined,
          data: { node: n },
          sourcePosition: Position.Right,
          targetPosition: Position.Left,
          ...(challenge ? { extent: challenge.exploreExtent } : {}),
        };
      });
      const challengeNodes = challenge?.ctfNodes.map((node) => {
        const target = node.type === "guide" ? node.position : withinRegion(node.position,
          node.extent as [[number, number], [number, number]]);
        targets.set(node.id, target);
        return { ...node, position: prevPos.get(node.id) ?? target,
          style: expansion ? { ...node.style, transition: "transform 600ms ease" } : node.style };
      }) ?? [];
      return [...legacyNodes, ...challengeNodes];
    });
    setRfEdges(
      [...viewEdges.map((e, i) => {
        const color = relColor[e.rel] ?? "#94a3b8";
        const animated = liveTargets.has(e.dst);
        return {
          id: `e${i}-${e.src}-${e.dst}`,
          source: e.src,
          target: e.dst,
          label: relLabel[e.rel] ?? e.rel,
          type: "default",
          animated,
          labelShowBg: false,
          labelStyle: { fontSize: 10, fontWeight: 600, fill: color },
          style: { stroke: color, strokeWidth: 2, strokeOpacity: animated ? 0.9 : 0.55 },
          markerEnd: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 },
        } satisfies RFEdge;
      }), ...(challenge?.ctfEdges ?? [])],
    );
    if (!expansion) return;
    // Let the newly revealed nodes paint at the clicked digest first, then
    // animate them and the surrounding graph to their new layout positions.
    let secondFrame = 0;
    let finishTimer = 0;
    const firstFrame = requestAnimationFrame(() => {
      secondFrame = requestAnimationFrame(() => {
        setRfNodes((current) => current.map((node) => ({ ...node,
          position: targets.get(node.id) ?? node.position,
          style: { ...node.style, opacity: 1 },
        })));
        void flow.fitView({ nodes: expansion.members.map((id) => ({ id })), padding: 0.25,
          duration: 650, maxZoom: 0.85 });
        finishTimer = window.setTimeout(() => {
          setRfNodes((current) => current.map((node) => ({ ...node,
            style: node.type === "explore" ? undefined : { ...node.style, transition: undefined },
          })));
        }, 700);
      });
    });
    return () => { cancelAnimationFrame(firstFrame); cancelAnimationFrame(secondFrame); clearTimeout(finishTimer); };
  }, [viewNodes, viewEdges, nodesById, challengeRecords, taskId, setRfNodes, setRfEdges, flow]);

  const fitKey = `${taskId ?? "standalone"}:${challengeRecords.length > 0}`;
  React.useEffect(() => {
    if (!nodesInitialized || rfNodes.length === 0 || fittedKey.current === fitKey) return;
    fittedKey.current = fitKey;
    void flow.fitView({ padding: 0.18, duration: 220 });
  }, [nodesInitialized, rfNodes.length, fitKey, flow]);

  return (
    <>
      <ReactFlow
        nodes={rfNodes}
        edges={rfEdges}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onNodeClick={(_, node) => {
          if (node.type === "challenge") setSelectedChallenge((node.data as { record: ChallengeViewRecord }).record);
          else if (node.type === "explore") {
            if (segments.has(node.id)) {
              pendingExpansion.current = { members: segments.get(node.id)!, anchor: node.position };
              setExpandedSegments((previous) => new Set([...previous, node.id]));
            }
            else setSelected((node.data as ExploreNodeData).node);
          }
        }}
        nodeTypes={nodeTypes}
        fitView
        fitViewOptions={{ padding: 0.2 }}
        proOptions={{ hideAttribution: true }}
        onlyRenderVisibleElements
        minZoom={0.1}
        className="!bg-[#f0f2f7] dark:!bg-neutral-950"
      >
        <Background variant={BackgroundVariant.Dots} gap={16} size={1} className="text-neutral-400/50 dark:text-neutral-700/60" />
        <Controls showInteractive={false} className="!rounded-lg !border !shadow-sm [&>button]:!border-border [&>button]:!bg-card [&>button:hover]:!bg-accent [&_svg]:!fill-foreground" />
        <MiniMap
          pannable
          zoomable
          className="!bg-card !rounded-lg !border !shadow-sm"
          maskColor="rgb(148 163 184 / 0.18)"
          nodeColor={(node) => {
            if (node.type === "challenge") return challengeKinds[(node.data as { record: ChallengeViewRecord }).record.kind].color;
            const data = node.data as ExploreNodeData | undefined;
            const k = data?.node ? viewKind(data.node) : "intent";
            return typeMeta[k]?.hex ?? "#94a3b8";
          }}
          nodeStrokeWidth={0}
          nodeBorderRadius={4}
        />
        <Panel position="top-left">
          <div className="bg-card/95 flex flex-col gap-2.5 rounded-lg border p-3 text-xs shadow-sm backdrop-blur">
            {isEmpty && <span className="text-muted-foreground">{emptyHint}</span>}
            <div className="flex flex-wrap gap-x-3 gap-y-1.5">
              {(["begin", "goal", "intent", "fact", "finding", "hint", "digest"] as ExploreKind[]).map((k) => {
                const m = typeMeta[k];
                const Icon = m.icon;
                return (
                  <span key={k} className="text-foreground inline-flex items-center gap-1.5">
                    <span className={cn("flex size-4 items-center justify-center rounded", m.iconBg)}>
                      <Icon className="size-2.5 text-white" />
                    </span>
                    {m.label}
                  </span>
                );
              })}
              {taskId && (["artifact", "instance", "attempt", "evidence", "flag_candidate"] as ChallengeRecord["kind"][]).map((kind) => {
                const meta = challengeKinds[kind];
                const Icon = meta.icon;
                return <span key={kind} className="inline-flex items-center gap-1.5"><Icon className="size-3" style={{ color: meta.color }} />{meta.label}</span>;
              })}
            </div>
            <div className="border-border/60 text-muted-foreground flex flex-wrap gap-x-3 gap-y-1.5 border-t pt-2">
              {Object.entries(relLabel).map(([k, v]) => (
                <span key={k} className="inline-flex items-center gap-1.5">
                  <span className="h-0.5 w-4 rounded-full" style={{ backgroundColor: relColor[k] }} />
                  {v}
                </span>
              ))}
              {taskId && <span className="inline-flex items-center gap-1.5"><span className="h-0.5 w-4 bg-teal-600" />asset → attempt / evidence</span>}
            </div>
          </div>
        </Panel>
        {expandedSegments.size > 0 && (
          <Panel position="top-right">
            <div className="flex max-h-40 flex-col gap-1 overflow-y-auto rounded-md border bg-card p-1.5 shadow-sm">
              {[...expandedSegments].filter((id) => segments.has(id)).map((id) => (
                <button key={id} type="button" className="hover:bg-accent rounded px-2 py-1 text-left text-xs"
                  onClick={() => setExpandedSegments((previous) => {
                    const next = new Set(previous);
                    next.delete(id);
                    return next;
                  })}>
                  Close #{id.slice("segment-".length).replace("-", "–")}
                </button>
              ))}
              {expandedSegments.size > 1 && (
                <button type="button" className="hover:bg-accent rounded border-t px-2 py-1 text-left text-xs"
                  onClick={() => setExpandedSegments(new Set())}>Close all</button>
              )}
            </div>
          </Panel>
        )}
      </ReactFlow>
      {boundaryY !== null && <div aria-hidden className="pointer-events-none absolute right-0 left-0 z-10 border-t-2 border-dashed border-slate-400/70 dark:border-slate-600/70" style={{ top: viewport.y + boundaryY * viewport.zoom }} />}
      <NodeDetailSheet
        node={selected}
        nodesById={nodesById}
        onSelect={setSelected}
        onOpenChange={(o) => !o && setSelected(null)}
      />
      <ChallengeDetailSheet record={selectedChallenge} records={challengeRecords} taskId={taskId} onOpenChange={(open) => !open && setSelectedChallenge(null)} />
    </>
  );
}

// ExplorationGraph is the shared exploration graph / attack-path graph canvas — used by the task graph
// tab (full graph, polled) and the finding lineage view (origin→finding subgraph).
export function ExplorationGraph({
  nodes,
  edges,
  challengeRecords,
  taskId,
  className,
  emptyHint,
}: {
  nodes: TaskNode[];
  edges: Edge[];
  challengeRecords?: ChallengeRecord[];
  challengeTitle?: string;
  taskId?: string;
  className?: string;
  emptyHint?: string;
}) {
  return (
    <div className={cn("relative w-full overflow-hidden rounded-xl", className)}>
      <ReactFlowProvider>
        <ExplorationGraphInner nodes={nodes} edges={edges} challengeRecords={challengeRecords} taskId={taskId} emptyHint={emptyHint} />
      </ReactFlowProvider>
    </div>
  );
}
