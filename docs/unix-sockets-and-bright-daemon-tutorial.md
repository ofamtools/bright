# Unix Domain Sockets & How `bright daemon` Talks to the Main TUI

A practical architecture breakdown + hands-on interactive lab you can run live against `~/.local/share/bright/bright.sock`.

---

## 1. Direct Answers: How `bright daemon` Communicates

### How does the daemon talk to the main TUI?
Every `bright` TUI client opens **two persistent Unix domain socket connections** to `~/.local/share/bright/bright.sock`:

1. **`reqConn` (Request / Response RPC):**
   - Sends newline-delimited JSON commands (`mux.write` for raw keystrokes, `mux.spawn`, `mux.resize`, `mux.snapshot_cells`, `pipeline.run_async`, `daemon.status`).
   - Receives a private JSON response on that exact same connection.
   - `mux.snapshot_cells` packs the entire VT100 terminal screen into **14 raw bytes per cell** (`rune[4] + fg[4] + bg[4] + attrs[1] + width[1]`) inside base64 — a 160×45 screen transfers in **<0.3ms**.
2. **`subConn` (Server-Push Event Stream):**
   - Sends `{"method":"subscribe"}` once on connect.
   - Stays open while the daemon pushes lightweight JSON events (`dirty`, `panes`, `store`) whenever any PTY outputs bytes, changes status, or SQLite WAL is updated.
   - Because the client caches `[]mux.PaneInfo` from `subConn` pushes and caches `vt.Snapshot` by `pane.Epoch`, **60fps rendering does 0 socket round-trips for idle panes and 0 polling**.

### Do all things connected to the socket get the same messages?
**No for RPC calls. Yes for `subscribe` broadcasts.**

| Channel | Who Receives It? | Example |
|---|---|---|
| **Request/Response (`reqConn`)** | **Only the caller's socket fd** | `bright pane snapshot` or `bright daemon status` replies go *only* to that CLI process — never leaked to the TUI. |
| **Push Stream (`subscribe` / `subConn`)** | **Every subscribed client** (`s.subs` fan-out) | If you open **two** `bright` TUI windows simultaneously, both subscribe and repaint in lockstep whenever any pane emits output or a pipeline advances. |

```mermaid
flowchart LR
    subgraph Daemon["bright daemon (detached · Setsid=true · ignores SIGHUP)"]
        SOCK["Unix Socket<br/>~/.local/share/bright/bright.sock"]
        MUX["mux.Multiplexer<br/>(Live PTYs: agy, claude, codex, zsh)"]
        PIPE["pipeline.Engine + scheduler.Engine"]
        SUBS["s.subs broadcast hub<br/>(dirty / panes / store)"]
        DB["SQLite WAL<br/>bright.db"]
    end

    subgraph TUI1["Main TUI #1"]
        R1["reqConn (private RPC)"]
        S1["subConn (subscribed push)"]
    end

    subgraph TUI2["Optional TUI #2"]
        S2["subConn (subscribed push)"]
    end

    subgraph CLI["CLI / Agent (`bright pane ...`)"]
        RC["short-lived reqConn"]
    end

    R1 <-->|"mux.write / snapshot_cells"| SOCK
    RC <-->|"pane.snapshot / pipeline.advance"| SOCK
    SUBS -->|"fan-out push"| S1
    SUBS -->|"same fan-out push"| S2
    SOCK --- MUX
    SOCK --- PIPE
    MUX --> SUBS
    PIPE --> DB
    DB --> SUBS
```

---

## 2. What a Unix Domain Socket Actually Is

A Unix domain socket (`AF_UNIX`) is an **in-kernel bidirectional byte pipe** addressed by a filesystem path instead of an IP address and TCP port.

### Key Mental Model
- **The `.sock` file is NOT a real file on disk.** It has `0 bytes` of file data. It is simply an **inode rendezvous name** (shown with `s` in `srw-------` under `ls -la`) that lets two unrelated processes find the same kernel socket buffer.
- **Zero TCP/IP overhead:** Data never touches Ethernet, loopback routing, IP headers, TCP checksums, or port exhaustion. The kernel copies bytes directly from Process A's memory buffer into Process B's memory buffer.
- **One socket path, many independent connections:** Just like a TCP port (`:8080`), calling `accept()` on `bright.sock` hands the server a **brand-new private file descriptor (`net.Conn`) per client**. That is why 10 clients can all connect to the exact same path `~/.local/share/bright/bright.sock` without their RPC replies ever mixing!
- **Filesystem permissions = authentication:** `bright` sets `chmod 0600` on `bright.sock`, so only your macOS user account can connect — no localhost port exposed to other users or browsers.
- **macOS gotcha (104-byte path limit):** `sockaddr_un.sun_path` is fixed at 104 bytes on macOS (`108` on Linux). Long temp paths can fail `bind()`, which is why daemon sockets live in short paths like `~/.local/share/bright/bright.sock` or `/tmp/...`.
- **Stale sockets:** If a daemon crashes via `SIGKILL`, the `.sock` inode stays on disk even though nobody is listening (`ECONNREFUSED`). `bright daemon` probes with a 200ms dial first; if refused, it safely unlinks the stale inode and re-binds.

### TCP vs. Unix Domain Socket
| Property | TCP (`127.0.0.1:PORT`) | Unix Socket (`bright.sock`) |
|---|---|---|
| Address | IP + 16-bit port | Filesystem path (`AF_UNIX`) |
| Speed | Loopback IP + TCP stack | Direct kernel buffer copy (~2–3× faster) |
| Auth | Open to any local user/process | Standard POSIX file permissions (`0600`) |
| Port collisions | Common | None (scoped per DB directory) |
| Remote access | Native | Forward cleanly via `ssh -L local.sock:remote.sock` |

