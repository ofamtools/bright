package daemon

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

// redialFor is how long a start waits for the next daemon. An upgrade answers within 5 seconds.
const (
	redialFor   = 10 * time.Second
	redialEvery = 50 * time.Millisecond
)

// Start starts a pipeline in the daemon and answers when the run has ended, or with NoWait when it
// has its record. It has a connection of its own, so that meanwhile everything else is answered.
// When a restart of the daemon comes between, it asks the next one: with the ID of the run that
// starts nothing a second time. The end of ctx ends the wait, not the run.
func (c *Client) Start(ctx context.Context, req pipeline.RunRequest) (domain.Record, error) {
	req.RunID = cmp.Or(req.RunID, domain.NewID("run"))
	req.StartedByRunID = cmp.Or(req.StartedByRunID, strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID")))
	params, err := json.Marshal(req)
	if err != nil {
		return domain.Record{}, err
	}
	call := rpcReq{ID: c.nextID.Add(1), Method: "pipeline.start", Params: params}
	for giveUp := time.Now().Add(redialFor); ; {
		asked := time.Now()
		var resp rpcResp
		conn, err := c.redial(ctx, giveUp)
		if err != nil {
			return domain.Record{}, err
		}
		resp, err = askOnce(ctx, conn, call)
		switch {
		case ctx.Err() != nil:
			return domain.Record{}, ctx.Err()
		case err == nil && resp.Error == "":
			var run domain.Record
			return run, json.Unmarshal(resp.Data, &run)
		case err == nil && resp.Error != pipeline.ErrStopped.Error():
			return domain.Record{}, errors.New(resp.Error)
		}
		// This daemon ends. When it had been at the run for some time, the next one gets its time too.
		if time.Since(asked) > redialFor {
			giveUp = time.Now().Add(redialFor)
		}
		if time.Now().After(giveUp) {
			return domain.Record{}, cmp.Or(err, pipeline.ErrStopped)
		}
		time.Sleep(redialEvery)
	}
}

// askOnce asks one question and closes the connection.
func askOnce(ctx context.Context, conn net.Conn, call rpcReq) (resp rpcResp, err error) {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	if err := json.NewEncoder(conn).Encode(call); err != nil {
		return resp, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return resp, err
	}
	return resp, json.Unmarshal(line, &resp)
}

func (c *Client) redial(ctx context.Context, giveUp time.Time) (net.Conn, error) {
	for {
		if c.closed.Load() {
			return nil, errors.New("daemon client detached")
		}
		conn, err := net.DialTimeout("unix", c.sockPath, 500*time.Millisecond)
		if err == nil || time.Now().After(giveUp) {
			return conn, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(redialEvery):
		}
	}
}
