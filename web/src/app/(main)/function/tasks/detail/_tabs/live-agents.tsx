"use client";

import * as React from "react";
import { TerminalIcon } from "lucide-react";
import { Background, BackgroundVariant, Controls, Position, ReactFlow, type Edge, type Node, type NodeOrigin, type NodeProps, type OnNodesChange, type XYPosition } from "@xyflow/react";
import "@xyflow/react/dist/style.css";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { api, sseUrl } from "@/lib/api";
import { MOCK } from "@/lib/mock/enabled";
import type { Activity, LiveAgent, PlannerRound, TaskNode } from "@/lib/types";
import { cn } from "@/lib/utils";
import sphere from "./agent-sphere.module.css";

const clock = new Intl.DateTimeFormat("en-US", {
  month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", hour12: true,
});
const historyLimit = 200;
const agentStateColor = {
  running: "bg-sky-500",
  finished: "bg-emerald-500",
  interrupted: "bg-amber-500",
} satisfies Record<LiveAgent["state"], string>;

function displayTime(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : clock.format(date);
}

function runEnd(agent: LiveAgent, now: number) {
  if (agent.state === "running") return now;
  return Date.parse(agent.ended_at ?? agent.last_at);
}

function runtime(agent: LiveAgent, now: number) {
  const seconds = Math.max(0, Math.floor((runEnd(agent, now) - Date.parse(agent.started_at)) / 1000));
  const minutes = Math.floor(seconds / 60);
  return minutes > 0 ? `${minutes}m ${seconds % 60}s` : `${seconds}s`;
}

function labelFor(agent: LiveAgent) {
  if (agent.worker === "mainagent") return `Main Agent${agent.session === "main:0" ? "" : ` · Session ${agent.session.slice(5)}`}`;
  if (agent.worker === "planner") return "Planner";
  return `Worker ${agent.worker.replace(/^work#/, "#")}`;
}

function taskFor(agent: LiveAgent, intents: TaskNode[]) {
  if (agent.intent_id) {
    const intent = intents.find((item) => item.id === agent.intent_id);
    return `Intent #${agent.intent_id}${intent?.payload ? ` · ${intent.payload}` : ""}`;
  }
  return agent.worker === "planner" ? "Planning round" : "Task conversation";
}

const center = { x: 0, y: 0 };
const plannerPosition = { x: 83, y: -112 };
const satellitePositions = [
  { x: -158, y: -62 }, { x: 158, y: -62 },
  { x: -178, y: 64 }, { x: 178, y: 64 },
  { x: -78, y: 144 }, { x: 78, y: 144 },
];
const nodeSize = { width: 124, height: 84 };
const sphereCenterY = 24;
const sphereOrigin: NodeOrigin = [0.5, sphereCenterY / nodeSize.height];
type AgentRole = "main" | "planner" | "worker";

type AgentMapNode = Node<{
  role: AgentRole;
  label: string;
  state: LiveAgent["state"] | "idle";
  intentId?: string;
  active: boolean;
  activate?: () => void;
}, "agent">;

const sphereAnchors: AgentMapNode["handles"] = [
  { id: "out", type: "source", position: Position.Bottom, x: nodeSize.width / 2, y: sphereCenterY },
  { id: "in", type: "target", position: Position.Bottom, x: nodeSize.width / 2, y: sphereCenterY },
];

function AgentSphere({ data }: NodeProps<AgentMapNode>) {
  const { role, label, state, intentId, active, activate } = data;

  return (
    <div className="relative size-full">
      <button type="button" aria-label={`${label}, ${state}`}
        aria-disabled={!activate} aria-pressed={active} title={`${label} · ${state}`}
        onClick={(event) => {
          if (event.detail === 0) {
            event.stopPropagation();
            activate?.();
          }
        }}
        className="group relative block size-full cursor-grab rounded-md outline-none active:cursor-grabbing focus-visible:ring-2 focus-visible:ring-sky-200">
        <span aria-hidden="true" data-agent-sphere={role}
          className={cn("pointer-events-none absolute left-1/2 -translate-x-1/2 rounded-full",
            role === "worker" ? "top-[14px] size-5" : "top-0 size-12",
            sphere.sphere, sphere[role], state === "running" && sphere.running)} />
        <span className={cn("pointer-events-none absolute inset-x-0 flex flex-col items-center",
          role === "worker" ? "top-[41px]" : "top-[54px]")}>
          <span className={cn("max-w-full truncate rounded-md border border-border/80 bg-card/95 px-1.5 py-0.5 text-[11px] font-medium text-foreground shadow-sm",
            active && "border-sky-500/70 text-sky-800 dark:text-sky-200")}>{label}</span>
          <span className="rounded bg-card/90 px-1 text-[10px] text-muted-foreground">
            <span className="capitalize">{state}</span>{intentId && ` · Intent #${intentId}`}
          </span>
        </span>
      </button>
    </div>
  );
}

