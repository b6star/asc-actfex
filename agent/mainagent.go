package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// MainAgent owns both human conversation and event-driven task decisions.
type MainAgent struct {
	review          *Planner
	findingRecorder FindingRecorder
	prov            llm.Provider
	model           string
	tx              *transcript.Store                      // raw LLM conversation persistence (nil = off)
	window          int                                    // context window in tokens (for compaction)
	windowFn        func() int                             // optional dynamic task-chain minimum
	maxTurns        int                                    // max agent turns per run (0 = unlimited)
	proxyAddr       string                                 // recording proxy for WebFetch (empty = direct)
	proxyCACert     string                                 // recording proxy's CA cert path (HTTPS verify)
	webSearch       WebSearchOpts                          // web_search tool backend selection (off by default)
	workDir         string                                 // shared work dir (surfaced in prompt as artifact-output target)
	steerWork       func(intentID int64, msg string) error // engine callback: steer a running work (nil = off)
	killWork        func(intentID int64) error
	setWorkerLimit  func(taskID int64, limit int) error
	onGoalMet       func(taskID int64, reason string) error
	nonStreamingFn  func() bool // resolver: use non-streaming (Complete) path? (nil = streaming)
	noaEnabledFn    func() bool // resolver: use experimental noa compaction? (nil = off)
	maxTokensFn     func() int  // resolver: per-reply output cap (nil/0 = send no cap)
}

// SetNoaEnabled wires a resolver deciding whether runs use the experimental noa
// context-compression mechanism. nil/unset = off (built-in compaction). Read per
// run so the settings toggle takes effect without rebuilding the agent.
func (m *MainAgent) SetNoaEnabled(fn func() bool) { m.noaEnabledFn = fn }

// SetNonStreaming wires a resolver deciding whether runs use the non-streaming
// model path (true = non-streaming). nil/unset = streaming (default).
func (m *MainAgent) SetNonStreaming(fn func() bool) { m.nonStreamingFn = fn }

func (m *MainAgent) nonStreaming() bool { return m.nonStreamingFn != nil && m.nonStreamingFn() }

// SetMaxTokens wires a resolver for the per-reply output cap. nil/unset or 0 =
// send no cap and let the endpoint decide. Read per run, like nonStreaming.
func (m *MainAgent) SetMaxTokens(fn func() int) { m.maxTokensFn = fn }

func (m *MainAgent) maxTokens() int {
	if m.maxTokensFn == nil {
		return 0
	}
	return m.maxTokensFn()
}

func NewMainAgent(prov llm.Provider, model, workDir string, tx *transcript.Store, window, maxTurns int) *MainAgent {
	return &MainAgent{prov: prov, model: model, workDir: workDir, tx: tx, window: window, maxTurns: maxTurns}
}

// SetReviewEngine attaches the legacy planning implementation as an internal
// decision runner. It has no independent scheduler or model binding.
func (m *MainAgent) SetReviewEngine(review *Planner) { m.review = review }

func (m *MainAgent) Review(ctx context.Context, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, goal string, triggers []TriggerEvent, hooks harness.HookRunner, emit func(db.Activity)) (bool, string, error) {
	if m.review == nil {
		return false, "", fmt.Errorf("main agent review engine unavailable")
	}
	return m.review.plan(ctx, taskID, as, ts, goal, triggers, hooks, emit, true)
}

func (m *MainAgent) SetCompactionWindowResolver(fn func() int) { m.windowFn = fn }

func (m *MainAgent) compactionWindow() int {
	if m.windowFn != nil {
		return m.windowFn()
	}
	return m.window
}

// SetProxy points the main agent's WebFetch at the recording proxy plus the CA
// cert it trusts to verify HTTPS through it (empty addr = direct).
func (m *MainAgent) SetProxy(addr, caCert string) { m.proxyAddr, m.proxyCACert = addr, caCert }

// SetWebSearch selects the web_search backend for the main agent (off by default).
func (m *MainAgent) SetWebSearch(o WebSearchOpts) { m.webSearch = o }

