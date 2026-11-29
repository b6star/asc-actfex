"use client";

import * as React from "react";

import { Card, CardContent } from "@/components/ui/card";
import { ExplorationGraph, type ChallengeRecord } from "@/components/exploration-graph";
import { api, http } from "@/lib/api";
import type { Edge, TaskNode } from "@/lib/types";

export function GraphTab({ taskId, challenge }: { taskId: string; challenge: string }) {
  const [nodes, setNodes] = React.useState<TaskNode[]>([]);
  const [edges, setEdges] = React.useState<Edge[]>([]);
  const [challengeRecords, setChallengeRecords] = React.useState<ChallengeRecord[]>([]);
  // Signature of the previous graph data: polling skips setState on identical data to avoid
  // rebuilding the whole graph (so dragging is not jarred by the 20s poll). Only render-affecting fields count.
  const sigRef = React.useRef("");

  React.useEffect(() => {
    let cancelled = false;
    sigRef.current = ""; // task switch: force the next refresh
    const load = () => {
      Promise.all([api.explorationGraph(taskId), http<ChallengeRecord[]>(`/tasks/${encodeURIComponent(taskId)}/ctf-review`)])
        .then(([g, records]) => {
          if (cancelled) return;
          const ns = g.nodes ?? [];
          const es = g.edges ?? [];
          const sig = JSON.stringify([
            ns.map((n) => [n.id, n.type, n.state, n.priority, n.payload]),
            es.map((e) => [e.src, e.dst, e.rel]),
            records,
          ]);
          if (sig === sigRef.current) return; // unchanged → do not rebuild
          sigRef.current = sig;
          setNodes(ns);
          setEdges(es);
          setChallengeRecords(records);
        })
        .catch(() => {
          /* keep last good data */
        });
    };
    load();
    const timer = setInterval(load, 20000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [taskId]);

  return (
    <Card>
      <CardContent className="p-0">
        <ExplorationGraph nodes={nodes} edges={edges} challengeRecords={challengeRecords} challengeTitle={challenge} taskId={taskId} className="h-[72vh]" />
      </CardContent>
    </Card>
  );
}