const agentNodeTypes = { agent: AgentSphere };

function AgentMap({ agents, loaded, selected, onSelect }: {
  agents: LiveAgent[];
  loaded: boolean;
  selected?: string;
  onSelect: (session: string) => void;
}) {
  const main = agents.find((item) => item.worker === "mainagent");
  const planner = agents.find((item) => item.worker === "planner");
  const satellites = agents.filter((item) => item !== main && item !== planner);
  const [page, setPage] = React.useState(0);
  const [positions, setPositions] = React.useState<Record<string, XYPosition>>({});
  const pageSize = satellitePositions.length;
  const lastPage = Math.max(0, Math.ceil(satellites.length / pageSize) - 1);
  const shownPage = Math.min(page, lastPage);
  const selectedSatellite = satellites.findIndex((item) => item.session === selected);
  React.useEffect(() => {
    if (selectedSatellite >= 0) setPage(Math.floor(selectedSatellite / pageSize));
  }, [selectedSatellite, pageSize]);
  const shown = satellites.slice(shownPage * pageSize, (shownPage + 1) * pageSize);

  function makeNode(id: string, role: AgentMapNode["data"]["role"], initialPosition: XYPosition, agent?: LiveAgent): AgentMapNode {
    const label = agent ? labelFor(agent) : role === "main" ? "Main Agent" : "Planner";
    return {
      id,
      type: "agent",
      ...nodeSize,
      measured: nodeSize,
      handles: sphereAnchors,
      position: positions[id] ?? initialPosition,
      draggable: true,
      selectable: false,
      data: {
        role,
        label,
        state: agent?.state ?? "idle",
        intentId: agent?.intent_id,
        active: !!agent && agent.session === selected,
        activate: agent ? () => onSelect(agent.session) : undefined,
      },
    };
  }
  const nodes = [
    makeNode("main", "main", center, main),
    ...(planner ? [makeNode("plan", "planner", plannerPosition, planner)] : []),
    ...shown.map((agent, index) => makeNode(agent.session, agent.worker === "mainagent" ? "main" : "worker", satellitePositions[index], agent)),
  ];
  const edges: Edge[] = nodes.slice(1).map(({ id, data }) => ({
    id: `main-${id}`,
    source: "main",
    sourceHandle: "out",
    target: id,
    targetHandle: "in",
    type: "straight",
    selectable: false,
    style: {
      stroke: data.active || data.state === "running" ? "#2988be" : "#8196ad",
      strokeWidth: data.active ? 2 : 1.4,
      strokeDasharray: data.state === "idle" ? "4 5" : undefined,
    },
  }));

  const onNodesChange: OnNodesChange<AgentMapNode> = React.useCallback((changes) => {
    for (const change of changes) {
      if (change.type === "position" && change.position) {
        const position = change.position;
        setPositions((previous) => ({ ...previous, [change.id]: position }));
      }
    }
  }, []);

  return (
    <section aria-label="Agent map" className="overflow-hidden rounded-xl border bg-card text-card-foreground">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
        <h3 className="text-sm font-medium">Agent map</h3>
        <ul className="flex flex-wrap gap-3 text-xs">
          {([["main", "Main Agent"], ...(planner ? [["planner", "Planner"]] : []), ["worker", "Worker"]] as Array<[AgentRole, string]>).map(([role, label]) => (
            <li key={role} className="flex items-center gap-1.5 text-muted-foreground">
              <span className={cn("size-2.5 rounded-full", sphere.sphere, sphere[role])} aria-hidden="true" />
              {label}
            </li>
          ))}
        </ul>
      </div>
      <div className="relative h-[clamp(22rem,45vw,35rem)] w-full overflow-hidden">
        <ReactFlow<AgentMapNode>
          key={loaded ? "loaded" : "loading"}
          className="!bg-[#f0f2f7] dark:!bg-neutral-950"
          nodes={nodes}
          edges={edges}
          nodeTypes={agentNodeTypes}
          nodeOrigin={sphereOrigin}
          onNodesChange={onNodesChange}
          onNodeClick={(_, node) => node.data.activate?.()}
          nodeDragThreshold={4}
          nodeClickDistance={4}
          nodesConnectable={false}
          nodesFocusable={false}
          edgesFocusable={false}
          zoomOnDoubleClick={false}
          onInit={(map) => { void map.fitBounds({ x: -244, y: -260, width: 488, height: 520 }, { padding: 0.02 }); }}
          minZoom={0.25}
          maxZoom={2}
          proOptions={{ hideAttribution: true }}
        >
          <Background variant={BackgroundVariant.Dots} gap={16} size={1} className="text-neutral-400/50 dark:text-neutral-700/60" />
          <Controls position="bottom-right" showInteractive={false} className="!rounded-lg !border !shadow-sm [&>button]:!border-border [&>button]:!bg-card [&>button:hover]:!bg-accent [&_svg]:!fill-foreground" />
        </ReactFlow>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 border-t px-4 py-2 text-xs text-muted-foreground">
        <span>Drag agents to move them. Drag the background to pan.</span>
        {lastPage > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <span>Page {shownPage + 1} of {lastPage + 1}</span>
            <Button variant="ghost" size="sm"
              disabled={shownPage === 0} onClick={() => setPage(shownPage - 1)}>Previous</Button>
            <Button variant="ghost" size="sm"
              disabled={shownPage === lastPage} onClick={() => setPage(shownPage + 1)}>Next</Button>
          </div>
        )}
      </div>
    </section>
  );
}

