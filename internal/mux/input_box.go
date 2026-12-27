package mux

import (
	"bytes"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// BoxState says what the input box of a pane's program holds, as far as the keys tell.
type BoxState string

const (
	BoxEmpty  BoxState = "empty"
	BoxTyped  BoxState = "typed"  // the user's unsent text
	BoxUnsure BoxState = "unsure" // recalled, completed or edited in a way the keys do not show
)

const (
	pasteEnd = "\x1b[201~"
	// burstGap separates two spells of typing.
	burstGap = 1200 * time.Millisecond
	// echoTime is how long output after a key still counts as its echo.
	echoTime = 400 * time.Millisecond
	// silentTurn is how long a tool can think without any output.
	silentTurn = 30 * time.Second
	// maxUnsent is how much of the text other processes get to see.
	maxUnsent = 240
)

// inputBox follows the user's keys to know if a program's input box has unsent text. Its one
// forbidden mistake is to call a box empty that is not: a message would then be sent together
// with the user's text. So every key it cannot follow makes it unsure, and only a key that
// surely empties the box makes it empty again.
type inputBox struct {
	// turn is held by whoever writes to the program, so that no key lands inside a message.
	turn sync.Mutex

	mu            sync.Mutex
	state         BoxState
	text          []rune
	moved         bool // the caret may not be at the end
	rough         bool // text is close to what is in the box, but maybe not the same
	pasted        bool // a tool can show a paste as one sign and erase it with one key
	pasting       bool
	rest          []byte // a sequence that is not complete yet
	lastEsc       bool
	entered       bool      // the last key was enter
	submitted     bool      // the last key submitted input (enter or dialog choice, not paste/continuation)
	everSubmitted bool      // at least one submission happened since the pane started
	typed         bool      // there was a key that is no click, scroll or arrow
	lastKey       time.Time // the last key; clicks, scrolls and focus are not keys
	submittedAt   time.Time // last time a prompt was sent
	answeredAt    time.Time // last key that can answer a question
	passiveAt     time.Time // last click, scroll or focus
	passiveBusy   bool      // the program worked when this spell of scrolling began
	busy          bool      // the program worked when this spell of typing began
	own           time.Time // last output that was no echo
	inTurn        bool      // the tool said that it began a turn, and not yet that it ended it
	over          bool      // the tool said that its turn ended, and nothing was sent since
	interruptedAt time.Time // last ctrl+c pressed while busy or mid-turn
}

// newInputBox starts from a saved state. A state that nobody saved is unsure.
func newInputBox(state BoxState, text string, exact bool) *inputBox {
	if state != BoxEmpty && state != BoxTyped {
		state = BoxUnsure
	}
	// Without exact the saved text can be cut off, and the caret can be anywhere.
	return &inputBox{state: state, text: []rune(text), moved: text != "" && !exact, rough: text != "" && !exact}
}

func (b *inputBox) lock()   { b.turn.Lock() }
func (b *inputBox) unlock() { b.turn.Unlock() }

func (b *inputBox) export() (BoxState, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.text
	if len(text) > maxUnsent {
		text = text[:maxUnsent]
	}
	return b.state, string(text)
}

// exact returns the whole unsent text if it is known to the last letter.
func (b *inputBox) exact() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.text), b.state == BoxTyped && !b.moved && !b.rough && !b.pasting && len(b.rest) == 0
}

func (b *inputBox) everTyped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.typed
}

// noteTyped brings back what was known before an upgrade.
func (b *inputBox) noteTyped(typed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.typed = typed
}

// doubt records that nobody knows what is in the box.
func (b *inputBox) doubt() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = BoxUnsure
}

// turnOver reports whether the tool itself said that it is done.
func (b *inputBox) turnOver() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.over
}

// noteOutput remembers output that is no echo of a key: the program works by itself.
// Output right after Enter or a dialog choice counts as a response to the submission,
// not a typing echo. A program that worked already when the keys began goes on working.
func (b *inputBox) noteOutput(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	echo := now.Sub(b.lastKey) <= echoTime && !b.submitted && !b.busy
	redraw := now.Sub(b.passiveAt) <= echoTime && !b.passiveBusy
	if echo || redraw {
		return false
	}
	b.own = now
	return true
}

