package stream

import "strconv"

const (
	opIdle = iota
	opWaiting
	opAsking // cancelled while waiting: what the server did is not known yet
)

// operation is one write, the retry of a stage. It has an id, so a second
// press while it is on its way starts nothing, and a cancel is not called a
// rollback before the server has said what happened.
type operation struct {
	id, state int
	steps     int
	reached   bool // the request got to the server
	outcome   string
	bad       bool
}

const (
	stepsToServer = 3
	stepsToDone   = 9
	stepsToAnswer = 3
)

// name is how the write is called in messages.
func (o *operation) name() string { return "retry " + strconv.Itoa(o.id) }

func (o *operation) busy() bool { return o.state != opIdle }

// start begins a new retry, or reports the one that is already on its way.
func (o *operation) start() (started bool) {
	if o.busy() {
		return false
	}
	o.id++
	o.state, o.steps, o.reached, o.outcome = opWaiting, 0, false, ""
	return true
}

// canCancel reports whether there is still a wait to stop.
func (o *operation) canCancel() bool { return o.state == opWaiting }

// cancel stops the waiting. It cannot undo what the server already has.
func (o *operation) cancel() bool {
	if !o.canCancel() {
		return false
	}
	o.state, o.steps = opAsking, 0
	return true
}

// step lets time pass and returns a line for the log when something ended.
func (o *operation) step() (line string, level int) {
	if !o.busy() {
		return "", 0
	}
	o.steps++
	name := o.name()
	switch {
	case o.state == opWaiting && o.steps == stepsToServer:
		o.reached = true
	case o.state == opWaiting && o.steps >= stepsToDone:
		o.state, o.outcome, o.bad = opIdle, name+" ended: ci watch passed", false
		return o.outcome, levelInfo
	case o.state == opAsking && o.steps >= stepsToAnswer && o.reached:
		o.state, o.outcome, o.bad = opIdle, name+": cancelled too late, the server ran it; ci watch passed", true
		return o.outcome, levelWarn
	case o.state == opAsking && o.steps >= stepsToAnswer:
		o.state, o.outcome, o.bad = opIdle, name+": cancelled in time, the server never got it", false
		return o.outcome, levelInfo
	}
	return "", 0
}

// status is what the operation line says now, and whether it needs the reader.
func (o *operation) status(spinner string) (string, bool) {
	name := o.name()
	switch {
	case o.state == opWaiting && !o.reached:
		return spinner + " " + name + ": sending to the server", false
	case o.state == opWaiting:
		return spinner + " " + name + ": the server runs ci watch again", false
	case o.state == opAsking:
		return spinner + " " + name + ": stopped waiting, asking the server what it did", true
	case o.outcome != "":
		return o.outcome, o.bad
	}
	return "no write is on its way", false
}
