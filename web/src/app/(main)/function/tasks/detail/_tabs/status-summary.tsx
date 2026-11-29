import { ActivityIcon } from "lucide-react";

import { StatusBadge } from "@/components/status-badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type { Task, TaskNode } from "@/lib/types";

export function StatusSummary({ task, intents }: { task: Task | null; intents: TaskNode[] }) {
  const counts = [
    { label: "Running", color: "bg-sky-500", count: intents.filter((item) => item.state === "running").length },
    { label: "Queued", color: "bg-violet-500", count: intents.filter((item) => item.state === "open").length },
    { label: "Completed", color: "bg-emerald-500", count: intents.filter((item) => item.state === "done").length },
    { label: "Blocked", color: "bg-amber-500", count: intents.filter((item) => item.state === "blocked").length },
  ];
  const other = intents.length - counts.reduce((sum, item) => sum + item.count, 0);
  if (other) counts.push({ label: "Other", color: "bg-slate-400", count: other });
  const goalTotal = task?.goals_total ?? 0;
  const goalMet = task?.goals_met ?? 0;
  const goalPercent = goalTotal ? Math.min(100, 100 * goalMet / goalTotal) : 0;

  return (
    <Card className="ring-1 ring-sky-500/25">
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
        <CardTitle className="flex items-center gap-2 text-lg">
          <ActivityIcon className="size-5 text-sky-600 dark:text-sky-400" /> Task status
        </CardTitle>
        {task && <StatusBadge domain="task" value={task.status} dot />}
      </CardHeader>
      <CardContent className="grid gap-5 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <section className="space-y-2" aria-label="Intent states">
          <div className="flex justify-between gap-2 text-sm font-medium">
            <span>Intent states</span><span className="tabular-nums text-muted-foreground">{intents.length} total</span>
          </div>
          <div className="flex h-2.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
            {counts.filter((item) => item.count > 0).map((item) => (
              <span key={item.label} title={`${item.label}: ${item.count}`} className={item.color}
                style={{ width: `${100 * item.count / intents.length}%` }} />
            ))}
          </div>
          <ul className="flex flex-wrap gap-x-4 gap-y-1.5">
            {counts.map((item) => (
              <li key={item.label} className="flex items-center gap-1.5 text-xs text-muted-foreground">
                <span className={`size-2 rounded-full ${item.color}`} aria-hidden="true" />
                {item.label} <strong className="tabular-nums text-foreground">{item.count}</strong>
              </li>
            ))}
          </ul>
        </section>
        <section className="space-y-2 lg:border-l lg:pl-5">
          <div className="flex justify-between gap-2 text-sm font-medium">
            <span>Goal progress</span><span className="tabular-nums">{goalMet} / {goalTotal}</span>
          </div>
          <div role="progressbar" aria-label="Goal progress" aria-valuenow={goalPercent} aria-valuemin={0} aria-valuemax={100}
            className="h-2.5 overflow-hidden rounded-full bg-muted">
            <div className="h-full rounded-full bg-emerald-500" style={{ width: `${goalPercent}%` }} />
          </div>
          <p className="text-xs text-muted-foreground">{goalTotal ? `${Math.round(goalPercent)}% met` : "No goals recorded"}</p>
        </section>
      </CardContent>
    </Card>
  );
}
