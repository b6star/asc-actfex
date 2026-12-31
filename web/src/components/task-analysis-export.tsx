"use client";

import * as React from "react";
import { DownloadIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader,
  DialogTitle, DialogTrigger,
} from "@/components/ui/dialog";
import { api } from "@/lib/api";

const sections = [
  { key: "overview", label: "Task setup", detail: "Task metadata, scope, constraints, sessions, model settings" },
  { key: "graph", label: "Exploration graph", detail: "Goals, intents, edges, assets, CTF evidence, coverage" },
  { key: "activity", label: "Agent activity", detail: "Main agent, planner, worker events and command results" },
  { key: "planning", label: "Planning decisions", detail: "Plan rounds and structured worker reports" },
  { key: "findings", label: "Findings and evidence", detail: "Findings, retests, evidence references and snapshots" },
  { key: "llm", label: "Model calls", detail: "Recorded requests, responses and raw provider data" },
  { key: "usage", label: "Usage", detail: "Model tokens, tool calls and skill usage" },
  { key: "side_questions", label: "Side questions", detail: "Side conversation snapshots, questions and answers" },
  { key: "interception", label: "Approvals", detail: "Intercept decisions, task rules and target pins" },
  { key: "transcripts", label: "Agent transcripts", detail: "Main, planner, worker and subagent JSONL converted to JSON" },
  { key: "logs", label: "Command output and logs", detail: "Workspace command output and journal files wrapped as JSON" },
  { key: "credentials", label: "Credentials", detail: "Passwords and test accounts; include only when needed", sensitive: true },
] as const;

const defaultSections = sections.filter((section) => section.key !== "credentials").map((section) => section.key);

export function TaskAnalysisExport({ taskId }: { taskId: string }) {
  const [open, setOpen] = React.useState(false);
  const [selected, setSelected] = React.useState<string[]>(defaultSections);
  const [busy, setBusy] = React.useState(false);

  const download = async () => {
    if (!selected.length || busy) return;
    setBusy(true);
    try {
      await api.exportTaskAnalysis(taskId, selected);
      setOpen(false);
      toast.success("Task analysis ZIP downloaded");
    } catch (error) {
      toast.error(`Export failed: ${(error as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm" title={`Download task #${taskId} records as JSON ZIP`}>
          <DownloadIcon data-icon="inline-start" />
          Download records
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Download task #{taskId} records</DialogTitle>
          <DialogDescription>Select the data to include. Each record type becomes a JSON file in one ZIP.</DialogDescription>
        </DialogHeader>
        <div className="flex gap-2">
          <Button type="button" size="sm" variant="ghost" onClick={() => setSelected(sections.map((section) => section.key))}>Select all</Button>
          <Button type="button" size="sm" variant="ghost" onClick={() => setSelected(defaultSections)}>Recommended</Button>
          <Button type="button" size="sm" variant="ghost" onClick={() => setSelected([])}>Clear</Button>
        </div>
        <div className="grid gap-2">
          {sections.map((section) => (
            <label key={section.key} className="flex cursor-pointer items-start gap-3 rounded-md border p-3 hover:bg-accent/30">
              <Checkbox
                checked={selected.includes(section.key)}
                onCheckedChange={(checked) => setSelected((current) => checked
                  ? [...current, section.key]
                  : current.filter((key) => key !== section.key))}
                className="mt-0.5"
              />
              <span className="min-w-0">
                <span className="block text-sm font-medium">{section.label}{"sensitive" in section && section.sensitive ? " · sensitive" : ""}</span>
                <span className="block text-xs text-muted-foreground">{section.detail}</span>
              </span>
            </label>
          ))}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => setOpen(false)} disabled={busy}>Cancel</Button>
          <Button onClick={() => void download()} disabled={busy || selected.length === 0}>
            <DownloadIcon data-icon="inline-start" />
            {busy ? "Preparing ZIP…" : `Download ${selected.length} sections`}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
