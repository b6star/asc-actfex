"use client";

import { useEffect, useState } from "react";

import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { http } from "@/lib/api";

type StartedCheck = { id: string; authorization_url: string };
type CheckResult = {
  account_id?: string;
  status: "waiting" | "checking" | "connected" | "disconnected" | "passed" | "failed";
  model?: string;
  models?: { slug: string; display_name: string }[];
  error?: string;
  authorization_url?: string;
  expires_at?: string;
  refresh_expires_at?: string;
};

const endpoint = "/llm/chatgpt-check";
const storageKey = "actfex-chatgpt-sign-in-attempt";
const manualModelOption = ":manual:";
const expiryClock = new Intl.DateTimeFormat("en-US", {
  timeZone: "Asia/Seoul",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: true,
});

function TokenExpiry({ expiresAt, label }: { expiresAt: string; label: string }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  const deadline = new Date(expiresAt);
  const remaining = Math.max(0, Math.ceil((deadline.getTime() - now) / 60000));
  const days = Math.floor(remaining / 1440);
  const hours = Math.floor((remaining % 1440) / 60);
  const minutes = remaining % 60;
  const duration = [
    days > 0 ? `${days} ${days === 1 ? "day" : "days"}` : "",
    hours > 0 ? `${hours}h` : "",
    minutes > 0 ? `${minutes}min` : "",
  ].filter(Boolean).join(" ");
  return (
    <p className="text-sm text-muted-foreground">
      {label} <time dateTime={expiresAt}>{expiryClock.format(deadline)} KST</time>
      {" · "}{remaining > 0 ? `${duration} remaining` : "Expired"}
    </p>
  );
}

