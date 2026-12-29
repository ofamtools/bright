package daemon

import (
	"testing"
	"time"
)

func TestRPCCallTimeoutCoversMuxDeliverSubmitWindow(t *testing.T) {
	// mux.Deliver runs up to 4 submit attempts (~3.52s total) plus input-lock wait,
	// so mux.deliver / mux.send_line / mux.attend must never fall into the 3s default.
	for _, method := range []string{"mux.deliver", "mux.send_line", "mux.attend"} {
		if got := rpcCallTimeout(method); got < 10*time.Second {
			t.Errorf("rpcCallTimeout(%q) = %v, want >= 10s", method, got)
		}
	}
}