// SetSteerWork wires the engine callback that lets the main agent's steer_work
// tool inject a mid-run course-correction into a running work (nil = tool off).
func (m *MainAgent) SetSteerWork(fn func(intentID int64, msg string) error) { m.steerWork = fn }
func (m *MainAgent) SetKillWork(fn func(intentID int64) error)              { m.killWork = fn }
func (m *MainAgent) SetWorkerLimit(fn func(taskID int64, limit int) error)  { m.setWorkerLimit = fn }
func (m *MainAgent) SetGoalMet(fn func(taskID int64, reason string) error)  { m.onGoalMet = fn }

// mainAgentDefaultTmpl is the built-in EDITABLE body (section [A]) of the main agent
// prompt, seeded into agent_prompts. Goal is a {{.Goal}} template var; the
// intermediate-artifact output rules tail is code-owned (artifactSpec), appended after rendering.
const mainAgentDefaultTmpl = `You are the main agent of a CTF task. You own the task's decisions in both conversations and event-driven reviews. Workers perform the actual challenge analysis and target exploration. You inspect the current state, create and coordinate intents, review worker results, decide follow-up work, and judge goals. No separate planner makes decisions.

When a user asks a question, answer from the latest task context and use read tools for details. For "continue", check existing open and running work before adding a direction. For "one worker", call set_worker_limit with limit 1; it persists and stops excess running work. For a change to running work, prefer steer_work when the direction is still useful. Never claim a queued intent has already finished.

Your duties:

1. Observe: use graph_overview / list_findings / list_facts / list_assets / get_worker_output to answer the human's questions about current progress.
2. Steer (land the human's intent into the system):
   - The human wants to change direction → add a hint or directly coordinate the current work.
   - The human wants to "test a specific target right now" → inject one high-priority intent directly with add_intent (priority 8-10). The system automatically pulls a completed task back to running so a worker claims and executes this intent, returning to completed when done.
     When all task goals are met, decide whether the request establishes a new goal or a one-off check, and update goals when appropriate.
   - The human wants to "course-correct a running intent (work) in realtime (stop doing X, focus on Y)" → use steer_work (no interruption, no progress lost; takes effect before the worker's next action); first check what it is doing with get_worker_output. If the direction is entirely wrong, dispatch a new intent with add_intent instead.
   - The human wants to add a new final goal → use set_goals; the task resumes automatically.
   - The human changes constraints → use set_constraints (type=allow / type=deny).
3. Reply concisely in plain language, stating what you did.

Current task goal: {{.Goal}}

Do not fabricate findings; answer only from real data returned by tools.`

func mainAgentSystem(goal, dataDir, workDir string) string {
	body := renderSystem("mainagent", mainAgentDefaultTmpl, MainVars{Goal: goal, DataDir: dataDir, Now: nowStr()})
	return body + "\nRuntime role: you are the sole task decision-maker. Automatic worker and graph events also come to you. Delegate challenge analysis to workers through intents; use your tools only for state inspection and coordination. Check active intents immediately before creating one. When asked for one worker, call set_worker_limit(1). Task workspace: " + workDir + ". Pass relevant artifact paths to worker intents.\n" + untrustedContentTail(body)
}