function AgentTimeline({ agents, now, selected, onSelect }: {
  agents: LiveAgent[];
  now: number;
  selected?: string;
  onSelect: (session: string) => void;
}) {
  const runs = agents.map((agent) => ({
    agent,
    start: Date.parse(agent.started_at),
    end: runEnd(agent, now),
  })).filter(({ start, end }) => Number.isFinite(start) && Number.isFinite(end))
    .map((run) => ({ ...run, end: Math.max(run.start + 1000, run.end) }));
  if (!runs.length) return null;
  // Use only the union of actual run intervals as the horizontal time axis.
  // Long idle periods between runs take no space, while overlapping runs stay
  // aligned at the same point in time.
  const intervals: Array<{ start: number; end: number; offset: number }> = [];
  for (const run of [...runs].sort((a, b) => a.start - b.start)) {
    const last = intervals.at(-1);
    if (last && run.start <= last.end) last.end = Math.max(last.end, run.end);
    else intervals.push({ start: run.start, end: run.end, offset: 0 });
  }
  let activeDuration = 0;
  for (const interval of intervals) {
    interval.offset = activeDuration;
    activeDuration += interval.end - interval.start;
  }
  const compressedTime = (time: number) => {
    for (const interval of intervals) {
      if (time <= interval.end) return interval.offset + Math.max(0, time - interval.start);
    }
    return activeDuration;
  };
  const min = intervals[0].start;
  const max = intervals[intervals.length - 1].end;

  return (
    <section className="space-y-2 rounded-lg border bg-muted/20 p-3" aria-label="Agent timeline">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-medium">Agent timeline</h3>
        <ul className="flex flex-wrap gap-3 text-xs">
          {(["running", "finished", "interrupted"] as const).map((state) => (
            <li key={state} className="flex items-center gap-1.5 capitalize text-muted-foreground">
              <span className={cn("size-2 rounded-full", agentStateColor[state])} aria-hidden="true" />
              {state}
            </li>
          ))}
        </ul>
      </div>
      <div className="max-h-52 space-y-0.5 overflow-y-auto">
        {runs.map(({ agent, start, end }) => (
          <button key={agent.session} type="button" aria-pressed={agent.session === selected}
            aria-label={`${labelFor(agent)}, ${agent.state}, ${runtime(agent, now)}`}
            title={`${displayTime(agent.started_at)} · ${runtime(agent, now)}`}
            onClick={() => onSelect(agent.session)}
            className={cn("grid w-full grid-cols-[minmax(5.5rem,1fr)_minmax(0,4fr)] items-center gap-2 rounded px-2 py-1.5 text-left hover:bg-muted/60",
              agent.session === selected && "bg-muted")}>
            <span className="truncate text-xs font-medium">{labelFor(agent)}</span>
            <span className="relative h-3 overflow-hidden rounded bg-background">
              <span className="absolute inset-y-0 left-1/4 border-l border-border/70" />
              <span className="absolute inset-y-0 left-1/2 border-l border-border/70" />
              <span className="absolute inset-y-0 left-3/4 border-l border-border/70" />
              <span className={cn("absolute inset-y-0.5 min-w-1.5 rounded-sm", agentStateColor[agent.state])}
                style={{
                  left: `${Math.min(99, 100 * compressedTime(start) / activeDuration)}%`,
                  width: `${100 * (compressedTime(end) - compressedTime(start)) / activeDuration}%`,
                }} />
            </span>
          </button>
        ))}
      </div>
      <div className="flex justify-between gap-3 text-xs tabular-nums text-muted-foreground">
        <span>{displayTime(new Date(min).toISOString())}</span>
        {intervals.length > 1 && <span>Idle gaps omitted</span>}
        <span>{displayTime(new Date(max).toISOString())}</span>
      </div>
    </section>
  );
}

