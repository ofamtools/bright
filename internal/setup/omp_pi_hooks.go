package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const extHookMarkerPrefix = "// MABUCHII_HOOK_MANAGED="

// extHookTool describes an agent CLI (OMP or Pi) that receives lifecycle hooks via a
// TypeScript extension file rather than JSON entries in a shared settings file.
type extHookTool struct {
	name     string
	cli      string
	rootDir  string // top-level config directory under $HOME (e.g. ".omp")
	agentDir string // agent state directory under $HOME (e.g. ".omp/agent")
	file     string // extension file path under $HOME
}

var extHookTools = []extHookTool{
	{
		name:     "omp",
		cli:      "omp",
		rootDir:  ".omp",
		agentDir: ".omp/agent",
		file:     ".omp/agent/extensions/mabuchii-hook.ts",
	},
	{
		name:     "pi",
		cli:      "pi",
		rootDir:  ".pi",
		agentDir: ".pi/agent",
		file:     ".pi/agent/extensions/mabuchii-hook.ts",
	},
}

func (t extHookTool) path(home string) string { return filepath.Join(home, filepath.FromSlash(t.file)) }

func (t extHookTool) marker() string { return extHookMarkerPrefix + t.name }

func (t extHookTool) present(home string) bool {
	if _, err := os.Lstat(t.path(home)); err == nil {
		return true
	}
	if st, err := os.Stat(filepath.Join(home, filepath.FromSlash(t.agentDir))); err == nil && st.IsDir() {
		return true
	}
	if st, err := os.Stat(filepath.Join(home, filepath.FromSlash(t.rootDir))); err == nil && st.IsDir() {
		_, err := exec.LookPath(t.cli)
		return err == nil
	}
	return false
}

func (t extHookTool) spec() string {
	sum := sha256.Sum256(t.render("mabu"))
	return fmt.Sprintf("|ext:%s %x", t.file, sum)
}

func (t extHookTool) isManaged(src []byte) bool {
	return bytes.Contains(src, []byte(t.marker()+"\n"))
}

func (t extHookTool) matches(got []byte, bin string) bool {
	if bin != "" {
		return bytes.Equal(got, t.render(bin))
	}
	return bytes.Equal(normalizeExtBin(got), normalizeExtBin(t.render("mabu")))
}

