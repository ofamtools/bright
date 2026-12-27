package transcript

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	// Tail is how much of the end of a conversation is read when Bright first sees it. It
	// holds hours of work; a file can have hundreds of megabytes.
	Tail = 8 << 20

	readStep = 256 << 10
	maxLine  = 16 << 20 // a longer line holds a picture or the output of a tool
)

// Reader follows one conversation. Every Read takes only what was added since the last one.
type Reader struct {
	tool, path string
	from       int64 // the end of what was read
	rest       []byte
	skipping   bool // in a line that began before the part we read, or that is too long
	begun      bool
	changed    time.Time
	talk       *conversation
	work       *workLog // set when only the steps are read, not the texts
}

// Open names a conversation; nothing is read yet.
func Open(tool, path string) (*Reader, error) {
	f, ok := formats[Tool(tool)]
	if !ok || f.read == nil {
		return nil, errors.New("Bright cannot read the conversations of " + tool)
	}
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" {
		return nil, errors.New("not a conversation: " + path)
	}
	if Tool(tool) == "antigravity" {
		// Antigravity shortens long texts in transcript.jsonl and keeps them whole beside it.
		full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl")
		if _, err := os.Stat(full); err == nil {
			path = full
		}
	}
	return &Reader{tool: Tool(tool), path: path, talk: &conversation{}}, nil
}

func (r *Reader) Tool() string          { return r.tool }
func (r *Reader) Path() string          { return r.path }
func (r *Reader) Session() string       { return SessionOf(r.tool, r.path) }
func (r *Reader) Exchanges() []Exchange { return r.talk.exchanges() }

// Began is the place of a run among all runs of the conversation, from 1; 0 is an unknown one.
func (r *Reader) Began(run string) int { return r.talk.began(run) }

// Waiting are the messages that the person sent and the agent has not begun with. One that is
// stopped left the line without that.
func (r *Reader) Waiting() []Exchange { return r.talk.waiting() }

// Read takes in what is new. The first time that is at most the last tail bytes; 0 means all.
func (r *Reader) Read(tail int64) error {
	f, err := os.Open(r.path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("not a file: " + r.path)
	}
	if st.Size() < r.from { // written anew
		*r = Reader{tool: r.tool, path: r.path, talk: r.talk.anew(), work: r.work.anew()}
	}
	r.changed = st.ModTime()
	if !r.begun {
		r.begun = true
		if tail > 0 && st.Size() > tail {
			r.from, r.skipping = st.Size()-tail, true
		}
	}
	part := io.NewSectionReader(f, r.from, st.Size()-r.from)
	buf := make([]byte, readStep)
	for {
		n, err := part.Read(buf)
		r.from += int64(n)
		r.take(buf[:n])
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (r *Reader) line(text []byte) {
	if r.work != nil {
		formats[r.tool].steps(r.work, text)
		return
	}
	formats[r.tool].read(r.talk, text)
}

// take splits what was read into lines and keeps an unfinished one for later.
func (r *Reader) take(part []byte) {
	for len(part) > 0 {
		line, after, ended := bytes.Cut(part, []byte("\n"))
		part = after
		if !r.skipping {
			r.rest = append(r.rest, line...)
		}
		if !ended {
			if len(r.rest) > maxLine {
				r.rest, r.skipping = nil, true
			}
			return
		}
		if !r.skipping {
			r.line(r.rest)
		}
		r.rest, r.skipping = r.rest[:0], false
	}
	if cap(r.rest) > readStep && len(r.rest) == 0 {
		r.rest = nil
	}
}

// AtRest takes what was read as all there is, because the agent stopped: also a last line
// without a line break, and a last text that is not marked as final.
func (r *Reader) AtRest() {
	if len(r.rest) > 0 {
		formats[r.tool].read(r.talk, r.rest)
		r.rest = nil
	}
	r.talk.rest()
}

// Stopped tells, before the first Read, when the agent stopped working. A message after that
// does not belong to the work before it.
func (r *Reader) Stopped(at []time.Time) { r.talk.stoppedAt(at) }

// Changed is when the file was written to the last time, as of the last Read.
func (r *Reader) Changed() time.Time { return r.changed }

// LastWrite is when a tool wrote to a conversation the last time. It reads nothing of it, and is zero
// when there is no such file.
func LastWrite(tool, path string) time.Time {
	r, err := Open(tool, path)
	if err != nil {
		return time.Time{}
	}
	return r.lastWrite()
}

func (r *Reader) lastWrite() time.Time {
	info, err := os.Stat(r.path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// finishedText is the newest answer.
func (r *Reader) finishedText() string {
	r.AtRest()
	all := r.talk.exchanges()
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1].Answer()
}

// LastAnswer reads the answer to the last prompt of a conversation, as far as it goes.
func LastAnswer(tool, path string) string {
	r, err := Open(tool, path)
	if err != nil || r.Read(Tail) != nil {
		return ""
	}
	return r.finishedText()
}
