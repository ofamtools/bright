package rpcpipe

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

// A daemon that is late with its version must not have that answer read by the next call.
func TestLateVersionClosesTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ours, theirs := net.Pipe()
		defer theirs.Close()
		go func() {
			rdr := bufio.NewReader(theirs)
			_, _ = rdr.ReadBytes('\n')
			_ = json.NewEncoder(theirs).Encode(respWire{Error: "unknown daemon method"})
			_, _ = rdr.ReadBytes('\n') // daemon.status, never answered
		}()
		var p Pipe
		p.Attach(ours)
		err := p.Call("", nil, 0, nil, 1, "new.method", nil, time.Second, nil, func(text string, version func() string) error {
			if got := version(); got != "" {
				t.Errorf("version = %q", got)
			}
			return errors.New(text)
		})
		if err == nil || p.conn != nil {
			t.Fatalf("err = %v, connection still open = %v", err, p.conn != nil)
		}
	})
}