export function ChatGPTCheckPanel({onCreateProfile}: {onCreateProfile: (accountID: string, model: string) => void}) {
  const [accountID, setAccountID] = useState("default");
  const [accounts, setAccounts] = useState<{id: string; connected: boolean}[]>([]);
  async function refreshAccounts() { try { setAccounts(await http<{id: string; connected: boolean}[]>(`${endpoint}/accounts`)); } catch { /* status handles errors */ } }
  const [attempt, setAttempt] = useState<StartedCheck>();
  const [attemptId, setAttemptId] = useState<string>();
  const [result, setResult] = useState<CheckResult>();
  const [starting, setStarting] = useState(false);
  const [model, setModel] = useState("");
  const [manualModel, setManualModel] = useState("");
  const [accessProgram, setAccessProgram] = useState("");
  const [testing, setTesting] = useState(false);
  const [testMessage, setTestMessage] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    setAttemptId(sessionStorage.getItem(storageKey) ?? undefined);
    void refreshAccounts();
    setLoaded(true);
  }, []);

  useEffect(() => {
    if (!loaded || starting) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;

    async function poll(id?: string) {
      try {
        const path = id ? `${endpoint}/${encodeURIComponent(id)}` : `${endpoint}?account_id=${encodeURIComponent(accountID)}`;
        const next = await http<CheckResult>(path, {
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        setResult(next);
        if (id && next.status === "waiting" && next.authorization_url) {
          setAttempt({ id, authorization_url: next.authorization_url });
        }
        if (id && next.status === "connected") {
          setAccountID(next.account_id || "default");
          void refreshAccounts();
          sessionStorage.removeItem(storageKey);
          setAttemptId(undefined);
        } else if (next.status === "waiting" || next.status === "checking" || next.status === "connected") {
          timer = setTimeout(() => void poll(id), next.status === "connected" ? 30000 : 1500);
        } else {
          sessionStorage.removeItem(storageKey);
        }
      } catch (error) {
        if (controller.signal.aborted) return;
        sessionStorage.removeItem(storageKey);
        if (id) setAttemptId(undefined);
        setResult({ status: "failed", error: error instanceof Error ? error.message : "Connection check failed." });
      }
    }

    void poll(attemptId);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [attemptId, loaded, retry, starting, accountID]);

  async function start(add = false) {
    setStarting(true);
    setAttempt(undefined);
    setAttemptId(undefined);
    setResult(undefined);
    setModel("");
    setManualModel("");
    setAccessProgram("");
    setTestMessage("");
    sessionStorage.removeItem(storageKey);
    try {
      const next = await http<StartedCheck>(`${endpoint}${add ? "?add=1" : `?account_id=${encodeURIComponent(accountID)}`}`, { method: "POST" });
      setResult({ status: "waiting" });
      if (next.authorization_url) setAttempt(next);
      setAttemptId(next.id);
      sessionStorage.setItem(storageKey, next.id);
    } catch (error) {
      setResult({ status: "failed", error: error instanceof Error ? error.message : "Could not start ChatGPT sign-in." });
    } finally {
      setStarting(false);
    }
  }

  const manual = model === manualModelOption;
  const selectedModel = manual ? manualModel.trim() : model;

  async function testModel() {
    if (!selectedModel) return;
    setTesting(true);
    setTestMessage("");
    try {
      const response = await http<CheckResult>(`${endpoint}/test`, {
        method: "POST",
        body: JSON.stringify({ model: selectedModel, manual, access_program: accessProgram, account_id: accountID }),
      });
      setTestMessage(`Connection verified. Model: ${response.model}`);
      setRetry((value) => value + 1);
    } catch (error) {
      setTestMessage(error instanceof Error ? error.message : "Model check failed.");
    } finally {
      setTesting(false);
    }
  }

  const waiting = result?.status === "waiting";
  const checking = result?.status === "checking";
  const connected = result?.status === "connected";
  return (
    <Card>
      <CardContent className="space-y-4 p-5">
        <div className="space-y-1">
          <h2 className="font-semibold">ChatGPT connection check</h2>
          <p className="text-sm text-muted-foreground">
            Sign in to list the models available to your ChatGPT account and test a model you choose.
          </p>
        </div>
        <label className="block text-sm">Connected account
          <select className="ml-2 rounded-md border bg-background px-2 py-1" value={accountID} onChange={(event) => { setAccountID(event.target.value); setRetry((v) => v + 1); }}>
            {(!accounts.some((a) => a.id === "default")) && <option value="default">Existing account</option>}
            {accounts.map((a) => <option key={a.id} value={a.id}>{a.id === "default" ? "Existing account" : `Account ${a.id.slice(0, 8)}`}</option>)}
          </select>
        </label>
        <Button type="button" variant="outline" disabled={starting || checking} onClick={() => void start(true)}>Add another account</Button>
        {connected ? (
          <div className="space-y-2">
            {result.expires_at && <TokenExpiry expiresAt={result.expires_at} label="Access token expires" />}
            {result.refresh_expires_at && (
              <TokenExpiry expiresAt={result.refresh_expires_at} label="Refresh token expires (estimated)" />
            )}
            <Label htmlFor="chatgpt-check-model">Model</Label>
            <select
              id="chatgpt-check-model"
              className="block w-full max-w-sm rounded-md border bg-background px-3 py-2 text-sm"
              value={model}
              disabled={testing}
              onChange={(event) => {
                setModel(event.target.value);
                setTestMessage("");
              }}
            >
              <option value="">Select a model</option>
              {result.models?.map(({ slug, display_name }) => (
                <option key={slug} value={slug}>{display_name || slug}</option>
              ))}
              <option value={manualModelOption}>Enter model ID manually</option>
            </select>
            {manual && (
              <div className="max-w-sm space-y-1">
                <Label htmlFor="chatgpt-manual-model">Model ID</Label>
                <Input
                  id="chatgpt-manual-model"
                  value={manualModel}
                  maxLength={256}
                  autoComplete="off"
                  spellCheck={false}
                  disabled={testing}
                  onChange={(event) => {
                    setManualModel(event.target.value);
                    setTestMessage("");
                  }}
                />
              </div>
            )}
            <Label htmlFor="chatgpt-check-access-program">Daybreak access</Label>
            <select
              id="chatgpt-check-access-program"
              className="block w-full max-w-sm rounded-md border bg-background px-3 py-2 text-sm"
              value={accessProgram}
              disabled={testing}
              onChange={(event) => {
                setAccessProgram(event.target.value);
                setTestMessage("");
              }}
            >
              <option value="">Off (default)</option>
              <option value="daybreak_blue">Daybreak Blue (general-purpose models)</option>
              <option value="daybreak_red">Daybreak Red (cyber models)</option>
              <option value="standard">Standard safeguards</option>
            </select>
            <p className="max-w-sm text-muted-foreground text-xs">
              Sends <code>access_programs.cyber</code> when testing. Use Daybreak Blue for general-purpose models or
              Daybreak Red for cyber models; an OpenAI-approved ChatGPT account is required. Enter cyber model IDs (e.g.{" "}
              <code>gpt-6.2-cyber</code>) manually.
            </p>
            <Button type="button" disabled={!selectedModel || testing} onClick={() => void testModel()}>
              {testing ? "Checking model response…" : "Test selected model"}
            </Button>
            <Button type="button" disabled={!selectedModel || testing} onClick={() => onCreateProfile(accountID, selectedModel)}>
              Create model profile for this account
            </Button>
            <Button type="button" variant="outline" disabled={testing} onClick={() => void start()}>
              Reconnect ChatGPT
            </Button>
          </div>
        ) : attempt && waiting ? (
          <Button asChild>
            <a data-oai-siwc-button="true" href={attempt.authorization_url} target="_blank" rel="noopener noreferrer">
              Continue with ChatGPT
            </a>
          </Button>
        ) : (
          <Button type="button" disabled={!loaded || starting || checking} onClick={() => void start()}>
            {starting ? "Preparing sign-in…" : "Check ChatGPT connection"}
          </Button>
        )}
        {result?.status === "failed" && (
          <Button type="button" variant="outline" onClick={() => {
            setAttemptId(undefined);
            setRetry((value) => value + 1);
          }}>
            Reload saved connection
          </Button>
        )}
        <div className="text-sm" role="status">
          {waiting && "Finish signing in and return to this tab."}
          {checking && "Loading available models…"}
          {connected && (testMessage || "ChatGPT connected.")}
          {result?.status === "failed" && <span className="text-destructive">{result.error}</span>}
        </div>
      </CardContent>
    </Card>
  );
}
