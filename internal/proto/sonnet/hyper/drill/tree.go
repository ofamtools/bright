package drill

type node struct {
	name, note string
	slow       bool // its preview answers late
	body       []string
	kids       []*node
}

func file(name, note string, slow bool, body ...string) *node {
	return &node{name: name, note: note, slow: slow, body: body}
}

func dir(name, note string, slow bool, kids ...*node) *node {
	n := &node{name: name, note: note, slow: slow, kids: kids}
	for _, k := range kids {
		n.body = append(n.body, k.name+"  "+k.note)
	}
	return n
}

// tree is a fresh copy of the sample work: tasks, lanes, commits, files.
func tree() *node {
	return dir("bright", "3 tasks", false,
		dir("T-212 daemon", "2 lanes", true,
			dir("lane/daemon-mux", "review", true,
				dir("4c1e9a2 fix err shadow", "2 files", false,
					file("server.go", "+1 -1", true, "- conn, err := d.dial(timeout)", "+ conn, dialErr := d.dial(timeout)"),
					file("server_test.go", "+24", false, "+ func TestStaleSocket(t *testing.T) {", "+   // dial, unlink, retry once"),
				),
				dir("a3433a8 retry handshake", "1 file", false,
					file("handshake.go", "+88 -12", false, "+ for try := range 2 {", "+   if err := hello(c); err == nil {"),
				),
			),
			dir("lane/daemon-docs", "done", false,
				dir("9b02f11 retry design", "1 file", false,
					file("daemon.md", "+214", false, "# Handshake retry", "Unlink a stale socket, then retry."),
				),
			),
		),
		dir("T-219 nouns", "1 lane", false,
			dir("lane/store-migrate", "running", false,
				dir("77d1c40 backfill", "1 file", true,
					file("migrate.go", "+61 -3", true, "+ for _, l := range lanes {", "+   l.Project = task.Project"),
				),
			),
		),
		dir("T-221 keymap", "1 lane", false,
			dir("lane/keymap-audit", "blocked", false,
				dir("2ee9b07 clash test", "1 file", false,
					file("clash_test.go", "+40", false, "+ if len(seen[key]) > 1 {", "+   t.Errorf(\"clash %s\", key)"),
				),
			),
		),
	)
}
