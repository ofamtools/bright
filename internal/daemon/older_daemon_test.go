package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/mux"
)

// TestACallThatTheDaemonDoesNotKnow asks a daemon of the same version, and then an older one.
func TestACallThatTheDaemonDoesNotKnow(t *testing.T) {
	was := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = was })
	buildinfo.Version = "v0.3.7"
	for _, tc := range []struct {
		version string
		older   bool
	}{{"v0.3.7", false}, {"v0.3.6", true}} {
		sock := answering(t, tc.version)
		c, err := Dial(sock)
		if err != nil {
			t.Fatal(err)
		}
		err = c.call("no.such", nil, nil)
		says := err != nil && strings.Contains(err.Error(), "this needs v0.3.7; the daemon is v0.3.6 and follows")
		if says != tc.older || !strings.Contains(err.Error(), `unknown daemon method "no.such"`) {
			t.Errorf("beside %s: %v", tc.version, err)
		}
		if err := c.WriteKeys("pane-1", []byte("x")); err != mux.ErrPlainKeysOnly {
			t.Errorf("a key gives %v, so it is not sent the old way", err)
		}
		_ = c.Detach()
	}
}

// answering is a daemon that only knows its status.
func answering(t *testing.T, version string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "bright-ans-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				in, out := bufio.NewScanner(conn), json.NewEncoder(conn)
				for in.Scan() {
					var req rpcReq
					_ = json.Unmarshal(in.Bytes(), &req)
					if req.Method == "daemon.status" {
						data, _ := json.Marshal(Status{Version: version})
						_ = out.Encode(rpcResp{ID: req.ID, Data: data})
						continue
					}
					_ = out.Encode(rpcResp{ID: req.ID, Error: fmt.Sprintf("unknown daemon method %q", req.Method)})
				}
			}()
		}
	}()
	return sock
}