func (b *inputBox) quietFor(now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return now.Sub(b.lastKey)
}

// settle records that the box was seen to be empty.
func (b *inputBox) settle() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.empty()
}

// sent records that Bright pressed enter after a whole message. Nothing of it is the user's text,
// also if it ends in a way that keeps a typed prompt open, such as with a file name.
func (b *inputBox) sent(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.empty()
	b.submittedAt = now
}

// promptTaken is the tool's own word that it took in a prompt. Keys after the enter belong to
// the next one, so the box is only empty if there were none.
func (b *inputBox) promptTaken() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inTurn, b.over = true, false
	b.everSubmitted = true
	b.interruptedAt = time.Time{}
	if b.entered {
		b.empty()
	}
}

func (b *inputBox) turnEnded() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inTurn, b.over = false, true
	b.interruptedAt = time.Time{}
}

func (b *inputBox) noteRunning() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inTurn, b.over = true, false
	b.interruptedAt = time.Time{}
}

func (b *inputBox) inActiveTurn() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inTurn
}

func (b *inputBox) hasSubmitted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.everSubmitted
}

// endInterrupted ends the turn that was interrupted at a time, unless a new one began since.
func (b *inputBox) endInterrupted(at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.interruptedAt.Equal(at) {
		b.inTurn, b.over = false, true
		b.interruptedAt = time.Time{}
	}
}

func (b *inputBox) lastSubmission() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.submittedAt
}

// resumeFrom counts an answer that set the program to work again as a submission.
func (b *inputBox) resumeFrom(at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if at.After(b.submittedAt) {
		b.submittedAt = at
	}
}

func (b *inputBox) lastAnswer() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.answeredAt
}

func (b *inputBox) lastInterrupt() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.interruptedAt
}

func (b *inputBox) exportTurn() (inTurn, over, everSubmitted bool, submittedAt time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inTurn, b.over, b.everSubmitted, b.submittedAt
}

func (b *inputBox) restoreTurn(inTurn, over, everSubmitted bool, submittedAt time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inTurn, b.over, b.everSubmitted, b.submittedAt = inTurn, over, everSubmitted, submittedAt
}

// midTurn believes the tool while it is silent, but not forever: an interrupted turn has no end.
func (b *inputBox) midTurn(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inTurn && now.Sub(b.own) < silentTurn
}

// scene is what the box needs to know about the program to read a key.
type scene struct {
	shell  bool
	dialog func() bool // a question of the program takes the keys
}

// feed reads the keys that go to the program.
func (b *inputBox) feed(data []byte, now time.Time, sc scene) {
	b.mu.Lock()
	defer b.mu.Unlock()
	working := now.Sub(b.own) < burstGap
	data = append(b.rest, data...)
	b.rest = nil
	for len(data) > 0 {
		if n := passiveLen(data); n > 0 && !b.pasting {
			b.notePassive(now, working)
			data = data[n:]
			continue
		}
		if now.Sub(b.lastKey) > burstGap {
			b.busy = working
		}
		submitted := b.submitted
		b.submitted = false
		answers := !b.pasting && canAnswer(data)
		filled := b.state != BoxEmpty // enter in an empty box sends nothing
		n := b.next(data, b.busy || working, sc)
		if n == 0 {
			b.submitted = submitted
			b.rest = append([]byte(nil), data...)
			return
		}
		b.lastKey = now
		if answers {
			b.answeredAt = now
		}
		if filled && b.submitted && b.state == BoxEmpty {
			b.submittedAt = now
		}
		if data[0] == 0x03 && (b.busy || working || b.inTurn) {
			b.interruptedAt = now
		}
		b.typed = b.typed || data[0] != 0x1b || n == 1
		b.entered = data[0] == '\r' && !b.pasting
		data = data[n:]
	}
}