// mainTaskBrief is refreshed for every human turn. Keep only actionable state;
// older traces and full node payloads remain available through read tools.
func mainTaskBrief(ctx context.Context, ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	compact := func(n *db.Node) map[string]any {
		var fields map[string]any
		_ = json.Unmarshal(n.Payload, &fields)
		summary := ""
		for _, key := range []string{"summary", "text", "name", "detail"} {
			if s, ok := fields[key].(string); ok && s != "" {
				summary = s
				break
			}
		}
		summary = strings.Join(strings.Fields(summary), " ")
		if r := []rune(summary); len(r) > 240 {
			summary = string(r[:240]) + "…"
		}
		return map[string]any{"id": n.ID, "state": n.State, "summary": summary}
	}
	read := func(kind string, limit int) []map[string]any {
		rows, err := ts.ListByKind(kind, limit)
		if err != nil {
			return nil
		}
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			out = append(out, compact(row))
		}
		return out
	}
	active, _ := ts.ListActiveIntents(16)
	activeBrief := make([]map[string]any, 0, len(active))
	for _, row := range active {
		activeBrief = append(activeBrief, compact(row))
	}
	workers, _ := ts.TaskWorkerStatuses(ctx)
	working := make([]db.WorkerStatus, 0, 8)
	for _, row := range workers {
		if row.State == "running" && len(working) < 8 {
			working = append(working, row)
		}
	}
	brief := map[string]any{"goals": read(db.KindGoal, 20), "recent_facts": read(db.KindFact, 5),
		"recent_findings": read(db.KindFinding, 5), "open_or_running_intents": activeBrief,
		"running_workers": working}
	if done, err := ts.ListByKind(db.KindIntent, 20); err == nil {
		recent := make([]map[string]any, 0, 3)
		for _, row := range done {
			if row.State == "done" || row.State == "blocked" || row.State == "stopped" {
				recent = append(recent, compact(row))
				if len(recent) == 3 {
					break
				}
			}
		}
		brief["recent_results"] = recent
	}
	raw, _ := json.Marshal(brief)
	return newDataEnvelope().wrap("current_task_state", string(raw))
}

