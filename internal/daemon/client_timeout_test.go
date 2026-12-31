package daemon

import (
	"testing"
	"time"
)

func TestRPCCallTimeoutCoversMuxDeliverSubmitWindow(t *testing.T) {
	// mux.Deliver runs up to 4 submit attempts (~3.52s total) plus input-lock wait,
	// and agent.hook/agent.event persist multiple SQLite records and relations,
	// so none of them may fall into the 3s default.
	for _, method := range []string{"mux.deliver", "mux.send_line", "mux.attend", "agent.hook", "agent.event"} {
		if got := rpcCallTimeout(method); got < 10*time.Second {
			t.Errorf("rpcCallTimeout(%q) = %v, want >= 10s", method, got)
		}
	}
}