// passiveLen is the length of a click, scroll or focus report at the start of data, or 0. The
// terminal sends those without any key, so they neither type nor answer anything.
func passiveLen(data []byte) int {
	if !bytes.HasPrefix(data, []byte("\x1b[")) {
		return 0
	}
	end := 2
	for end < len(data) && (data[end] < 0x40 || data[end] > 0x7e) {
		end++
	}
	if end == len(data) {
		return 0
	}
	focus := end == 2 && (data[end] == 'I' || data[end] == 'O')
	mouse := end > 2 && (data[end] == 'M' || data[end] == 'm')
	if focus || mouse {
		return end + 1
	}
	return 0
}

func (b *inputBox) notePassive(now time.Time, working bool) {
	b.lastEsc = false
	if now.Sub(b.passiveAt) > burstGap {
		b.passiveBusy = working || now.Sub(b.submittedAt) < burstGap
	}
	b.passiveAt = now
}

// canAnswer reports whether the key at the start of data can answer a question: enter, a digit,
// y, n, esc or ctrl+c. Arrows only move the choice.
func canAnswer(data []byte) bool {
	c := data[0]
	return c == '\r' || c == 0x03 || c >= '0' && c <= '9' || strings.IndexByte("yYnN", c) >= 0 || c == 0x1b && len(data) == 1
}

// next reads one key and returns its length, or 0 if it is not complete.
func (b *inputBox) next(data []byte, working bool, sc scene) int {
	c := data[0]
	if c == 0x1b && b.pasting && !bytes.HasPrefix(data, []byte(pasteEnd)) {
		if strings.HasPrefix(pasteEnd, string(data[:min(len(data), len(pasteEnd))])) {
			return 0
		}
		b.rough = true // text of the paste; what the program makes of it is not known
		return 1
	}
	if c == 0x1b {
		return b.escape(data, working, sc)
	}
	b.lastEsc = false
	if b.pasting && (c == '\r' || c == '\n' || c == '\t') {
		b.rough = b.rough || c == '\t'
		b.add('\n')
		return 1
	}
	if c >= 0x20 && c != 0x7f {
		if !utf8.FullRune(data) {
			return 0
		}
		r, n := utf8.DecodeRune(data)
		if unicode.IsDigit(r) && b.state == BoxEmpty && !b.pasting && sc.dialog() {
			b.submitted = true
			return n // it picks an answer
		}
		b.add(r)
		return n
	}
	b.control(c, working, sc)
	return 1
}

func (b *inputBox) control(c byte, working bool, sc scene) {
	switch c {
	case '\r':
		b.enter(sc)
	case '\n': // ctrl+j is a new line in agents
		b.add('\n')
	case 0x7f, 0x08:
		b.erase(func(text []rune) []rune { return text[:len(text)-1] })
	case 0x17: // ctrl+w
		b.erase(func(text []rune) []rune {
			kept := []rune(strings.TrimRightFunc(string(text), unicode.IsSpace))
			for len(kept) > 0 && !unicode.IsSpace(kept[len(kept)-1]) {
				// Programs differ in where a word ends.
				if r := kept[len(kept)-1]; !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					b.moved = true
				}
				kept = kept[:len(kept)-1]
			}
			return kept
		})
	case 0x15: // ctrl+u clears up to the caret, in one line
		if b.state == BoxTyped && !b.moved && !strings.ContainsRune(string(b.text), '\n') {
			b.empty()
		} else if b.state != BoxEmpty {
			b.state = BoxUnsure
		}
	case 0x03: // ctrl+c clears the box, but at work it stops the agent, which can bring text back
		if working {
			b.state = BoxUnsure
		} else {
			b.empty()
		}
	case 0x01, 0x02, 0x04, 0x05, 0x06, 0x0b: // caret, delete and cut to the end
		b.moved = b.moved || b.state != BoxEmpty
	case 0x0c, 0x0f, 0x14, 0x00: // redraw, open the transcript, tasks: the text stays
	default: // completion, history, search, yank, stash, undo, editor
		if c != '\t' || !sc.dialog() {
			b.state = BoxUnsure
		}
	}
}