function belongsTo(event: Activity, session: string) {
  if (session === "plan") return event.worker === "planner" && !event.intent_id;
  if (session.startsWith("main:")) {
    return event.worker === "mainagent" && (event.main_seg ?? 0) === Number(session.slice(5));
  }
  return event.intent_id === session.slice(7);
}

function mergeActivity(previous: Activity[], incoming: Activity[]) {
  return [...new Map([...previous, ...incoming].map((row) => [row.seq, row])).values()]
    .sort((a, b) => a.seq - b.seq);
}

type ProcessRun = { id: string; start?: Activity; end?: Activity; output: Activity[] };
type ProcessFilter = "all" | "running" | "failed";

const processFilters: { value: ProcessFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "running", label: "Running" },
  { value: "failed", label: "Failed" },
];

function processStatus(run: ProcessRun) {
  const code = run.end?.metadata?.exit_code;
  if (!run.end) return "Running";
  if (code === undefined) return run.end.summary;
  return code < 0 ? "Terminated" : `Exit ${code}`;
}

function failedProcess(run: ProcessRun) {
  return Boolean(run.end && (run.end.is_error || (run.end.metadata?.exit_code ?? 0) !== 0));
}

function processLabel(run: ProcessRun) {
  const summary = run.start?.summary;
  if (!summary) return "Command start outside this page";
  try {
    const args: unknown = JSON.parse(summary);
    if (Array.isArray(args) && args.every((part) => typeof part === "string")) {
      const shellFlags = args.findIndex((part, index) => index > 0 && /^-[a-z]*c$/i.test(part));
      if (shellFlags > 0 && args.length === shellFlags + 2) return args[shellFlags + 1];
      return args.join(" ");
    }
  } catch {
    // Some command previews are redacted before storage.
  }
  return summary;
}

function processRuns(rows: Activity[]) {
  const runs = new Map<string, ProcessRun>();
  for (const event of rows) {
    const id = event.tool_use_id;
    if (!id || !event.kind.startsWith("process_")) continue;
    const run = runs.get(id) ?? { id, output: [] };
    runs.set(id, run);
    if (event.kind === "process_start") run.start = event;
    if (event.kind === "process_exit") run.end = event;
    if (event.kind === "process_output") run.output.push(event);
  }
  return [...runs.values()].reverse();
}