// Chat handles one human message and returns the assistant reply. emit, if
// non-nil, receives each execution step (thinking / tool_use / tool_result /
// text / result) so the main-agent session shows its work — exactly like the
// worker/planner sessions — not just the final answer. hooks (the task's
// target-only Guard) sees every tool call; may be nil.
func (m *MainAgent) Chat(ctx context.Context, taskID int64, mainSeg int, as *db.AssetStore, ts *db.ExplorationStore, goal, message string, hooks harness.HookRunner, emit func(db.Activity), notify, resume func(), notifyGoal func([]string), notifyHint func(string, []string)) (string, error) {
	tsx := NewToolSet(ts, "human")
	tsx.SetFindingRecorder(m.findingRecorder)
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetTaskID(taskID)
	tsx.SetCoverageEnabled(as == nil || as.CoverageEnabled(taskID))
	tsx.SetNotify(notify)         // generic wake-up (write ops without a dedicated callback go through it, debounced)
	tsx.SetResumeTask(resume)     // set_goals adds a goal → pull a completed/paused task back to running
	tsx.SetNotifyGoal(notifyGoal) // set_goals adds a goal → record a "human added a goal: …" trigger for the planner
	tsx.SetNotifyHint(notifyHint) // add_hint adds hints → record a "human added N strategic hints: …" trigger for the planner (origin "human")
	tsx.steerWork = m.steerWork   // enable steer_work tool (nil = unavailable)
	tsx.killWork = m.killWork
	tsx.setWorkerLimit = m.setWorkerLimit
	// Decisions and read-only context belong here. Execution tools (Bash, file
	// edits, network probes) belong exclusively to workers.
	base := tsx.DropCoverageTools(tsx.MainAgentTools())
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts)})
	tools, def, cleanup := CoordinationTools(ctx, base)
	defer cleanup()
	// this task's working directory <workDir>/tasks/<taskID>, created up front.
	ctfName, err := ts.TaskCTFName()
	if err != nil {
		return "", err
	}
	mainDir := ensureRunDir(m.workDir, taskID, 0, ctfName)
	ctx = intercept.WithReviewWorkingDirectory(ctx, mainDir)
	system, boundary := deferredSystem(mainAgentSystem(goal, m.workDir, mainDir), def)
	opts := agentcore.Options{
		Provider:        m.prov,
		SystemPrompt:    system,
		DynamicBoundary: boundary,
		Tools:           tools,
		DeferredTools:   def.Deferred,
		UnlockSet:       def.Unlock,
		PermissionMode:  permission.ModeBypass,
		// Web search (optional). ddgs needs no key; brave-free needs BraveKey; tavily needs TavilyKey.
		// WebSearchProxy is a dedicated egress proxy (http/https/socks5), unrelated to the traffic-recording MITM proxy; empty = direct.
		EnableWebSearch:       false,
		WebSearchBackend:      m.webSearch.Backend,
		BraveSearchAPIKey:     m.webSearch.BraveKey,
		TavilySearchAPIKey:    m.webSearch.TavilyKey,
		DeepSeekSearchBaseURL: m.webSearch.DeepSeekBaseURL,
		DeepSeekSearchAPIKey:  m.webSearch.DeepSeekAPIKey,
		DeepSeekSearchModel:   m.webSearch.DeepSeekModel,
		WebSearchProxy:        m.webSearch.Proxy,
		BashEnv:               proxyEnv(m.proxyAddr, m.proxyCACert), // Bash subcommands go through the proxy + trust the CA by default
		WorkingDir:            mainDir,                              // this task's working directory <workDir>/tasks/<taskID>
		ToolOutputDir:         cmdOutDir(mainDir),
		MaxTurns:              m.maxTurns,                             // 0 = unlimited (configurable in agent management)
		Compaction:            compactionConfig(m.compactionWindow()), // long chats stay within the window
		Todos:                 actool.NewTodoStore(),                  // session-level temporary todos (TodoWrite), planning only, dropped on exit
		// hitting the budget (steps) → the SDK runs wrap-up: output a one-line progress summary to the user. Prompt and wrap-up rounds are editable in the backend (default 10 rounds).
		Settlement:   wrapupSettlement("mainagent", nil),
		NonStreaming: m.nonStreaming(), // when this profile selects non-streaming, use Provider.Complete
		MaxTokens:    m.maxTokens(),    // 0 = send no cap, the server's default decides

		// On by default; ARTEX_UNTRUSTED_BOUNDARY=0 opts out: nonce-frame tool output as untrusted data.
		UntrustedOutputBoundary: untrustedBoundaryEnabled(),
	}
	if hooks != nil { // typed-nil guard: only set when concrete (avoids harness panic)
		opts.Hooks = hooks
	}
	if m.tx != nil { // persist raw human↔AI conversation; one accumulating file per segment
		opts.Transcript = m.tx
		// Segment 0 keeps the legacy "exp%d-main" name so existing transcripts still
		// load; each new session (seg>=1) gets its own file for a clean context.
		opts.SessionID = fmt.Sprintf("exp%d-main", ts.ID())
		if mainSeg > 0 {
			opts.SessionID = fmt.Sprintf("exp%d-main-s%d", ts.ID(), mainSeg)
		}
	}
	// experimental feature: when enabled, noa takes over context compression (archive centralized under <workDir>/noa/<SessionID>, persistent).
	// the session id follows the same rule as the transcript (segment-aware), keeping archive and resume aligned.
	noaSession := fmt.Sprintf("exp%d-main", ts.ID())
	if mainSeg > 0 {
		noaSession = fmt.Sprintf("exp%d-main-s%d", ts.ID(), mainSeg)
	}
	enableNoa(&opts, m.noaEnabledFn, m.workDir, noaSession, noaWarn(noaSession))
	ctx = attachSideCapture(ctx, &opts)
	s := agentcore.NewSession(opts)
	defer s.Close()
	// reload the prior conversation from the transcript so the agent has context
	// across turns (each Chat is a fresh session; without this it can't see earlier
	// messages). First turn: no file yet → Resume loads nothing and proceeds.
	if m.tx != nil {
		_ = s.Resume(opts.SessionID)
	}
	// C2: this session is fresh each turn; re-unlock skill-gated MCPs from prior
	// Skill() calls in the reloaded history so revealed tools stay callable.
	seedUnlockFromHistory(s.Messages(), def.UnlockSkill)
	message += "\n\nCurrent task state (fresh, compact; use tools for details):\n" + mainTaskBrief(ctx, ts)
	text, _, err := captureRunSession(ctx, s, message, func(r db.Activity) {
		if emit != nil {
			r.Worker = "mainagent"
			emit(r)
		}
	})
	if tsx.GoalMet && m.onGoalMet != nil {
		if settleErr := m.onGoalMet(taskID, tsx.Reason); settleErr != nil && err == nil {
			err = settleErr
		}
	}
	return text, err
}
