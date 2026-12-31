package agenthook

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHookSendsTheEventOrStaysQuiet(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mabuchii-hook-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			got <- line
			conn.Close()
		}
	}()
	env := map[string]string{SocketEnv: sock}
	run := func(in io.Reader) { Run([]string{"claude"}, in, func(k string) string { return env[k] }) }
	event := `{"hook_event_name":"Stop","last_assistant_message":"ok","tool_input":{"secret":"x"}}`

	run(strings.NewReader(event)) // outside a pane
	env["MABUCHII_PANE_ID"], env["MABUCHII_TASK_ID"] = "p1", "t1"
	run(strings.NewReader("{broken"))
	run(strings.NewReader(event))
	line := <-got
	for _, want := range []string{`"agent.hook"`, `"paneId":"p1"`, `"taskId":"t1"`, `"harness":"claude"`, `"last_assistant_message":"ok"`} {
		if !strings.Contains(line, want) {
			t.Errorf("no %s in %s", want, line)
		}
	}
	if strings.Contains(line, "secret") {
		t.Errorf("sent more than it uses: %s", line)
	}

	// An input that never ends must not hold up the tool.
	r, w := io.Pipe()
	defer w.Close()
	start := time.Now()
	run(r)
	if took := time.Since(start); took > 2*Limit {
		t.Errorf("took %v", took)
	}
}
