"use client";

import * as React from "react";
import {
  RadioIcon,
  SearchIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  Loader2Icon,
  XIcon,
  Trash2Icon,
  CopyIcon,
  CheckIcon,
  Maximize2Icon,
  Minimize2Icon,
} from "lucide-react";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";

import { Card } from "@/components/ui/card";
import { TaskAnalysisExport } from "@/components/task-analysis-export";
import { Markdown } from "@/components/markdown";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import { api } from "@/lib/api";
import type { LLMRecordItem, LLMRecordDetail, LLMTask, LLMConversation } from "@/lib/types";

function fmtTime(ts: string) {
  return new Date(ts).toLocaleString("en-US", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

function fmtLatency(ms: number) {
  if (ms < 1000) return `${ms}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function fmtTokens(n: number) {
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}

function tryFormatJSON(s: string): string {
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return s;
  }
}

type RecordedBlock = { type?: string; text?: string; thinking?: string; name?: string; input?: unknown; content?: RecordedBlock[]; is_error?: boolean };
type RecordedMessage = { role?: string; content?: RecordedBlock[] };
type RecordedRequest = { system?: string[]; messages?: RecordedMessage[]; tools?: string[]; max_tokens?: number };
type RecordedResponse = { text?: string; thinking?: string; stop_reason?: string };

function parseRecord<T>(value: string | undefined): T | null {
  if (!value) return null;
  try { return JSON.parse(value) as T; } catch { return null; }
}

function blockText(block: RecordedBlock): string {
  if (block.type === "text") return block.text ?? "";
  if (block.type === "thinking") return block.thinking ?? "";
  if (block.type === "tool_use") return `Tool call: ${block.name ?? "unknown"}\n${JSON.stringify(block.input ?? {}, null, 2)}`;
  if (block.type === "tool_result") return `${block.is_error ? "Tool error" : "Tool result"}: ${(block.content ?? []).map(blockText).join("\n")}`;
  return `[${block.type ?? "content"}]`;
}

function ReadableRequest({ raw }: { raw?: string }) {
  const request = React.useMemo(() => parseRecord<RecordedRequest>(raw), [raw]);
  const [showAll, setShowAll] = React.useState(false);
  React.useEffect(() => setShowAll(false), [raw]);
  if (!request || !Array.isArray(request.messages)) return <pre className="whitespace-pre-wrap break-words p-4 text-sm">{raw || "(empty)"}</pre>;
  const latestUserIndex = request.messages.findLastIndex((message) => message.role === "user");
  const latestUser = latestUserIndex >= 0 ? request.messages[latestUserIndex] : null;
  const context = request.messages.filter((_, index) => index !== latestUserIndex);
  const messages = showAll ? context : context.slice(-8);
  return (
    <div className="space-y-3 p-3 text-sm">
      <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
        <Badge variant="outline">{request.messages.length} messages</Badge>
        {request.tools?.length ? <Badge variant="outline">{request.tools.length} tools</Badge> : null}
        {request.max_tokens ? <Badge variant="outline">Max output {request.max_tokens}</Badge> : null}
      </div>
      {latestUser && (
        <div className="rounded-md border border-primary/30 bg-primary/5 p-3">
          <p className="mb-2 text-xs font-semibold uppercase tracking-wide text-primary">Latest user message</p>
          {(latestUser.content ?? []).map((block, index) => (
            <pre key={index} className="whitespace-pre-wrap break-words font-sans text-sm">{blockText(block)}</pre>
          ))}
        </div>
      )}
      {!!request.system?.length && (
        <details className="rounded-md border p-3">
          <summary className="cursor-pointer font-medium">System instructions ({request.system.length})</summary>
          <pre className="mt-3 whitespace-pre-wrap break-words text-xs">{request.system.join("\n\n")}</pre>
        </details>
      )}
      {context.length > 0 && <p className="text-xs font-medium text-muted-foreground">Earlier context</p>}
      {!showAll && context.length > 8 && (
        <Button variant="outline" size="sm" onClick={() => setShowAll(true)}>Show all {context.length} earlier messages</Button>
      )}
      {messages.map((message, index) => (
        <div key={`${showAll ? 0 : context.length - messages.length}-${index}`} className="rounded-md border p-3">
          <p className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{message.role || "message"}</p>
          <div className="space-y-2">
            {(message.content ?? []).map((block, blockIndex) => (
              <pre key={blockIndex} className="whitespace-pre-wrap break-words font-sans text-sm">{blockText(block)}</pre>
            ))}
          </div>
        </div>
      ))}
    </div>
  );
}

function ReadableResponse({ raw }: { raw?: string }) {
  const response = React.useMemo(() => parseRecord<RecordedResponse>(raw), [raw]);
  return (
    <div className="space-y-3 p-4 text-sm">
      {response?.text ? <Markdown text={response.text} /> : <p className="text-muted-foreground">No response text was recorded.</p>}
      {response?.thinking && (
        <details className="rounded-md border p-3">
          <summary className="cursor-pointer font-medium">Thinking</summary>
          <pre className="mt-3 whitespace-pre-wrap break-words text-xs">{response.thinking}</pre>
        </details>
      )}
      {response?.stop_reason && <p className="text-xs text-muted-foreground">Stop reason: {response.stop_reason}</p>}
    </div>
  );
}

// Small button that copies the text in the current pane. Shows a brief checkmark after copying. Disabled when text is empty/only placeholders.
function CopyButton({ text, label = "Copy content" }: { text: string; label?: string }) {
  const [copied, setCopied] = React.useState(false);
  const timer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  React.useEffect(() => () => { if (timer.current) clearTimeout(timer.current); }, []);

  const disabled = !text;
  const copy = async () => {
    if (disabled) return;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      // navigator.clipboard is unavailable in non-secure contexts (e.g. http LAN); fall back to execCommand.
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      try { document.execCommand("copy"); } catch { /* ignore: stay silent if unsupported */ }
      document.body.removeChild(ta);
    }
    setCopied(true);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setCopied(false), 1500);
  };

  return (
    <Button
      variant="ghost"
      size="icon"
      className="size-5 shrink-0"
      disabled={disabled}
      title={copied ? "Copied" : label}
      onClick={copy}
    >
      {copied ? <CheckIcon className="size-3 text-emerald-600" /> : <CopyIcon className="size-3" />}
    </Button>
  );
}

const PAGE_SIZES = [25, 50, 100];

export default function LLMRecordsPage() {
  const [page, setPage] = React.useState(0);
  const [size, setSize] = React.useState(50);
  const [session, setSession] = React.useState("");
  const [sessionQ, setSessionQ] = React.useState("");
  const [model, setModel] = React.useState("");

  const [records, setRecords] = React.useState<LLMRecordItem[]>([]);
  const [total, setTotal] = React.useState(0);
  const [loading, setLoading] = React.useState(false);

  // Recording on/off toggle (settings.llm_record; default off). When off the
  // backend records nothing.
  const [recEnabled, setRecEnabled] = React.useState(false);
  const [recBusy, setRecBusy] = React.useState(false);

  // Inline detail panel (Burp-style split, not a dialog)
  const [selected, setSelected] = React.useState<LLMRecordItem | null>(null);
  const [detail, setDetail] = React.useState<LLMRecordDetail | null>(null);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [viewMode, setViewMode] = React.useState<"readable" | "json" | "raw">("readable");
  const [expanded, setExpanded] = React.useState(false);

  const hasRaw = !!(detail?.raw_request || detail?.raw_response);
  const showRaw = viewMode === "raw" && hasRaw;
  React.useEffect(() => {
    if (viewMode === "raw" && detail && !hasRaw) setViewMode("readable");
  }, [viewMode, detail, hasRaw]);
  const reqText = showRaw
    ? detail?.raw_request && tryFormatJSON(detail.raw_request)
    : detail?.request_body && tryFormatJSON(detail.request_body);
  const respText = showRaw
    ? detail?.raw_response
    : detail?.response_body && tryFormatJSON(detail.response_body);

  // Exact task or ordinary chat selection for filtering and deletion.
  const [tasks, setTasks] = React.useState<LLMTask[]>([]);
  const [conversations, setConversations] = React.useState<LLMConversation[]>([]);
  const [pickedTask, setPickedTask] = React.useState("");
  const [pickedChat, setPickedChat] = React.useState("");
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [deleteKind, setDeleteKind] = React.useState<"task" | "chat">("task");
  const [deleteError, setDeleteError] = React.useState("");
  const [deleting, setDeleting] = React.useState(false);
  const [reloadTick, setReloadTick] = React.useState(0); // manual refetch trigger

  // Load recording toggle state on mount.
  React.useEffect(() => {
    let alive = true;
    api
      .settings()
      .then((s) => { if (alive) setRecEnabled(!!s.llm_record); })
      .catch(() => {});
    return () => { alive = false; };
  }, []);

  const toggleRecording = async (on: boolean) => {
    setRecBusy(true);
    setRecEnabled(on); // optimistic
    try {
      const s = await api.setSettings({ llm_record: on });
      setRecEnabled(!!s.llm_record);
    } catch {
      setRecEnabled(!on); // revert on failure
    } finally {
      setRecBusy(false);
    }
  };

  // Debounce session filter.
  React.useEffect(() => {
    const t = setTimeout(() => setSessionQ(session.trim()), 300);
    return () => clearTimeout(t);
  }, [session]);

  // Reset page on filter change.
  React.useEffect(() => {
    setPage(0);
  }, [sessionQ, model, size, pickedTask, pickedChat]);

  // Load list.
  React.useEffect(() => {
    let alive = true;
    setLoading(true);
    api
      .llmRecords({ model: model || undefined, session: sessionQ || undefined, task: pickedTask || undefined, conversation: pickedChat || undefined, page, size })
      .then((r) => {
        if (!alive) return;
        setRecords(r.records ?? []);
        setTotal(r.total ?? 0);
      })
      .catch(() => {})
      .finally(() => alive && setLoading(false));
    api
      .llmTasks()
      .then((r) => { if (alive) setTasks(r.tasks ?? []); })
      .catch(() => {});
    api
      .llmConversations()
      .then((r) => { if (alive) setConversations(r.conversations ?? []); })
      .catch(() => {});
    return () => { alive = false; };
  }, [page, size, sessionQ, model, pickedTask, pickedChat, reloadTick]);

  // Delete only the selected task or ordinary chat records, then refetch.
  const confirmDelete = () => {
    setDeleting(true);
    setDeleteError("");
    (deleteKind === "task" ? api.llmRecordsDeleteTask(pickedTask) : api.llmRecordsDeleteConversation(pickedChat))
      .then(() => {
        setDeleteOpen(false);
        setSelected(null);
        setDetail(null);
        if (deleteKind === "task") setPickedTask("");
        else setPickedChat("");
        setPage(0);
        setReloadTick((t) => t + 1);
      })
      .catch((error: Error) => setDeleteError(error.message))
      .finally(() => setDeleting(false));
  };

  // Lazy-load full request/response when a row is selected.
  React.useEffect(() => {
    if (!selected) {
      setDetail(null);
      setExpanded(false);
      return;
    }
    let alive = true;
    setDetailLoading(true);
    setDetail(null);
    api
      .llmRecordDetail(selected.id)
      .then((d) => { if (alive) setDetail(d); })
      .catch(() => {})
      .finally(() => { if (alive) setDetailLoading(false); });
    return () => { alive = false; };
  }, [selected]);

  React.useEffect(() => {
    if (!expanded) return;
    const close = (event: KeyboardEvent) => { if (event.key === "Escape") setExpanded(false); };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [expanded]);

  const totalPages = Math.max(1, Math.ceil(total / size));
  const rangeStart = total === 0 ? 0 : page * size + 1;
  const rangeEnd = page * size + records.length;

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      {/* Header */}
      <div className="flex items-center justify-between gap-4">
        <div className="flex items-center gap-2">
          <RadioIcon className="h-5 w-5 text-muted-foreground" />
          <h1 className="text-xl font-semibold tracking-tight">LLM recording</h1>
          <Badge variant="secondary">{total}</Badge>
        </div>
      </div>

      {/* Toolbar */}
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative max-w-sm flex-1">
          <SearchIcon className="absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            placeholder="Search Session ID..."
            value={session}
            onChange={(e) => setSession(e.target.value)}
            className="h-8 pl-8"
          />
        </div>
        <Input
          placeholder="Model"
          className="h-8 w-48"
          value={model}
          onChange={(e) => setModel(e.target.value)}
        />
        <Select value={pickedTask || "all"} onValueChange={(value) => { setPickedTask(value === "all" ? "" : value); if (value !== "all") setPickedChat(""); }}>
          <SelectTrigger size="sm" className="w-56">
            <SelectValue placeholder="Select a task…" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All tasks</SelectItem>
            {tasks.length === 0 ? (
              <SelectItem value="__none__" disabled>
                No task records yet
              </SelectItem>
            ) : (
              tasks.map((t) => (
                <SelectItem key={t.task_id} value={t.task_id}>
                  <span className="font-mono">#{t.task_id}</span>
                  <span className="ml-2 text-muted-foreground"> ({t.count})</span>
                </SelectItem>
              ))
            )}
          </SelectContent>
        </Select>
        <Button
          variant="destructive"
          size="sm"
          className="h-8"
          disabled={!pickedTask || deleting}
          title={pickedTask ? undefined : "Select a task above first"}
          onClick={() => { setDeleteKind("task"); setDeleteError(""); setDeleteOpen(true); }}
        >
          <Trash2Icon className="size-3.5" />
          Delete task conversations
        </Button>
        {pickedTask && <TaskAnalysisExport taskId={pickedTask} />}
        <Select value={pickedChat || "all"} onValueChange={(value) => { setPickedChat(value === "all" ? "" : value); if (value !== "all") setPickedTask(""); }}>
          <SelectTrigger size="sm" className="w-64">
            <SelectValue placeholder="Select a chat…" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All chats</SelectItem>
            {conversations.length === 0 ? (
              <SelectItem value="__none__" disabled>No chat records yet</SelectItem>
            ) : (
              conversations.map((chat) => (
                <SelectItem key={chat.session_id} value={chat.session_id}>
                  {chat.title ? `${chat.title} · ` : ""}{chat.session_id} ({chat.count})
                </SelectItem>
              ))
            )}
          </SelectContent>
        </Select>
        <Button
          variant="destructive"
          size="sm"
          className="h-8"
          disabled={!pickedChat || deleting}
          title={pickedChat ? undefined : "Select a chat above first"}
          onClick={() => { setDeleteKind("chat"); setDeleteError(""); setDeleteOpen(true); }}
        >
          <Trash2Icon className="size-3.5" />
          Delete selected chat records
        </Button>
        <Select value={String(size)} onValueChange={(v) => setSize(Number(v))}>
          <SelectTrigger size="sm" className="w-28">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {PAGE_SIZES.map((n) => (
              <SelectItem key={n} value={String(n)}>
                {n} / page
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        {/* Recording on/off — off means no LLM calls are recorded */}
        <div className="flex items-center gap-2 rounded-md border px-2.5 py-1">
          <Switch
            id="llm-rec-toggle"
            size="sm"
            checked={recEnabled}
            onCheckedChange={toggleRecording}
            disabled={recBusy}
          />
          <label
            htmlFor="llm-rec-toggle"
            className={cn(
              "cursor-pointer text-xs font-medium select-none",
              recEnabled ? "text-foreground" : "text-muted-foreground",
            )}
          >
            {recEnabled ? "Recording" : "Off"}
          </label>
        </div>

        <div className="ml-auto flex items-center gap-2 text-xs text-muted-foreground">
          <span className="tabular-nums">
            {rangeStart}–{rangeEnd} / {total}
          </span>
          <Button
            variant="outline"
            size="icon"
            className="size-8"
            disabled={page <= 0}
            onClick={() => setPage((p) => Math.max(0, p - 1))}
          >
            <ChevronLeftIcon />
          </Button>
          <span className="tabular-nums">
            {page + 1} / {totalPages}
          </span>
          <Button
            variant="outline"
            size="icon"
            className="size-8"
            disabled={page + 1 >= totalPages}
            onClick={() => setPage((p) => Math.min(totalPages - 1, p + 1))}
          >
            <ChevronRightIcon />
          </Button>
        </div>
      </div>

      {/* History table + inline detail (Burp-style split) */}
      <div className="flex h-[calc(100vh-13rem)] min-h-0 flex-col gap-3">
        <Card className={cn("flex min-h-0 flex-1 flex-col overflow-hidden py-0", selected && "max-h-[38%]")}>
          <div className="min-h-0 flex-1 overflow-auto">
            <Table>
              <TableHeader className="sticky top-0 z-10 bg-card">
                <TableRow>
                  <TableHead className="w-[130px]">Time</TableHead>
                  <TableHead className="w-[130px]">Session</TableHead>
                  <TableHead className="w-[60px]">Task</TableHead>
                  <TableHead className="w-[90px]">Worker</TableHead>
                  <TableHead className="w-[100px]">Profile</TableHead>
                  <TableHead className="w-[140px]">Model</TableHead>
                  <TableHead className="w-[70px]">Latency</TableHead>
                  <TableHead className="w-[90px]">Tokens</TableHead>
                  <TableHead className="w-[60px]">Status</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {loading && records.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={9} className="py-12 text-center">
                      <Loader2Icon className="mx-auto h-5 w-5 animate-spin text-muted-foreground" />
                    </TableCell>
                  </TableRow>
                ) : records.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={9} className="py-12 text-center text-sm text-muted-foreground">
                      No LLM call records yet
                    </TableCell>
                  </TableRow>
                ) : (
                  records.map((rec) => (
                    <TableRow
                      key={rec.id}
                      className={cn(
                        "cursor-pointer",
                        selected?.id === rec.id && "bg-accent hover:bg-accent",
                      )}
                      onClick={() => setSelected(rec)}
                    >
                      <TableCell className="text-xs text-muted-foreground tabular-nums">
                        {fmtTime(rec.ts)}
                      </TableCell>
                      <TableCell className="max-w-[160px] truncate font-mono text-xs text-muted-foreground" title={rec.session_id}>
                        {rec.session_id || "-"}
                      </TableCell>
                      <TableCell className="text-xs font-mono text-muted-foreground">
                        {rec.task_id ? `#${rec.task_id}` : "-"}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline" className="text-xs font-mono">
                          {rec.worker || "-"}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        <span className="text-xs">{rec.profile_name || "-"}</span>
                      </TableCell>
                      <TableCell>
                        <span className="text-xs font-mono">{rec.model || "-"}</span>
                      </TableCell>
                      <TableCell>
                        <span className={cn("text-xs", rec.latency_ms > 30000 && "text-amber-500")}>
                          {fmtLatency(rec.latency_ms)}
                        </span>
                      </TableCell>
                      <TableCell>
                        <span className="text-xs">
                          {fmtTokens(rec.input_tokens)} / {fmtTokens(rec.output_tokens)}
                        </span>
                      </TableCell>
                      <TableCell>
                        {rec.status === "ok" ? (
                          <Badge variant="secondary" className="text-xs text-emerald-600">OK</Badge>
                        ) : (
                          <Badge variant="destructive" className="text-xs">Error</Badge>
                        )}
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        </Card>

        {selected && expanded && <div className="fixed inset-0 z-40 bg-black/50" onClick={() => setExpanded(false)} />}
        {/* Inline detail panel */}
        {selected && (
          <Card className={cn("flex min-h-0 flex-col overflow-hidden py-0", expanded ? "fixed inset-3 z-50 bg-card shadow-2xl" : "h-[62%]")}>
            {/* Detail header */}
            <div className="flex items-center gap-2 border-b px-3 py-2">
              <Badge variant="outline" className="text-xs font-mono">
                #{selected.id}
              </Badge>
              <Badge variant="outline" className="text-xs font-mono">
                {selected.profile_name || "-"}
              </Badge>
              <Badge variant="outline" className="text-xs font-mono">
                {selected.model || "-"}
              </Badge>
              {selected.task_id && (
                <Badge variant="outline" className="text-xs font-mono">
                  Task #{selected.task_id}
                </Badge>
              )}
              {!selected.task_id && selected.session_id && (
                <Badge variant="outline" className="text-xs font-mono">{selected.session_id}</Badge>
              )}
              <span className="text-xs text-muted-foreground">
                {fmtTime(selected.ts)}
              </span>
              <span className={cn("text-xs", selected.latency_ms > 30000 && "text-amber-500")}>
                {fmtLatency(selected.latency_ms)}
              </span>
              {selected.status === "ok" ? (
                <Badge variant="secondary" className="text-xs text-emerald-600">OK</Badge>
              ) : (
                <Badge variant="destructive" className="text-xs">Error</Badge>
              )}
              <div className="ml-auto flex shrink-0 items-center rounded-md border p-0.5">
                {(["readable", "json", "raw"] as const).map((mode) => (
                  <Button
                    key={mode}
                    variant={viewMode === mode ? "secondary" : "ghost"}
                    size="sm"
                    className="h-7 px-2 text-xs capitalize"
                    disabled={mode === "raw" && !hasRaw}
                    title={mode === "raw" && !hasRaw ? "No raw HTTP was captured for this record" : undefined}
                    onClick={() => setViewMode(mode)}
                  >
                    {mode}
                  </Button>
                ))}
              </div>
              <Button variant="ghost" size="icon" className="size-7 shrink-0" title={expanded ? "Collapse details" : "Expand details"} onClick={() => setExpanded((value) => !value)}>
                {expanded ? <Minimize2Icon /> : <Maximize2Icon />}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                className="size-7 shrink-0"
                onClick={() => setSelected(null)}
              >
                <XIcon />
              </Button>
            </div>
            {selected.error && <div className="border-b bg-destructive/5 px-3 py-2 text-sm text-destructive whitespace-pre-wrap break-words">{selected.error}</div>}
            {/* Request / Response split */}
            <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-2 divide-y lg:grid-cols-2 lg:grid-rows-1 lg:divide-x lg:divide-y-0">
              <div className="flex min-h-0 min-w-0 flex-col">
                <div className="flex items-center gap-2 border-b py-0.5 pr-1.5 pl-3 text-[11px] font-medium text-muted-foreground">
                  <span>Request{showRaw && " · raw"}</span>
                  <CopyButton text={reqText || ""} label={viewMode === "readable" ? "Copy full request JSON" : "Copy request"} />
                </div>
                <div className="min-h-0 flex-1 overflow-auto">
                  {detailLoading ? (
                    <div className="flex items-center gap-2 p-3 text-xs text-muted-foreground">
                      <Loader2Icon className="size-3.5 animate-spin" />
                      Loading…
                    </div>
                  ) : viewMode === "readable" ? (
                    <ReadableRequest raw={detail?.request_body} />
                  ) : (
                    <pre className="p-3 font-mono text-xs break-all whitespace-pre-wrap">
                      {reqText || "(empty)"}
                    </pre>
                  )}
                </div>
              </div>
              <div className="flex min-h-0 min-w-0 flex-col">
                <div className="flex items-center gap-2 border-b py-0.5 pr-1.5 pl-3 text-[11px] font-medium text-muted-foreground">
                  <span>Response{showRaw && " · raw (SSE)"}</span>
                  <CopyButton text={respText || ""} label={viewMode === "readable" ? "Copy full response JSON" : "Copy response"} />
                </div>
                <div className="min-h-0 flex-1 overflow-auto">
                  {detailLoading ? (
                    <div className="flex items-center gap-2 p-3 text-xs text-muted-foreground">
                      <Loader2Icon className="size-3.5 animate-spin" />
                      Loading…
                    </div>
                  ) : viewMode === "readable" ? (
                    <ReadableResponse raw={detail?.response_body} />
                  ) : (
                    <pre className={cn(
                      "p-3 font-mono text-xs break-all whitespace-pre-wrap",
                      selected.status !== "ok" && "text-red-600 dark:text-red-400",
                    )}>
                      {respText || "(empty)"}
                    </pre>
                  )}
                </div>
              </div>
            </div>
          </Card>
        )}
      </div>

      <AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {deleteKind === "task" ? `Delete all LLM records for task #${pickedTask}?` : `Delete LLM records for chat ${pickedChat}?`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              This deletes only the selected {deleteKind === "task" ? "task's" : "chat's"} LLM call records, including raw requests and responses. This action cannot be undone.
            </AlertDialogDescription>
            {deleteError && <p className="text-sm text-destructive">{deleteError}</p>}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={(e) => {
                e.preventDefault();
                confirmDelete();
              }}
              disabled={deleting}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {deleting ? "Deleting…" : "Confirm delete"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
