package rpcpipe

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type reqWire struct {
	ID     uint64          `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type respWire struct {
	ID    uint64          `json:"id,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Pipe manages one serialized Unix-socket JSON-line RPC connection with per-call deadlines
// and cooldown-guarded reconnect so a stalled or dead daemon never freezes callers repeatedly.
type Pipe struct {
	mu      sync.Mutex
	conn    net.Conn
	rdr     *bufio.Reader
	enc     *json.Encoder
	peerCon net.Conn
	peerVer string
	failAt  time.Time
}

// Attach installs an already-dialed connection on the pipe.
func (p *Pipe) Attach(conn net.Conn) {
	p.mu.Lock()
	p.attachLocked(conn)
	p.mu.Unlock()
}

func (p *Pipe) attachLocked(conn net.Conn) {
	p.conn = conn
	p.rdr = bufio.NewReaderSize(conn, 64*1024)
	p.enc = json.NewEncoder(conn)
	p.failAt = time.Time{}
}

// Close tears down the underlying connection, if any.
func (p *Pipe) Close() {
	p.mu.Lock()
	p.closeLocked()
	p.mu.Unlock()
}

func (p *Pipe) closeLocked() {
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
}

// Greet verifies the connection responds to daemon.ping within timeout.
func (p *Pipe) Greet(sockPath string, timeout time.Duration, errNoAnswer error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.greetLocked(sockPath, timeout, errNoAnswer)
}

func (p *Pipe) greetLocked(sockPath string, timeout time.Duration, errNoAnswer error) error {
	_ = p.conn.SetDeadline(time.Now().Add(timeout))
	err := p.enc.Encode(reqWire{Method: "daemon.ping"})
	if err == nil {
		_, err = p.rdr.ReadBytes('\n')
	}
	if err == nil {
		return p.conn.SetDeadline(time.Time{})
	}
	p.closeLocked()
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("%w within %s (%s)", errNoAnswer, timeout, sockPath)
	}
	return err
}

func (p *Pipe) reconnectLocked(sockPath string, closed *atomic.Bool, firstAnswer time.Duration, errNoAnswer error) error {
	p.closeLocked()
	retryWindow, dialTimeout, greetTimeout := 1500*time.Millisecond, 500*time.Millisecond, min(firstAnswer, time.Second)
	if !p.failAt.IsZero() && time.Since(p.failAt) < 500*time.Millisecond {
		retryWindow, dialTimeout, greetTimeout = 0, 150*time.Millisecond, min(firstAnswer, 300*time.Millisecond)
	}
	deadline := time.Now().Add(retryWindow)
	backoff := 25 * time.Millisecond
	var lastErr error
	for first := true; first || time.Now().Before(deadline); first = false {
		if closed.Load() {
			return errors.New("daemon client detached")
		}
		conn, err := net.DialTimeout("unix", sockPath, dialTimeout)
		if err == nil {
			p.attachLocked(conn)
			err = p.greetLocked(sockPath, greetTimeout, errNoAnswer)
		}
		if err == nil {
			return nil
		}
		if errors.Is(err, errNoAnswer) {
			p.failAt = time.Now()
			return err
		}
		lastErr = err
		if retryWindow <= 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(backoff)
		if backoff < 100*time.Millisecond {
			backoff += 25 * time.Millisecond
		}
	}
	p.failAt = time.Now()
	if lastErr != nil {
		return lastErr
	}
	return errors.New("daemon connection closed")
}

// Call executes one RPC on the pipe with per-call timeout and transparent reconnect on EOF.
func (p *Pipe) Call(
	sockPath string,
	closed *atomic.Bool,
	firstAnswer time.Duration,
	errNoAnswer error,
	id uint64,
	method string,
	rawParams json.RawMessage,
	timeout time.Duration,
	out any,
	onRefuse func(text string, askPeerVersion func() string) error,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	canRetry := method != "daemon.stop" && method != "daemon.upgrade"
	for attempt := 0; attempt < 2; attempt++ {
		if p.conn == nil {
			if !canRetry || attempt > 0 {
				return errors.New("daemon connection closed")
			}
			if err := p.reconnectLocked(sockPath, closed, firstAnswer, errNoAnswer); err != nil {
				return err
			}
		}
		if timeout > 0 {
			_ = p.conn.SetDeadline(time.Now().Add(timeout))
		}
		err := p.enc.Encode(reqWire{ID: id, Method: method, Params: rawParams})
		var line []byte
		if err == nil {
			line, err = p.rdr.ReadBytes('\n')
		}
		if err != nil {
			p.closeLocked()
			if canRetry && attempt == 0 && !closed.Load() && !errors.Is(err, os.ErrDeadlineExceeded) {
				if p.reconnectLocked(sockPath, closed, firstAnswer, errNoAnswer) == nil {
					continue
				}
			}
			return err
		}
		if timeout > 0 {
			_ = p.conn.SetDeadline(time.Time{})
		}
		var resp respWire
		if err := json.Unmarshal(line, &resp); err != nil {
			return err
		}
		if resp.Error != "" {
			return onRefuse(resp.Error, p.peerVersionLocked)
		}
		if out != nil && len(resp.Data) > 0 {
			return json.Unmarshal(resp.Data, out)
		}
		return nil
	}
	return errors.New("daemon call failed")
}

func (p *Pipe) peerVersionLocked() string {
	if p.peerCon == p.conn {
		return p.peerVer
	}
	p.peerCon = p.conn
	p.peerVer = ""
	if p.conn == nil {
		return ""
	}
	_ = p.conn.SetDeadline(time.Now().Add(2 * time.Second))
	err := p.enc.Encode(reqWire{Method: "daemon.status"})
	var line []byte
	if err == nil {
		line, err = p.rdr.ReadBytes('\n')
	}
	if err != nil {
		// A late answer would be read as the answer to the next call.
		p.closeLocked()
		return ""
	}
	_ = p.conn.SetDeadline(time.Time{})
	var resp respWire
	var st struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(line, &resp) == nil && json.Unmarshal(resp.Data, &st) == nil {
		p.peerVer = st.Version
	}
	return p.peerVer
}