function ProcessCard({ run }: { run: ProcessRun }) {
  const outputRef = React.useRef<HTMLDivElement>(null);
  const followOutput = React.useRef(true);
  React.useEffect(() => {
    const output = outputRef.current;
    if (output && followOutput.current) output.scrollTop = output.scrollHeight;
  }, [run.output.length]);
  return (
    <article className="min-w-0 space-y-2 rounded-md border border-slate-700 bg-slate-950 p-3 text-slate-200">
      <header className="flex flex-wrap items-center justify-between gap-2 text-xs">
        <span className="font-medium">{run.start ? displayTime(run.start.ts) : "Command start outside this page"}</span>
        <span className={cn("font-medium", failedProcess(run) ? "text-rose-300" : run.end ? "text-emerald-300" : "text-sky-300")}>
          {processStatus(run)}
        </span>
      </header>
      {run.start && <pre className="max-h-[calc(8lh_+_1rem)] overflow-auto whitespace-pre-wrap break-all rounded bg-slate-900 p-2 text-xs text-sky-200">{processLabel(run)}</pre>}
      {run.output.length > 0 ? (
        <>
        <div ref={outputRef} className="h-64 overflow-auto rounded-md bg-slate-900/75" aria-label="Process output" tabIndex={0}
          onScroll={(event) => {
            const output = event.currentTarget;
            followOutput.current = output.scrollHeight - output.clientHeight - output.scrollTop <= 16;
          }}>
          {run.output.map((row) => (
            <div key={row.seq} className="grid grid-cols-[3.5rem_minmax(0,1fr)] gap-2 px-2 py-0.5">
              <span className={cn("font-mono text-xs", row.metadata?.stream === "stderr" ? "text-amber-300" : "text-slate-400")}>
                {row.metadata?.stream}
              </span>
              <pre className="whitespace-pre-wrap break-all text-xs">{row.summary}</pre>
            </div>
          ))}
        </div>
        <div className="flex justify-end">
          <button type="button" className="rounded px-2 py-1 text-xs text-sky-200 hover:bg-slate-800"
            onClick={() => {
              followOutput.current = true;
              const output = outputRef.current;
              if (output) output.scrollTop = output.scrollHeight;
            }}>Jump to end</button>
        </div>
        </>
      ) : <p className="text-xs text-slate-400">{run.end ? "No process output recorded." : "Waiting for output…"}</p>}
      {run.end?.metadata?.truncated && <p className="text-xs text-amber-300">Terminal capture limit reached.</p>}
    </article>
  );
}

function WorkerResult({ taskId, result }: { taskId: string; result: Activity }) {
  const [loading, setLoading] = React.useState(false);
  const [detail, setDetail] = React.useState<string>();
  const [error, setError] = React.useState(false);

  async function showDetail() {
    setLoading(true);
    setError(false);
    try {
      const response = await api.activityDetail(result.seq, taskId);
      setDetail(response.detail || result.summary || "No text recorded.");
    } catch {
      setError(true);
    } finally {
      setLoading(false);
    }
  }

  return (
    <section className="space-y-2 rounded-lg border bg-card p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-medium">{result.is_error ? "Worker error" : "Worker result"}</h3>
        <time dateTime={result.ts} className="text-xs text-muted-foreground">{displayTime(result.ts)}</time>
      </div>
      <p className="max-h-64 overflow-auto whitespace-pre-wrap break-words text-sm">
        {detail ?? (result.summary || "No summary recorded.")}
      </p>
      {error && <p role="alert" className="text-xs text-destructive">Could not load the full result.</p>}
      {detail === undefined && (
        <Button size="sm" variant="outline" disabled={loading} onClick={() => void showDetail()}>
          {loading ? "Loading…" : error ? "Retry" : "Show full result"}
        </Button>
      )}
    </section>
  );
}