func normalizeExtBin(src []byte) []byte {
	const prefix = "const MABU = "
	lines := strings.Split(string(src), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, prefix) {
			lines[i] = prefix + `"mabu";`
			break
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func (t extHookTool) status(opts Options) HookReport {
	rep := HookReport{Tool: t.name, File: t.path(opts.HomeDir), State: HooksMissing}
	if !t.present(opts.HomeDir) {
		rep.State = HooksNotPresent
		return rep
	}
	fi, err := os.Lstat(rep.File)
	if err != nil {
		if !os.IsNotExist(err) {
			rep.State, rep.Note = HooksRefused, err.Error()
			return rep
		}
		if opts.SkipHooks {
			rep.Note = "turned off by the setting " + SettingHooks
		}
		return rep
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		rep.State, rep.Note = HooksRefused, "it is a symlink; nothing was changed"
		return rep
	}
	src, err := os.ReadFile(rep.File)
	if err != nil {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	if !t.isManaged(src) {
		rep.State, rep.Note = HooksRefused, "file exists without Mabuchii marker; nothing was changed"
		return rep
	}
	if t.matches(src, opts.hookBin) {
		rep.State = HooksInstalled
	} else {
		rep.State = HooksOutdated
	}
	return rep
}

func (t extHookTool) sync(opts Options) HookReport {
	rep := t.status(opts)
	wanted := rep.State == HooksMissing || rep.State == HooksOutdated
	if !wanted || opts.SkipHooks {
		return rep
	}
	if opts.hookBin == "" {
		rep.Note = "this is not the installed mabu; run setup with the installed one"
		return rep
	}
	if err := os.MkdirAll(filepath.Dir(rep.File), 0o755); err != nil {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	src, _ := os.ReadFile(rep.File)
	next := t.render(opts.hookBin)
	if _, err := replaceFile(rep.File, src, next, false); err != nil {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	rep = t.status(opts)
	rep.Changed = true
	return rep
}

func (t extHookTool) purge(opts Options) HookReport {
	rep := HookReport{Tool: t.name, File: t.path(opts.HomeDir), State: HooksMissing}
	if !t.present(opts.HomeDir) {
		rep.State = HooksNotPresent
		return rep
	}
	fi, err := os.Lstat(rep.File)
	if err != nil {
		if !os.IsNotExist(err) {
			rep.State, rep.Note = HooksRefused, err.Error()
		}
		return rep
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		rep.State, rep.Note = HooksRefused, "it is a symlink; nothing was changed"
		return rep
	}
	src, err := os.ReadFile(rep.File)
	if err != nil {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	if !t.isManaged(src) {
		rep.State, rep.Note = HooksRefused, "file is not managed by Mabuchii; nothing was changed"
		return rep
	}
	if err := os.Remove(rep.File); err != nil {
		rep.State, rep.Note = HooksRefused, err.Error()
		return rep
	}
	rep.Changed = true
	if !t.present(opts.HomeDir) {
		rep.State = HooksNotPresent
	}
	return rep
}

func (t extHookTool) render(bin string) []byte {
	binJS, _ := json.Marshal(bin)
	toolJS, _ := json.Marshal(t.name)
	return []byte(fmt.Sprintf(extHookTemplate, t.name, t.name, t.marker(), binJS, toolJS))
}

const extHookTemplate = `// Managed by ` + "`mabu setup`" + `: reports %s lifecycle events to Mabuchii via ` + "`mabu hook %s`" + `.
%s
// @ts-nocheck

import { spawn } from "node:child_process";

const MABU = %s;
const TOOL = %s;
const HOOK_TIMEOUT_MS = 1500;
const MAX_PRIME_STDOUT_BYTES = 65536;

function parsePrimeOutput(raw) {
  const text = String(raw ?? "").trim();
  if (!text) return "";
  try {
    const parsed = JSON.parse(text);
    const ctx = parsed?.hookSpecificOutput?.additionalContext;
    if (typeof ctx === "string" && ctx.trim()) return ctx.trim();
    return "";
  } catch {
    return text;
  }
}

function messageText(msg) {
  const content = msg?.content;
  if (typeof content === "string") return content.trim();
  if (!Array.isArray(content)) return "";
  const parts = [];
  for (const block of content) {
    if (block && typeof block.text === "string" && (!block.type || String(block.type).endsWith("text"))) {
      const t = block.text.trim();
      if (t) parts.push(t);
    }
  }
  return parts.join("\n\n");
}

function lastAssistant(messages) {
  if (!Array.isArray(messages)) return { text: "", terminationReason: "" };
  for (let i = messages.length - 1; i >= 0; i--) {
    const msg = messages[i];
    if (msg?.role !== "assistant") continue;
    const stop = String(msg?.stopReason ?? msg?.stop_reason ?? "");
    let terminationReason = "";
    if (stop === "aborted") terminationReason = "USER_CANCELED";
    else if (stop === "error") terminationReason = "ERROR";
    return { text: messageText(msg), terminationReason };
  }
  return { text: "", terminationReason: "" };
}

function report(eventName, ctx, extra = {}, captureStdout = false) {
  let sessionID = "";
  let sessionFile = "";
  try {
    const id = ctx?.sessionManager?.getSessionId?.();
    if (typeof id === "string") sessionID = id;
  } catch {}
  try {
    const file = ctx?.sessionManager?.getSessionFile?.();
    if (typeof file === "string") sessionFile = file;
  } catch {}
  const payload = JSON.stringify({
    hook_event_name: eventName,
    session_id: sessionID,
    transcript_path: sessionFile,
    ...extra,
  });
  if (!captureStdout) {
    try {
      const child = spawn(MABU, ["hook", TOOL], {
        stdio: ["pipe", "ignore", "ignore"],
        windowsHide: true,
      });
      const timer = setTimeout(() => {
        try { child.kill(); } catch {}
      }, HOOK_TIMEOUT_MS);
      timer.unref?.();
      child.on("exit", () => clearTimeout(timer));
      child.on("error", () => clearTimeout(timer));
      child.stdin.on("error", () => {});
      child.stdin.end(payload);
      child.unref?.();
    } catch {
      // Reporting must never interrupt the agent.
    }
    return null;
  }
  return new Promise((resolve) => {
    let settled = false;
    const finish = (value) => {
      if (settled) return;
      settled = true;
      resolve(value);
    };
    try {
      const child = spawn(MABU, ["hook", TOOL], {
        stdio: ["pipe", "pipe", "ignore"],
        windowsHide: true,
      });
      const chunks = [];
      let total = 0;
      const timer = setTimeout(() => {
        try { child.kill(); } catch {}
        finish("");
      }, HOOK_TIMEOUT_MS);
      timer.unref?.();
      child.stdout?.on("data", (chunk) => {
        if (total >= MAX_PRIME_STDOUT_BYTES) return;
        const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
        const take = Math.min(buf.length, MAX_PRIME_STDOUT_BYTES - total);
        if (take > 0) {
          chunks.push(buf.subarray(0, take));
          total += take;
        }
      });
      child.stdout?.on("error", () => {});
      child.on("close", () => {
        clearTimeout(timer);
        finish(parsePrimeOutput(Buffer.concat(chunks).toString("utf8")));
      });
      child.on("error", () => {
        clearTimeout(timer);
        finish("");
      });
      child.stdin.on("error", () => {});
      child.stdin.end(payload);
      child.unref?.();
    } catch {
      finish("");
    }
  });
}

export default function (pi) {
  const env = process.env;
  if (!env.MABUCHII_PANE_ID && !env.MAB_PANE_ID) {
    return;
  }
  let pendingPrime = "";
  let pendingPrimePromise = null;
  const isMainInteractive = (ctx) => {
    if (ctx?.hasUI === false) return false;
    if (typeof ctx?.mode === "string" && ctx.mode !== "tui") return false;
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return false;
    return true;
  };

  pi.on("session_start", (event, ctx) => {
    if (!isMainInteractive(ctx)) return;
    const extra = { busy: ctx?.isIdle?.() === false };
    if (typeof event?.reason === "string" && event.reason) extra.reason = event.reason;
    pendingPrime = "";
    const req = report("session_start", ctx, extra, true);
    pendingPrimePromise = req;
    req?.then((prime) => {
      if (pendingPrimePromise === req && prime) {
        pendingPrime = prime;
      }
    });
  });
  pi.on("before_agent_start", async (event, ctx) => {
    if (!isMainInteractive(ctx) || event?.reason === "revive") return;
    const prompt = typeof event?.prompt === "string" ? event.prompt : "";
    report("before_agent_start", ctx, prompt ? { prompt } : {});
    try {
      if (pendingPrimePromise) {
        const req = pendingPrimePromise;
        const loaded = await req;
        if (pendingPrimePromise === req) pendingPrimePromise = null;
        if (loaded && !pendingPrime) pendingPrime = loaded;
      }
      if (pendingPrime) {
        const content = pendingPrime;
        pendingPrime = "";
        return {
          message: {
            customType: "mabuchii-prime",
            content,
            display: false,
          },
        };
      }
    } catch {
      // Context injection must never interrupt the agent.
    }
  });
  pi.on("agent_start", (event, ctx) => {
    if (!isMainInteractive(ctx)) return;
    const prompt = typeof event?.prompt === "string" ? event.prompt : "";
    report("agent_start", ctx, prompt ? { prompt } : {});
  });
  pi.on("agent_end", (event, ctx) => {
    if (!isMainInteractive(ctx)) return;
    const extra = { fullyIdle: !event?.willContinue };
    const last = lastAssistant(event?.messages);
    const response = last.text ||
      (typeof event?.response === "string" ? event.response : "") ||
      (typeof event?.summary === "string" ? event.summary : "");
    if (response) extra.last_assistant_message = response;
    if (last.terminationReason) extra.terminationReason = last.terminationReason;
    report("agent_end", ctx, extra);
  });
  pi.on("turn_start", (event, ctx) => {
    if (!isMainInteractive(ctx)) return;
    const extra = {};
    if (event?.turnIndex != null) extra.turn_id = String(event.turnIndex);
    report("turn_start", ctx, extra);
  });
  pi.on("turn_end", (event, ctx) => {
    if (!isMainInteractive(ctx)) return;
    const extra = {};
    if (event?.turnIndex != null) extra.turn_id = String(event.turnIndex);
    report("turn_end", ctx, extra);
  });
  pi.on("tool_execution_start", (_event, ctx) => {
    if (isMainInteractive(ctx)) report("tool_execution_start", ctx);
  });
  pi.on("tool_execution_end", (_event, ctx) => {
    if (isMainInteractive(ctx)) report("tool_execution_end", ctx);
  });
  pi.on("tool_approval_requested", (_event, ctx) => {
    if (isMainInteractive(ctx)) report("tool_approval_requested", ctx);
  });
  pi.on("session_shutdown", (event, ctx) => {
    pendingPrime = "";
    pendingPrimePromise = null;
    if (!isMainInteractive(ctx)) return;
    const extra = {};
    if (typeof event?.reason === "string" && event.reason) extra.reason = event.reason;
    report("session_shutdown", ctx, extra);
  });
}
`