---

## 3. Hands-On Interactive Lab (Run Live Against `bright`!)

First, make sure the daemon is running:

```bash
bright daemon start
bright daemon status
```

### Lab 1 — Inspect the Socket Inode & Connected Processes
See the `s` (socket) file type, `0600` permissions, and every open file descriptor pointing to it:

```bash
ls -la ~/.local/share/bright/bright.sock
file ~/.local/share/bright/bright.sock
lsof -U | grep bright.sock
```

Look closely at `lsof -U`:
- One `LISTEN` socket owned by `bright` (the daemon).
- Two `CONNECTED` sockets per open `bright` TUI (`reqConn` + `subConn`).

### Lab 2 — Talk Raw JSON-RPC Directly Over the Socket with `nc -U`
You don't even need the `bright` client to talk to the daemon — macOS ships with `nc -U` (netcat for Unix sockets)!

```bash
printf '{"id":1,"method":"daemon.ping"}\n' | nc -U ~/.local/share/bright/bright.sock
```

Try querying full live daemon status and pane list:

```bash
printf '{"id":2,"method":"daemon.status"}\n' | nc -U ~/.local/share/bright/bright.sock | jq .
printf '{"id":3,"method":"mux.list"}\n' | nc -U ~/.local/share/bright/bright.sock | jq .
```

Or open an **interactive REPL** directly into the socket (type a JSON line and press Enter; `Ctrl+C` to exit):

```bash
nc -U ~/.local/share/bright/bright.sock
```
Then paste these one by one:
```json
{"id":1,"method":"daemon.ping"}
{"id":2,"method":"mux.list"}
{"id":3,"method":"daemon.status"}
```

### Lab 3 — Watch Live Broadcast Events in Real Time (`subscribe`)
Open **Terminal A** and subscribe to the daemon's push stream:

```bash
(printf '{"method":"subscribe"}\n'; cat) | nc -U ~/.local/share/bright/bright.sock
```

Now in **Terminal B**, open `bright` (or run `bright pane spawn --harness shell --title "Socket Lab"`) and type inside a pane.
Watch **Terminal A** light up instantaneously with live JSON push frames:
- `{"event":"panes","panes":[...]}` on connect and pane lifecycle changes
- `{"event":"dirty","paneId":"pane-...","panes":[...]}` every time a PTY emits bytes
- `{"event":"store"}` every time SQLite state mutates

### Lab 4 — Prove Private RPC vs. Shared Broadcast
1. Keep **Terminal A** subscribed (`subscribe`).
2. Open **Terminal B** and ALSO subscribe (`subscribe`).
3. In **Terminal C**, run a private RPC:
   ```bash
   printf '{"id":99,"method":"daemon.ping"}\n' | nc -U ~/.local/share/bright/bright.sock
   ```
   - **Observe:** Only **Terminal C** gets `{"id":99,"data":{"pid":...,"pong":true}}`. Terminals A and B receive **nothing**!
4. Now spawn a pane from **Terminal C**:
   ```bash
   printf '{"id":100,"method":"mux.spawn","params":{"id":"lab-shell","title":"Lab Shell","harness":"shell","command":"sh"}}\n' | nc -U ~/.local/share/bright/bright.sock
   ```
   - **Observe:** **BOTH Terminal A and Terminal B** simultaneously receive the `panes` broadcast, AND if `bright` TUI is open, the pane pops onto `[3] Agents` live!
5. Send a command to that pane and read its VT100 screen text straight over raw `nc -U`:
   ```bash
   printf '{"id":101,"method":"mux.send_line","params":{"id":"lab-shell","text":"echo HELLO_FROM_UNIX_SOCKET","submit":true}}\n' | nc -U ~/.local/share/bright/bright.sock
   sleep 0.3
   printf '{"id":102,"method":"mux.snapshot_text","params":{"id":"lab-shell"}}\n' | nc -U ~/.local/share/bright/bright.sock | jq -r '.data.text'
   ```
6. Clean up the lab pane:
   ```bash
   printf '{"id":103,"method":"mux.close","params":{"id":"lab-shell"}}\n' | nc -U ~/.local/share/bright/bright.sock
   ```

### Lab 5 — Prove Restart Survival (`ctrl+q` Never Kills Sessions!)
1. Start `bright`, spawn a shell or agent pane, run `sleep 300 &` or start a conversation.
2. Press `ctrl+q` to quit the TUI completely.
3. Run `bright daemon status` — your pane is **still alive** inside the daemon!
4. Launch `bright` again — instant reattach to the exact live screen and cursor!

### Lab 6 — Build a 12-Line Throwaway Unix Socket Server in Python
To feel `bind` → `listen` → `accept` → `connect` yourself in 10 seconds:

```bash
python3 -c '
import os, socket
path = "/tmp/my-echo.sock"
if os.path.exists(path): os.unlink(path)
srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
srv.bind(path); srv.listen(5)
print("Listening on", path)
while True:
    conn, _ = srv.accept()
    data = conn.recv(4096)
    conn.sendall(b"ECHO: " + data)
    conn.close()
'
```
In another terminal, poke it with `nc -U`:
```bash
echo "hello kernel buffer" | nc -U /tmp/my-echo.sock
```
Clean up when done: `rm -f /tmp/my-echo.sock`.

---

## 4. Source Code Map in `bright`
- **Wire protocol & 14-byte cell codec:** `internal/daemon/protocol.go`
- **Detached server & broadcast hub:** `internal/daemon/server.go`
- **Zero-lag cached client (`mux.Backend` + `pipeline.Runner`):** `internal/daemon/client.go`
- **Lifecycle CLI (`start|stop|status|restart|serve`):** `cmd/bright/main.go`