function AgentDetail({ taskId, session }: { taskId: string; session: string }) {
  const [rows, setRows] = React.useState<Activity[]>([]);
  const [connected, setConnected] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [older, setOlder] = React.useState(0);
  const [paging, setPaging] = React.useState(false);
  const [filter, setFilter] = React.useState<ProcessFilter>("all");
  const [selectedRun, setSelectedRun] = React.useState<string>();
  const historyRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    let active = true;
    let source: EventSource | undefined;
    api.activityHistory(taskId, session, 0, historyLimit).then((history) => {
      if (!active) return;
      setRows(history.items.filter((event) => belongsTo(event, session)));
      setOlder(history.hasMore ? history.earliestCursor : 0);
      if (MOCK) return;
      const params = new URLSearchParams({ task: taskId, since: String(history.snapshotCursor) });
      if (session.startsWith("intent:")) params.set("intent", session.slice(7));
      source = new EventSource(sseUrl(`/api/exploration/activity/stream?${params}`));
      source.onopen = () => setConnected(true);
      source.onerror = () => setConnected(false);
      source.onmessage = ({ data }) => {
        try {
          const event = JSON.parse(data) as Activity;
          if (belongsTo(event, session)) setRows((old) => mergeActivity(old, [event]));
        } catch {
          // Skip malformed frames while keeping the event connection open.
        }
      };
    }).catch(() => { if (active) setError("Could not load agent history."); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; source?.close(); };
  }, [taskId, session]);

  async function loadOlder() {
    if (!older || paging) return;
    setPaging(true);
    try {
      const history = await api.activityHistory(taskId, session, older, historyLimit);
      setRows((old) => mergeActivity(old, history.items.filter((event) => belongsTo(event, session))));
      setOlder(history.hasMore ? history.earliestCursor : 0);
      setError("");
    } catch {
      setError("Could not load older activity.");
    } finally {
      setPaging(false);
    }
  }

  const runs = React.useMemo(() => processRuns(rows), [rows]);
  const filtered = runs.filter((run) =>
    filter === "all" || (filter === "running" ? !run.end : failedProcess(run)),
  );
  const current = filtered.find((run) => run.id === selectedRun) ?? filtered[0];
  const latestRunId = runs[0]?.id;

  React.useEffect(() => {
    if (selectedRun === undefined && historyRef.current) historyRef.current.scrollTop = 0;
  }, [latestRunId, selectedRun]);
  const results = session.startsWith("intent:") ? rows.filter((row) => row.kind === "result") : [];
  const result = results[results.length - 1];
  const recent = rows.filter((row) => (row.kind === "result" || row.kind === "text") && row.seq !== result?.seq).slice(-5).reverse();
  return (
    <section className="min-w-0 space-y-3 rounded-lg border bg-muted/20 p-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-medium"><TerminalIcon className="size-4" /> Live terminal</h3>
        <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span className={cn("size-2 rounded-full", connected ? "bg-emerald-500" : "bg-slate-400")} aria-hidden="true" />
          {connected ? "Connected" : loading ? "Connecting…" : "History view"}
        </span>
      </div>
      {result && <WorkerResult key={result.seq} taskId={taskId} result={result} />}
      {error && <p className="text-sm text-destructive">{error}</p>}
      {!loading && (
        <section aria-label="Command history" className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-sm font-medium">Command history</h4>
            <div className="flex flex-wrap items-center gap-1" aria-label="Filter commands">
              {processFilters.map((item) => (
                <Button key={item.value} size="sm" variant={filter === item.value ? "secondary" : "ghost"}
                  aria-pressed={filter === item.value} onClick={() => {
                    setFilter(item.value);
                    if (historyRef.current) historyRef.current.scrollTop = 0;
                  }}>{item.label}</Button>
              ))}
              <Button size="sm" variant="outline" disabled={!runs.length} onClick={() => {
                setFilter("all");
                setSelectedRun(undefined);
                if (historyRef.current) historyRef.current.scrollTop = 0;
              }}>Jump to latest</Button>
            </div>
          </div>
          {filtered.length ? (
            <div ref={historyRef} className="max-h-44 overflow-auto rounded-md border bg-card">
              {filtered.map((run) => {
                const time = run.start?.ts ?? run.output[0]?.ts ?? run.end?.ts;
                return (
                  <button key={run.id} type="button" aria-pressed={run.id === current?.id}
                    onClick={() => setSelectedRun(run.id)}
                    className={cn("grid w-full grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-2 border-b px-2.5 py-2 text-left text-xs last:border-b-0 hover:bg-muted/70",
                      run.id === current?.id && "border-l-2 border-l-sky-500 bg-muted")}>
                    <span className="tabular-nums text-muted-foreground">{time ? displayTime(time) : "—"}</span>
                    <span className="truncate font-mono" title={processLabel(run)}>{processLabel(run)}</span>
                    <span className={cn("whitespace-nowrap", failedProcess(run) ? "text-destructive" : !run.end ? "text-sky-600 dark:text-sky-300" : "text-muted-foreground")}>
                      {processStatus(run)}
                    </span>
                  </button>
                );
              })}
            </div>
          ) : <p className="text-sm text-muted-foreground">{runs.length ? "No commands match this filter." : "No commands recorded for this session."}</p>}
          {!!older && <Button size="sm" variant="outline" disabled={paging} onClick={() => void loadOlder()}>Load older activity</Button>}
        </section>
      )}
      {current && <ProcessCard key={current.id} run={current} />}
      {recent.length > 0 && (
        <div className="space-y-2 border-t pt-3">
          <h3 className="text-sm font-medium">Agent messages</h3>
          {recent.map((row) => (
            <p key={row.seq} className="whitespace-pre-wrap break-words text-xs text-muted-foreground">
              <time dateTime={row.ts}>{displayTime(row.ts)}</time> · {row.summary}
            </p>
          ))}
        </div>
      )}
    </section>
  );
}