// erase removes from the end of the text. With the caret elsewhere, nobody knows what is left.
func (b *inputBox) erase(cut func([]rune) []rune) {
	if b.state != BoxTyped || b.moved || len(b.text) == 0 {
		return
	}
	// What one erase key removes from a paste or a joined letter differs between tools.
	if b.pasted || b.text[len(b.text)-1] >= 0x300 {
		b.rough = true
	}
	b.text = cut(b.text)
	switch {
	case len(b.text) > 0:
	case b.moved:
		b.state = BoxUnsure
	default:
		b.empty()
	}
}

func (b *inputBox) enter(sc scene) {
	if sc.dialog() {
		b.submitted = true
		return // it answers a question; the text in the box stays
	}
	text := string(b.text)
	fields := strings.Fields(text)
	switch {
	case b.state == BoxTyped && strings.HasSuffix(text, `\`):
		b.rough = true // the tool takes the backslash away
		b.add('\n')
		return
	case sc.shell && (strings.Count(text, `"`)%2 == 1 || strings.Count(text, "'")%2 == 1):
		b.add('\n') // the shell asks for the rest of the quoted text
		return
	case len(fields) > 0 && strings.HasPrefix(fields[len(fields)-1], "@") && !strings.HasSuffix(text, " "):
		b.state = BoxUnsure // it picks a file from the list, or sends
		b.add(' ')
		return
	}
	b.empty()
	b.busy, b.over = true, false
	b.submitted, b.everSubmitted = true, true
}

func (b *inputBox) escape(data []byte, working bool, sc scene) int {
	if len(data) == 1 { // the esc key itself: a sequence arrives in one piece
		if (b.lastEsc || working) && !sc.dialog() {
			b.state = BoxUnsure // clears the box, or brings an earlier text back
		}
		b.lastEsc = !b.lastEsc
		b.moved = true // in vim mode the keys that follow are commands, and backspace deletes nothing
		return 1
	}
	b.lastEsc = false
	switch data[1] {
	case '[':
		return b.csi(data, sc)
	case 'O':
		if len(data) < 3 {
			return 0
		}
		b.arrow(data[2], sc)
		return 3
	case '\r', '\n': // alt+enter
		b.add('\n')
	case 0x1b:
		b.state = BoxUnsure
		return 1
	default: // alt with a letter: moves or deletes a word, or toggles something
		if b.state == BoxEmpty {
			b.state = BoxUnsure // alt+y, alt+p and others can bring text
		}
		b.moved = true
	}
	return 2
}

func (b *inputBox) csi(data []byte, sc scene) int {
	end := 2
	for end < len(data) && (data[end] < 0x40 || data[end] > 0x7e) {
		end++
	}
	if end == len(data) {
		return 0
	}
	args, final := string(data[2:end]), data[end]
	switch {
	case final == '~' && args == "200":
		b.pasting, b.pasted = true, true
	case final == '~' && args == "201":
		b.pasting = false
	case final == 'u' && strings.HasPrefix(args, "13;"):
		b.add('\n')
	case strings.IndexByte("IOMmZ", final) >= 0: // focus, mouse, shift+tab
	case final == '~' && (args == "5" || args == "6"): // scrolls
	case strings.IndexByte("ABCDHF", final) >= 0:
		b.arrow(final, sc)
	case final == '~' && strings.HasPrefix(args, "3"):
		b.moved = b.moved || b.state != BoxEmpty
	default:
		b.state = BoxUnsure
	}
	return end + 1
}

// arrow keys recall earlier prompts, or accept a suggested one.
func (b *inputBox) arrow(final byte, sc scene) {
	switch {
	case final == 'D', final == 'H', final == 'F', final == 'C' && b.state == BoxTyped:
		b.moved = b.moved || b.state != BoxEmpty
	case !sc.dialog():
		b.state = BoxUnsure
	}
}

func (b *inputBox) add(r rune) {
	b.text = append(b.text, r)
	if b.state == BoxEmpty {
		b.state = BoxTyped
	}
}

func (b *inputBox) empty() {
	b.state, b.text, b.moved, b.rough, b.pasted = BoxEmpty, nil, false, false, false
}
