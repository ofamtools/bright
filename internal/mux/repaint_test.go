package mux

import "testing"

func TestResizeRepaintIsNotWork(t *testing.T) {
	m := newMux(t)
	spawn(t, m, "p", `trap 'echo REPAINT' WINCH; printf 'ready> '; while :; do sleep 0.05; done & while :; do read -r l && echo "got:$l"; done`)
	idle := func() bool { info, _ := m.Get("p"); return info.Status == "idle" }
	waitText(t, m, "p", "ready>")
	eventually(t, "a quiet pane", idle)

	if err := m.Resize("p", 100, 30); err != nil {
		t.Fatal(err)
	}
	waitText(t, m, "p", "REPAINT")
	if !idle() {
		t.Error("redrawing after a resize made an idle pane look busy")
	}
	if err := m.Write("p", []byte("hi\r")); err != nil {
		t.Fatal(err)
	}
	waitText(t, m, "p", "got:hi")
	if idle() {
		t.Error("the answer to typed input did not count as work")
	}
}