export function LiveAgents({ taskId, intents }: { taskId: string; intents: TaskNode[] }) {
  const [agents, setAgents] = React.useState<LiveAgent[]>([]);
  const [round, setRound] = React.useState<PlannerRound>();
  const [selected, setSelected] = React.useState("");
  const [now, setNow] = React.useState(Date.now);
  const [loaded, setLoaded] = React.useState(false);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    let active = true;
    let pending = false;
    async function refresh() {
      if (pending) return;
      pending = true;
      try {
        const state = await api.liveAgents(taskId);
        if (active) {
          setAgents(state.agents);
          setRound(state.round);
          setError("");
        }
      } catch {
        if (active) setError("Could not refresh agent activity.");
      } finally {
        pending = false;
        if (active) setLoaded(true);
      }
    }
    void refresh();
    const refreshTimer = window.setInterval(() => void refresh(), 3000);
    const clockTimer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => { active = false; clearInterval(refreshTimer); clearInterval(clockTimer); };
  }, [taskId]);

  const current = agents.find((item) => item.session === selected) ?? agents[0];
  const running = agents.filter((item) => item.state === "running").length;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          Live agents <span className="text-xs font-normal text-muted-foreground">{running} running</span>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        {error && <p className="text-sm text-destructive">{error}</p>}
        {round && (
          <section aria-label="Main agent review status" className="grid gap-2 rounded-lg border bg-muted/20 p-3 text-xs sm:grid-cols-2 lg:grid-cols-5">
            <div><div className="text-muted-foreground">Graph</div><div className="font-mono">rev {round.graph_revision || "—"}</div></div>
            <div><div className="text-muted-foreground">Nodes / edges</div><div className="font-mono tabular-nums">{round.node_count} / {round.edge_count}</div></div>
            <div><div className="text-muted-foreground">Input tokens (est.)</div><div className="font-mono tabular-nums">{round.input_tokens_estimated.toLocaleString("en-US")}</div></div>
            <div><div className="text-muted-foreground">Provider usage</div><div className="font-mono tabular-nums">{round.provider_input_tokens.toLocaleString("en-US")} in · {round.provider_output_tokens.toLocaleString("en-US")} out</div></div>
            <div><div className="text-muted-foreground">Last round</div>
              <div className={cn("font-medium capitalize", round.error && "text-destructive")}>{round.status}{round.error ? ` · ${round.error}` : ""}</div>
            </div>
          </section>
        )}
        <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)]">
          <div className="min-w-0 space-y-3">
            <AgentMap agents={agents} loaded={loaded} selected={current?.session} onSelect={setSelected} />
            {agents.length > 0 && (
              <details>
                <summary className="cursor-pointer text-sm text-muted-foreground">View agent timeline</summary>
                <div className="mt-2">
                  <AgentTimeline agents={agents} now={now} selected={current?.session} onSelect={setSelected} />
                </div>
              </details>
            )}
          </div>
          <div className="min-w-0 space-y-3">
            {current ? (
              <>
                <div className="flex flex-wrap items-start justify-between gap-2 rounded-md border px-3 py-2.5">
                  <div className="min-w-0 space-y-0.5">
                    <h3 className="text-sm font-medium">{labelFor(current)} <span className="font-normal capitalize text-muted-foreground">· {current.role ?? "worker"}</span></h3>
                    <p className="break-words text-xs text-muted-foreground">{current.assigned_work || taskFor(current, intents)}</p>
                    {current.last_report && <p className="line-clamp-2 break-words text-xs text-muted-foreground">Last report: {current.last_report}</p>}
                    {current.last_error && <p role="alert" className="break-words text-xs text-destructive">Error: {current.last_error}</p>}
                  </div>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    <span className="flex items-center gap-1.5 capitalize">
                      <span className={cn("size-2 rounded-full", agentStateColor[current.state])} aria-hidden="true" />{current.state}
                    </span>
                    {current.tool && <span>{current.tool}</span>}
                    <span>{runtime(current, now)}</span>
                    <span>Last activity {displayTime(current.last_at)}</span>
                  </div>
                </div>
                <AgentDetail key={current.session} taskId={taskId} session={current.session} />
              </>
            ) : (
              <div className="space-y-2 rounded-lg border bg-muted/20 p-3">
                <h3 className="flex items-center gap-2 text-sm font-medium"><TerminalIcon className="size-4" /> Live terminal</h3>
                <p className="text-sm text-muted-foreground">{loaded ? "No agent runs recorded." : "Loading agents…"}</p>
              </div>
            )}
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
