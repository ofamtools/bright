package daemon

import (
	"encoding/json"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/workers"
)

// startCourier runs in the daemon, because it holds the panes when no app is open.
func (s *Server) startCourier() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.courier = s.dispatcher.StartCourier(s.mux)
	if !workers.NoExec() {
		s.agentTasks = workers.NewAgentTaskExtractor(s.store)
		s.agentTasks.Start()
	}
}

func (s *Server) stopCourier() {
	s.mu.Lock()
	courier, agentTasks := s.courier, s.agentTasks
	s.courier, s.agentTasks = nil, nil
	s.mu.Unlock()
	if agentTasks != nil {
		agentTasks.Stop()
	}
	if courier != nil {
		courier.Stop()
	}
}

func (s *Server) messageRPC(req rpcReq) (sent bool, err error) {
	var p struct {
		ID     string `json:"id"`
		Text   string `json:"text"`
		Submit bool   `json:"submit"`
		Force  bool   `json:"force"`
	}
	if err = json.Unmarshal(req.Params, &p); err != nil {
		return false, err
	}
	if req.Method == "mux.attend" {
		return true, s.mux.Attend(p.ID)
	}
	if req.Method == "mux.clear_and_deliver" {
		return s.mux.ClearAndDeliver(p.ID, p.Text, p.Submit)
	}
	return s.mux.Deliver(p.ID, p.Text, p.Submit, p.Force)
}

// ClearAndDeliver atomically clears any unsent text in paneID's input box and delivers text.
func (c *Client) ClearAndDeliver(paneID, text string, submit bool) (bool, error) {
	var out struct {
		Sent bool `json:"sent"`
	}
	err := c.call("mux.clear_and_deliver", map[string]any{"id": paneID, "text": text, "submit": submit}, &out)
	if err != nil && strings.Contains(err.Error(), "unknown daemon method") {
		return c.Deliver(paneID, text, submit, true)
	}
	return out.Sent, err
}

// Deliver types a text into a pane, or returns false if its input box may hold unsent text.
func (c *Client) Deliver(paneID, text string, submit, force bool) (bool, error) {
	var out struct {
		Sent bool `json:"sent"`
	}
	err := c.call("mux.deliver", map[string]any{"id": paneID, "text": text, "submit": submit, "force": force}, &out)
	if err != nil && strings.Contains(err.Error(), "unknown daemon method") {
		err = fmt.Errorf("the running daemon is older than this Mabuchii and cannot protect unsent text; run: mabu daemon upgrade")
	}
	return out.Sent, err
}

// Attend tells the daemon that the user is in a pane.
func (c *Client) Attend(paneID string) error {
	return c.callBg("mux.attend", map[string]any{"id": paneID}, nil)
}
