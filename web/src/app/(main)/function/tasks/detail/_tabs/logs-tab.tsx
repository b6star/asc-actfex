"use client";

import * as React from "react";
import Link from "next/link";
import { CopyIcon, DownloadIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import { copyText } from "@/lib/utils";

const PAGE_SIZE = 50;

function useLogData<T>(read: () => Promise<T>) {
  const [state, setState] = React.useState<{ data?: T; error?: string }>({});
  React.useEffect(() => {
    let active = true;
    setState({});
    read().then(
      (data) => { if (active) setState({ data }); },
      (error: Error) => { if (active) setState({ error: error.message || "Could not load logs." }); },
    );
    return () => { active = false; };
  }, [read]);
  return state;
}

function LogStatus({ children }: { children: React.ReactNode }) {
  return <p className="rounded-md border border-dashed p-4 text-sm text-muted-foreground">{children}</p>;
}

function LogText({ text }: { text: string }) {
  return (
    <pre className="max-h-[60vh] overflow-auto whitespace-pre-wrap break-words rounded-md border bg-muted/30 p-3 text-xs">
      {text || "No text recorded."}
    </pre>
  );
}

function ActivityDetail({ taskId, seq }: { taskId: string; seq: number }) {
  const read = React.useCallback(() => api.activityDetail(seq, taskId), [taskId, seq]);
  const { data, error } = useLogData(read);
  return data ? <LogText text={data.detail} /> : <LogStatus>{error ?? "Loading entry…"}</LogStatus>;
}

function ActivityLogs({ taskId }: { taskId: string }) {
  const [cursors, setCursors] = React.useState([0]);
  const [open, setOpen] = React.useState<number>();
  const before = cursors[cursors.length - 1];
  const read = React.useCallback(
    () => api.activityHistory(taskId, "all", before, PAGE_SIZE),
    [taskId, before],
  );
  const { data, error } = useLogData(read);
  if (!data) return <LogStatus>{error ?? "Loading activity…"}</LogStatus>;
  const entries = [...data.items].reverse();
  return (
    <div className="space-y-3">
      {entries.length === 0 && <LogStatus>No activity recorded.</LogStatus>}
      {entries.map((row) => (
        <div key={row.seq} className="rounded-md border">
          <button type="button" className="grid w-full gap-1 px-3 py-2 text-left hover:bg-muted/40" aria-expanded={open === row.seq}
            onClick={() => setOpen(open === row.seq ? undefined : row.seq)}>
            <span className="text-xs text-muted-foreground">
              <time dateTime={row.ts}>{new Date(row.ts).toLocaleString("en-US")}</time> · {row.worker} · {row.kind}
              {row.intent_id && ` · Intent #${row.intent_id}`}
              {row.tool && ` · ${row.tool}`}{row.is_error && " · Error"}
            </span>
            <span className="break-words text-sm">{row.summary || row.kind}</span>
          </button>
          {open === row.seq && <div className="p-3"><ActivityDetail taskId={taskId} seq={row.seq} /></div>}
        </div>
      ))}
      <div className="flex gap-2">
        <Button variant="outline" size="sm" disabled={cursors.length === 1}
          onClick={() => { setOpen(undefined); setCursors((current) => current.slice(0, -1)); }}>Previous</Button>
        <Button variant="outline" size="sm" disabled={!data.hasMore}
          onClick={() => { setOpen(undefined); setCursors((current) => [...current, data.earliestCursor]); }}>Next</Button>
      </div>
    </div>
  );
}

function ModelRecord({ id }: { id: number }) {
  const read = React.useCallback(() => api.llmRecordDetail(id), [id]);
  const { data, error } = useLogData(read);
  if (!data) return <LogStatus>{error ?? "Loading exchange…"}</LogStatus>;
  return (
    <div className="space-y-3">
      {data.error && <LogStatus>{data.error}</LogStatus>}
      <section className="space-y-1">
        <h4 className="text-sm font-medium">{data.raw_request ? "Raw request body" : "Normalized request"}</h4>
        <LogText text={data.raw_request || data.request_body} />
      </section>
      <section className="space-y-1">
        <h4 className="text-sm font-medium">{data.raw_response ? "Raw response body" : "Normalized response"}</h4>
        <LogText text={data.raw_response || data.response_body} />
      </section>
    </div>
  );
}

function ModelLogs({ taskId }: { taskId: string }) {
  const [page, setPage] = React.useState(0);
  const [open, setOpen] = React.useState<number>();
  const read = React.useCallback(() => api.llmRecords({ task: taskId, page, size: PAGE_SIZE }), [taskId, page]);
  const { data, error } = useLogData(read);
  if (!data) return <LogStatus>{error ?? "Loading model records…"}</LogStatus>;
  if (!data.total) {
    return <LogStatus>No model requests or responses saved for this task. Body capture is controlled in <Link href="/function/llm-records" className="underline">LLM Records</Link>.</LogStatus>;
  }
  return (
    <div className="space-y-3">
      {data.records.map((record) => (
        <div key={record.id} className="rounded-md border">
          <button type="button" className="grid w-full gap-1 px-3 py-2 text-left hover:bg-muted/40" aria-expanded={open === record.id}
            onClick={() => setOpen(open === record.id ? undefined : record.id)}>
            <span className="text-sm font-medium">{record.model} · {record.status}</span>
            <span className="text-xs text-muted-foreground">
              <time dateTime={record.ts}>{new Date(record.ts).toLocaleString("en-US")}</time> · {record.session_id || record.worker} · {record.latency_ms} ms
            </span>
          </button>
          {open === record.id && <div className="p-3"><ModelRecord id={record.id} /></div>}
        </div>
      ))}
      <div className="flex gap-2">
        <Button variant="outline" size="sm" disabled={page === 0} onClick={() => { setOpen(undefined); setPage(page - 1); }}>Previous</Button>
        <Button variant="outline" size="sm" disabled={(page + 1) * PAGE_SIZE >= data.total} onClick={() => { setOpen(undefined); setPage(page + 1); }}>Next</Button>
      </div>
    </div>
  );
}

function jsonObject(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? value as Record<string, unknown>
    : undefined;
}

function TranscriptBlock({ value }: { value: unknown }) {
  const block = jsonObject(value);
  if (block?.type === "text" && typeof block.text === "string") {
    return <LogText text={block.text} />;
  }
  if (block?.type === "thinking" && typeof block.thinking === "string") {
    return (
      <details>
        <summary className="cursor-pointer text-sm">Thinking</summary>
        <LogText text={block.thinking} />
      </details>
    );
  }
  if (block?.type === "tool_result" && Array.isArray(block.content)) {
    return (
      <section className="space-y-2">
        <h5 className="text-xs font-medium">Tool result</h5>
        {block.content.map((item, index) => <TranscriptBlock key={index} value={item} />)}
      </section>
    );
  }
  if (block?.type === "tool_use" && typeof block.name === "string") {
    return (
      <section className="space-y-2">
        <h5 className="text-xs font-medium">Tool call · {block.name}</h5>
        <LogText text={JSON.stringify(block.input, null, 2) ?? ""} />
      </section>
    );
  }
  return <LogText text={typeof value === "string" ? value : JSON.stringify(value, null, 2) ?? ""} />;
}

function TranscriptEntry({ line, pretty }: { line: string; pretty: boolean }) {
  let record: Record<string, unknown> | undefined;
  try {
    record = jsonObject(JSON.parse(line));
  } catch {
    return <LogText text={line} />;
  }
  if (!record) return <LogText text={line} />;

  const message = jsonObject(record.message);
  const role = typeof message?.role === "string" ? message.role : undefined;
  const type = typeof record.type === "string" ? record.type : "Entry";
  const timestamp = typeof record.timestamp === "string" ? record.timestamp : undefined;
  const date = timestamp ? new Date(timestamp) : undefined;
  const content = message?.content;
  const blocks = Array.isArray(content) ? content : content == null ? [] : [content];
  const label = role === "user" && blocks.length > 0 && blocks.every((block) => jsonObject(block)?.type === "tool_result")
    ? "Tool"
    : role ?? type;

  return (
    <article className="space-y-3 rounded-md border p-3">
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1 border-b pb-2">
        {date && !Number.isNaN(date.getTime()) && (
          <time dateTime={timestamp} className="text-sm font-medium tabular-nums">
            {date.toLocaleString("en-US")}
          </time>
        )}
        <h4 className="text-sm font-medium capitalize text-muted-foreground">{label}</h4>
      </header>
      {pretty && blocks.map((block, index) => <TranscriptBlock key={index} value={block} />)}
      {pretty && blocks.length > 0 ? (
        <details>
          <summary className="cursor-pointer text-xs text-muted-foreground">View entry JSON</summary>
          <LogText text={JSON.stringify(record, null, 2)} />
        </details>
      ) : <LogText text={pretty ? JSON.stringify(record, null, 2) : line} />}
    </article>
  );
}

function transcriptLines(text: string) {
  return text.split(/\r?\n/).filter((line) => line.trim());
}

function AllTranscriptJSON({ taskId, path, preview, truncated }: {
  taskId: string;
  path: string;
  preview: string;
  truncated: boolean;
}) {
  const read = React.useCallback(
    () => truncated ? api.taskLogText(taskId, path) : Promise.resolve(preview),
    [taskId, path, preview, truncated],
  );
  const { data, error } = useLogData(read);
  const json = React.useMemo(() => data === undefined ? "" : transcriptLines(data).map((line) => {
    try {
      return JSON.stringify(JSON.parse(line), null, 2);
    } catch {
      return line;
    }
  }).join("\n\n"), [data]);
  return data === undefined ? <LogStatus>{error ?? "Loading full transcript…"}</LogStatus> : <LogText text={json} />;
}

function TranscriptPreview({ text, pretty, taskId, path, truncated }: {
  text: string;
  pretty: boolean;
  taskId: string;
  path: string;
  truncated: boolean;
}) {
  const [showAllJSON, setShowAllJSON] = React.useState(false);
  const lines = transcriptLines(text);
  if (!lines.length) return <LogStatus>No messages recorded.</LogStatus>;
  return (
    <div className="space-y-3">
      {pretty && (
        <details onToggle={(event) => setShowAllJSON(event.currentTarget.open)}>
          <summary className="cursor-pointer text-sm font-medium">
            View all JSON{!truncated && ` (${lines.length} ${lines.length === 1 ? "entry" : "entries"})`}
          </summary>
          {showAllJSON && (
            <div className="mt-2">
              <AllTranscriptJSON taskId={taskId} path={path} preview={text} truncated={truncated} />
            </div>
          )}
        </details>
      )}
      <div className="max-h-[70vh] space-y-4 overflow-auto pr-1">
        {lines.map((line, index) => <TranscriptEntry key={index} line={line} pretty={pretty} />)}
      </div>
    </div>
  );
}

function FilePreview({ taskId, path, kind, pretty }: { taskId: string; path: string; kind: string; pretty: boolean }) {
  const read = React.useCallback(() => api.taskLogPreview(taskId, path), [taskId, path]);
  const { data, error } = useLogData(read);
  if (!data) return <LogStatus>{error ?? "Loading file…"}</LogStatus>;
  if (data.binary) return <LogStatus>Download this file to open it.</LogStatus>;
  return (
    <div className="space-y-2">
      {data.truncated && <p className="text-sm text-muted-foreground">Showing the first 512 KiB. Download to view the full file.</p>}
      {kind === "transcript"
        ? <TranscriptPreview text={data.content} pretty={pretty} taskId={taskId} path={path} truncated={data.truncated} />
        : <LogText text={data.content} />}
    </div>
  );
}

function FileLogs({ taskId, kind }: { taskId: string; kind: string }) {
  const [open, setOpen] = React.useState<string>();
  const [pretty, setPretty] = React.useState(true);
  const [copying, setCopying] = React.useState(false);
  async function copyFile(path: string) {
    setCopying(true);
    try {
      const text = await api.taskLogText(taskId, path);
      if (!await copyText(text)) throw new Error("Could not copy to the clipboard.");
      toast.success("Copied file contents");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : "Could not copy file contents.");
    } finally {
      setCopying(false);
    }
  }
  const read = React.useCallback(() => api.taskLogFiles(taskId), [taskId]);
  const { data, error } = useLogData(read);
  if (!data) return <LogStatus>{error ?? "Loading log files…"}</LogStatus>;
  const files = data.files
    .filter((file) => file.kind === kind)
    .sort((a, b) => b.modified_at - a.modified_at || a.path.localeCompare(b.path, "en-US"));
  if (!files.length) return <LogStatus>No files recorded in this section.</LogStatus>;
  return (
    <div className="space-y-3">
      {kind === "transcript" && (
        <label className="flex w-fit cursor-pointer items-center gap-2 text-sm">
          <input
            type="checkbox"
            className="size-4 accent-primary"
            checked={pretty}
            onChange={(event) => setPretty(event.target.checked)}
          />
          Pretty view
        </label>
      )}
      {files.map((file) => (
        <div key={file.path} className="rounded-md border">
          <div className="flex items-center gap-2 pr-2">
            <button type="button" className="grid min-w-0 flex-1 gap-1 px-3 py-2 text-left hover:bg-muted/40" aria-expanded={open === file.path}
              onClick={() => setOpen(open === file.path ? undefined : file.path)}>
              <span className="break-all text-sm">{file.path}</span>
              <span className="text-xs text-muted-foreground">
                Modified <time dateTime={new Date(file.modified_at).toISOString()}>{new Date(file.modified_at).toLocaleString("en-US")}</time> · {file.size.toLocaleString()} B
              </span>
            </button>
            <Button variant="ghost" size="icon-sm" aria-label={`Copy ${file.path}`} title="Copy file contents"
              disabled={copying} onClick={() => void copyFile(file.path)}>
              <CopyIcon />
            </Button>
            <Button variant="ghost" size="icon-sm" aria-label={`Download ${file.path}`} title="Download"
              onClick={() => void api.workspaceDownload(file.path, taskId).catch((err: Error) => toast.error(err.message))}>
              <DownloadIcon />
            </Button>
          </div>
          {open === file.path && (
            <div className="p-3">
              <FilePreview taskId={taskId} path={file.path} kind={kind} pretty={pretty} />
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

const sections = [
  ["activity", "Activity"],
  ["transcript", "Transcripts"],
  ["model", "Model requests"],
  ["command", "Command output"],
  ["journal", "Work journals"],
] as const;

export function LogsTab({ taskId }: { taskId: string }) {
  const [revision, setRevision] = React.useState(0);
  return (
    <Tabs defaultValue="activity" className="gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <TabsList className="max-w-full flex-wrap justify-start h-auto">
          {sections.map(([value, label]) => <TabsTrigger key={value} value={value}>{label}</TabsTrigger>)}
        </TabsList>
        <Button variant="outline" size="sm" onClick={() => setRevision((n) => n + 1)}><RefreshCwIcon /> Refresh</Button>
      </div>
      <TabsContent value="activity"><ActivityLogs key={revision} taskId={taskId} /></TabsContent>
      <TabsContent value="model"><ModelLogs key={revision} taskId={taskId} /></TabsContent>
      {["transcript", "command", "journal"].map((kind) => (
        <TabsContent value={kind} key={kind}><FileLogs key={revision} taskId={taskId} kind={kind} /></TabsContent>
      ))}
      <p className="text-xs text-muted-foreground">
        Instance-wide records are available under <Link href="/function/traffic" className="underline">HTTP Traffic</Link> and{" "}
        <Link href="/system/logs" className="underline">Server Logs</Link>.
      </p>
    </Tabs>
  );
}
