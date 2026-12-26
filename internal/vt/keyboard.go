package vt

import (
	"strconv"
	"sync"
)

// maxKeyboardStack is how many kitty keyboard modes a program can put on top of each other.
const maxKeyboardStack = 16

// keyEventFlag asks for key repeat and release. Bright's own terminal does not report them to
// Bright, so the answer to a query leaves this flag out.
const keyEventFlag = 2

// KeyboardState is what the programs of a terminal asked for: the kitty keyboard flags of each
// screen, the ones in force last, and the level of xterm's modifyOtherKeys, which is one for
// both screens.
type KeyboardState struct {
	Main   []int `json:"main,omitempty"`
	Alt    []int `json:"alt,omitempty"`
	Modify int   `json:"modify,omitempty"`
}

type keyboard struct {
	main, alt []int
	modify    int
	asked     uint64 // counts the requests
}

func newKeyboard(st KeyboardState) keyboard {
	return keyboard{main: append([]int(nil), st.Main...), alt: append([]int(nil), st.Alt...), modify: st.Modify}
}

func (k *keyboard) state() KeyboardState {
	return KeyboardState{Main: append([]int(nil), k.main...), Alt: append([]int(nil), k.alt...), Modify: k.modify}
}

func (k *keyboard) stack(alt bool) *[]int {
	if alt {
		return &k.alt
	}
	return &k.main
}

func (k *keyboard) flags(alt bool) int {
	if s := *k.stack(alt); len(s) > 0 {
		return s[len(s)-1]
	}
	return 0
}

func (k *keyboard) inForce(alt bool) (kitty, modify int, asked uint64) {
	return k.flags(alt), k.modify, k.asked
}

func (k *keyboard) push(alt bool, flags int) {
	s := append(*k.stack(alt), flags&31)
	if len(s) > maxKeyboardStack {
		s = s[1:]
	}
	*k.stack(alt) = s
	k.asked++
}

func (k *keyboard) pop(alt bool, n int) {
	s := k.stack(alt)
	*s = (*s)[:max(0, len(*s)-n)]
}

// set changes the flags in force: mode 1 replaces them, 2 adds to them and 3 takes away.
func (k *keyboard) set(alt bool, flags, mode int) {
	old := k.flags(alt)
	switch mode {
	case 2:
		flags |= old
	case 3:
		flags = old &^ flags
	}
	k.pop(alt, 1)
	k.push(alt, flags)
}

func (k *keyboard) setModify(level int) {
	k.modify = level
	k.asked++
}

func (k *keyboard) clear() { k.main, k.alt, k.modify = nil, nil, 0 }

// request handles the sequences that choose or ask for a keyboard mode, and returns the answer.
func (k *keyboard) request(prefix, final byte, params []int, alt bool) string {
	arg := func(i, def int) int {
		if i < len(params) && params[i] > 0 {
			return params[i]
		}
		return def
	}
	switch string([]byte{prefix, final}) {
	case ">u":
		k.push(alt, arg(0, 0))
	case "<u":
		k.pop(alt, arg(0, 1))
	case "=u":
		k.set(alt, arg(0, 0), arg(1, 1))
	case "?u":
		return "\x1b[?" + strconv.Itoa(k.flags(alt)&^keyEventFlag) + "u"
	case ">m":
		if resource := arg(0, 0); resource == 4 || resource == 0 {
			k.setModify(arg(1, 0))
		}
	case ">n":
		if arg(0, 0) == 4 {
			k.setModify(0)
		}
	case "?m":
		if arg(0, 0) == 4 {
			return "\x1b[>4;" + strconv.Itoa(k.modify) + "m"
		}
	}
	return ""
}

// Keyboard returns the kitty flags in force on the shown screen, the level of modifyOtherKeys,
// and a count that grows with every request.
func (t *Terminal) Keyboard() (kitty, modify int, asked uint64) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.keys.inForce(t.inAlt)
}

// SetKeyboard replaces what the programs asked for.
func (t *Terminal) SetKeyboard(st KeyboardState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.keys = newKeyboard(st)
}

// answers sends the answers of a terminal one after the other, in the order of the questions:
// a program that asks for its keyboard mode and then for the kind of terminal takes the second
// answer as a sign that no first one comes.
type answers struct {
	mu    sync.Mutex
	queue [][]byte
	busy  bool
}

func (a *answers) add(data []byte, send func([]byte)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.queue = append(a.queue, append([]byte(nil), data...))
	if !a.busy {
		a.busy = true
		go a.run(send)
	}
}

func (a *answers) run(send func([]byte)) {
	for {
		data, ok := a.next()
		if !ok {
			return
		}
		send(data)
	}
}

func (a *answers) next() ([]byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.queue) == 0 {
		a.busy = false
		return nil, false
	}
	data := a.queue[0]
	a.queue = a.queue[1:]
	return data, true
}
