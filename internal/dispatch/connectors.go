package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/runlayer"
)

// connectorLimit is for one action: the schedule waits for a sync, and so do the other schedules.
const connectorLimit = 20 * time.Second

func (d *Dispatcher) dispatchConnector(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, fmt.Errorf("%s: store is nil", actionID)
	}
	ctx, cancel := context.WithTimeout(ctx, connectorLimit)
	defer cancel()
	var res Result
	var err error
	switch actionID {
	case "runlayer.find":
		res, err = d.findRunlayer(ctx, args)
	case "runlayer.run":
		res, err = d.runRunlayer(ctx, args)
	case "connector.sync":
		res, err = d.syncConnectors(ctx, args)
	case "slack.send_reply":
		res, err = d.sendSlackReply(ctx, args)
	default:
		return Result{}, fmt.Errorf("unknown connector action %q", actionID)
	}
	res.ActionID = actionID
	if err != nil {
		err = errors.New(domain.HideSecrets(err.Error())) // others wrote a part of it
	}
	return res, err
}

// integrationFor is the integration with that ID, or the first one of Runlayer that is on.
func (d *Dispatcher) integrationFor(ctx context.Context, id string) (domain.Record, error) {
	if id != "" {
		return d.store.Get(ctx, domain.Ref{Kind: "integration", ID: id})
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "integration", SortBy: "id"})
	if err != nil {
		return domain.Record{}, err
	}
	var found domain.Record
	for _, rec := range recs {
		if !strings.EqualFold(rec.StringProp("provider"), "runlayer") {
			continue
		}
		if rec.BoolProp("enabled") {
			return rec, nil
		}
		if found.ID == "" {
			found = rec
		}
	}
	if found.ID == "" {
		return found, errors.New("there is no Runlayer integration: make a record of the noun integration with provider runlayer")
	}
	return found, nil
}

// proxyAddress is the endpoint of an integration. A Runlayer one without an endpoint, as older
// databases have it, means the proxy on this machine.
func proxyAddress(rec domain.Record) string {
	at := strings.TrimSpace(rec.StringProp("endpoint"))
	if at == "" && strings.EqualFold(rec.StringProp("provider"), "runlayer") {
		return domain.RunlayerEndpoint
	}
	return at
}

// openRunlayer begins a session with the proxy of an integration that is on.
func (d *Dispatcher) openRunlayer(ctx context.Context, integrationID string) (*runlayer.Client, error) {
	rec, err := d.integrationFor(ctx, integrationID)
	if err != nil {
		return nil, err
	}
	if !rec.BoolProp("enabled") {
		return nil, fmt.Errorf("the integration %s is off: set enabled on integration:%s", rec.Title(), rec.ID)
	}
	at := runlayer.Endpoint{URL: proxyAddress(rec), Header: strings.TrimSpace(rec.StringProp("authHeader"))}
	if at.URL == "" {
		return nil, fmt.Errorf("the integration %s has no endpoint: set endpoint on integration:%s, such as %s", rec.Title(), rec.ID, domain.RunlayerEndpoint)
	}
	if at.Header != "" {
		name := strings.TrimSpace(rec.StringProp("envVar"))
		key := strings.TrimSpace(os.Getenv(name))
		if key == "" {
			return nil, fmt.Errorf("the integration %s wants a key, and its environment variable is not set here", rec.Title())
		}
		if at.Value = key; strings.EqualFold(at.Header, "Authorization") && !strings.Contains(key, " ") {
			at.Value = "Bearer " + key
		}
	}
	c, err := runlayer.Open(ctx, at)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rec.Title(), err)
	}
	return c, nil
}

// endRunlayer ends a session also when the time for the action is up.
func endRunlayer(ctx context.Context, c *runlayer.Client) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	c.Close(ctx)
}

func (d *Dispatcher) mayRunTools(ctx context.Context) error {
	if d.byOwner(ctx) || d.store.SettingBool(ctx, domain.RunlayerRunSetting, false) {
		return nil
	}
	return fmt.Errorf("nothing was sent: others see what such a tool does, so only the owner can run it, in a window of Mabuchii. The owner can turn on %s to allow it", domain.RunlayerRunSetting)
}

func (d *Dispatcher) findRunlayer(ctx context.Context, args map[string]any) (Result, error) {
	c, err := d.openRunlayer(ctx, strArg(args, "integrationId"))
	if err != nil {
		return Result{}, err
	}
	defer endRunlayer(ctx, c)
	what := strArg(args, "what")
	found, err := c.Find(ctx, what, strArg(args, "query"))
	if err != nil {
		return Result{}, err
	}
	return Result{Message: fmt.Sprintf("Runlayer has %d %s for that", len(found), what), Data: found}, nil
}

func (d *Dispatcher) runRunlayer(ctx context.Context, args map[string]any) (Result, error) {
	if err := d.mayRunTools(ctx); err != nil {
		return Result{}, err
	}
	input, err := jsonObject(args["args"])
	if err != nil {
		return Result{}, fmt.Errorf("args: %w", err)
	}
	tool := strArg(args, "tool")
	answer, err := d.runTool(ctx, strArg(args, "integrationId"), tool, strArg(args, "query"), input)
	if err != nil {
		return Result{}, err
	}
	var data any = answer.Raw
	if answer.Raw == nil {
		data = answer.Text
	}
	return Result{Message: tool + " has answered", Data: data}, nil
}

// runTool runs one tool by its exact name, in a session of its own.
func (d *Dispatcher) runTool(ctx context.Context, integrationID, tool, query string, input map[string]any) (runlayer.Answer, error) {
	c, err := d.openRunlayer(ctx, integrationID)
	if err != nil {
		return runlayer.Answer{}, err
	}
	defer endRunlayer(ctx, c)
	if query == "" {
		query = strings.NewReplacer("_", " ", "-", " ").Replace(tool)
	}
	if _, err := c.Find(ctx, runlayer.Tools, query); err != nil { // it runs only what was searched for
		return runlayer.Answer{}, err
	}
	answer, err := c.Run(ctx, tool, input)
	if err == nil && answer.Failed {
		err = answer.Fault(tool)
	}
	return answer, err
}

// jsonObject reads an object that is given as itself or as text. Nothing is an empty one.
func jsonObject(v any) (map[string]any, error) {
	switch v := v.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return v, nil
	case string:
		out := map[string]any{}
		if strings.TrimSpace(v) == "" {
			return out, nil
		}
		if err := json.Unmarshal([]byte(v), &out); err != nil {
			return nil, errors.New("this is not a JSON object")
		}
		return out, nil
	}
	return nil, errors.New("this is not a JSON object")
}

// synced is what one connector brought.
type synced struct {
	Connector string `json:"connector"`
	Status    string `json:"status"`
	New       int    `json:"new"`
	Changed   int    `json:"changed"`
	Note      string `json:"note,omitempty"`
	Tool      string `json:"tool,omitempty"`
}

func (d *Dispatcher) syncConnectors(ctx context.Context, args map[string]any) (Result, error) {
	var conns []domain.Record
	if id := strArg(args, "id"); id != "" {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "connector", ID: id})
		if err != nil {
			return Result{}, err
		}
		conns = append(conns, rec)
	} else {
		all, err := d.store.List(ctx, domain.Query{Kind: "connector", SortBy: "id"})
		if err != nil {
			return Result{}, err
		}
		conns = slices.DeleteFunc(all, func(r domain.Record) bool { return !r.BoolProp("enabled") })
	}
	if len(conns) == 0 {
		return Result{Message: "No connector is on, so nothing was read"}, nil
	}
	var out []synced
	var failed []string
	fresh, changed := 0, 0
	for _, conn := range conns {
		got := d.syncConnector(ctx, conn)
		out = append(out, got)
		fresh, changed = fresh+got.New, changed+got.Changed
		if got.Status != domain.ConnectorOK {
			failed = append(failed, got.Connector+": "+got.Note)
		}
	}
	if len(failed) == len(conns) {
		return Result{}, errors.New(strings.Join(failed, "\n"))
	}
	return Result{Message: fmt.Sprintf("%d new, %d changed", fresh, changed), Data: out, Warnings: failed}, nil
}

// syncConnector reads through one connector and writes on it how that went.
func (d *Dispatcher) syncConnector(ctx context.Context, conn domain.Record) synced {
	out := synced{Connector: conn.Title(), Status: domain.ConnectorOK}
	err := d.readConnector(ctx, conn, &out)
	switch lack := (lacksError{}); {
	case errors.As(err, &lack):
		out.Status = domain.ConnectorWaits
	case err != nil:
		out.Status = domain.ConnectorError
	}
	if err != nil {
		out.Note = domain.HideSecrets(err.Error())
	}
	patch := map[string]any{"status": out.Status, "statusNote": out.Note}
	if out.Status == domain.ConnectorOK {
		patch["lastSyncAt"] = time.Now().UTC().Format(time.RFC3339)
		patch["lastTool"] = out.Tool
	}
	// The time for the action can be up by now, and that is worth writing down too.
	if _, err := d.store.Patch(store.Automatic(context.WithoutCancel(ctx)), conn.Ref(), patch); err != nil && out.Note == "" {
		out.Status, out.Note = domain.ConnectorError, err.Error()
	}
	return out
}

// lacksError says what the owner has to fill in on a connector.
type lacksError struct{ what string }

func (e lacksError) Error() string { return e.what }

func (d *Dispatcher) readConnector(ctx context.Context, conn domain.Record, out *synced) error {
	var fields runlayer.FieldMap
	if err := readJSONProp(conn, "fieldMap", &fields); err != nil {
		return err
	}
	kind := conn.StringProp("targetKind")
	if kind == "" {
		return lacksError{"say in targetKind what its answers become"}
	}
	channels, needs := runlayer.Channels(conn.StringProp("channels")), conn.BoolProp("needsChannels")
	if needs && len(channels) == 0 {
		return lacksError{"name the channels to watch in channels, or * for all"}
	}
	input, err := jsonObject(conn.Props["pollArgs"])
	if err != nil {
		return lacksError{"pollArgs: " + err.Error()}
	}
	start, err := jsonObject(conn.Props["newProps"])
	if err != nil {
		return lacksError{"newProps: " + err.Error()}
	}
	c, err := d.openRunlayer(ctx, conn.StringProp("integrationId"))
	if err != nil {
		return err
	}
	defer endRunlayer(ctx, c)
	found, err := c.Find(ctx, runlayer.Tools, conn.StringProp("searchQuery"))
	if err != nil {
		return err
	}
	if out.Tool = strings.TrimSpace(conn.StringProp("pollTool")); out.Tool == "" {
		if out.Tool = runlayer.PickReader(found, conn.StringProp("server")); out.Tool == "" {
			return lacksError{fmt.Sprintf("the search %q finds no tool that is sure to only read: put its exact name into pollTool", conn.StringProp("searchQuery"))}
		}
	}
	answer, err := c.Run(ctx, out.Tool, runlayer.Fill(input, func(name string) any {
		if name == "channels" {
			if len(channels) == 0 {
				return nil // a nil []string in an any is not nil, and would be sent as null
			}
			return channels
		}
		return conn.Props[name]
	}))
	if err != nil {
		return err
	}
	if answer.Failed {
		return answer.Fault(out.Tool)
	}
	schema := d.nounSchema(ctx, kind)
	for _, item := range fields.Read(answer) {
		if len(channels) > 0 && !runlayer.Watched(channels, runlayer.Text(item.Props["channel"])) {
			continue
		}
		if err := d.keepItem(ctx, conn, schema, item, start, out); err != nil {
			return err
		}
	}
	return nil
}

func (d *Dispatcher) nounSchema(ctx context.Context, kind string) domain.NounSchema {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return domain.NounSchema{Kind: kind}
	}
	return rec.NounSchema()
}

// keepItem makes the record of an item, or brings it up to date when the item changed over there.
// Anything else on the record is the owner's and stays, and an archived one stays as it is.
func (d *Dispatcher) keepItem(ctx context.Context, conn domain.Record, schema domain.NounSchema, item runlayer.Item, start map[string]any, out *synced) error {
	props := itemProps(schema, item)
	rev := runlayer.Digest(props)
	ref := domain.Ref{Kind: schema.Kind, ID: conn.ID + "-" + runlayer.Digest(item.ID)}
	ctx = store.Automatic(ctx)
	rec, err := d.store.Get(ctx, ref)
	switch {
	case errors.Is(err, store.ErrNotFound):
		for name, value := range start {
			if _, has := props[name]; !has {
				props[name] = value
			}
		}
		props["connectorId"], props["externalId"], props["sourceRev"] = conn.ID, item.ID, rev
		if _, err := d.store.Create(ctx, ref.Kind, ref.ID, props); err != nil {
			return err
		}
		out.New++
		return nil
	case err != nil:
		return err
	case rec.StringProp("sourceRev") == rev || rec.BoolProp("archived"):
		return nil
	}
	props["sourceRev"] = rev
	if _, err := d.store.Patch(ctx, ref, props); err != nil {
		return err
	}
	out.Changed++
	return nil
}

// itemProps gives each value the type that the noun asks for. What does not fit is left out, and
// so is a secret in a text.
func itemProps(schema domain.NounSchema, item runlayer.Item) map[string]any {
	props := map[string]any{}
	for name, value := range item.Props {
		spec, _ := schema.PropertySpec(name)
		text := domain.HideSecrets(runlayer.Text(value))
		switch {
		case text == "":
			continue
		case spec.Type == domain.PropDateTime:
			t, ok := runlayer.Time(value)
			if !ok {
				continue
			}
			text = t.Format(time.RFC3339)
		case spec.Type == domain.PropEnum && !slices.Contains(spec.Options, text):
			continue
		case name == schema.EffectiveLabelProp():
			text = domain.CompactTaskTitle(text)
		}
		props[name] = text
	}
	return props
}

func readJSONProp(rec domain.Record, name string, into any) error {
	value, err := jsonObject(rec.Props[name])
	if err == nil {
		var raw []byte
		if raw, err = json.Marshal(value); err == nil {
			err = json.Unmarshal(raw, into)
		}
	}
	if err != nil {
		return lacksError{name + " cannot be read: " + err.Error()}
	}
	return nil
}

// sendSlackReply sends a reply through the connector of a message, and only then marks it replied.
func (d *Dispatcher) sendSlackReply(ctx context.Context, args map[string]any) (Result, error) {
	if err := d.mayRunTools(ctx); err != nil {
		return Result{}, err
	}
	msg, err := d.store.Get(ctx, domain.Ref{Kind: "slack_message", ID: strArg(args, "id")})
	if err != nil {
		return Result{}, err
	}
	text := strArg(args, "text")
	if text == "" {
		return Result{}, errors.New("nothing was sent: the reply is empty")
	}
	if name := domain.SecretIn(text); name != "" {
		return Result{}, fmt.Errorf("nothing was sent: the reply has %s in it", name)
	}
	if msg.StringProp("connectorId") == "" {
		return Result{}, errors.New("nothing was sent: this message did not come in through a connector")
	}
	conn, err := d.store.Get(ctx, domain.Ref{Kind: "connector", ID: msg.StringProp("connectorId")})
	if err != nil {
		return Result{}, err
	}
	tool := strings.TrimSpace(conn.StringProp("replyTool"))
	if tool == "" {
		return Result{}, fmt.Errorf("nothing was sent: the connector %s has no reply tool. runlayer.find shows the names; put the right one into replyTool on connector:%s", conn.Title(), conn.ID)
	}
	form, err := jsonObject(conn.Props["replyArgs"])
	if err != nil {
		return Result{}, fmt.Errorf("nothing was sent: replyArgs: %w", err)
	}
	var missing []string
	input := runlayer.Fill(form, func(name string) any {
		if name == "text" {
			return text
		}
		value := msg.StringProp(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	})
	if len(missing) > 0 { // without its thread or channel it could land somewhere else
		return Result{}, fmt.Errorf("nothing was sent: the message has no %s", strings.Join(missing, " and no "))
	}
	if _, err := d.runTool(ctx, conn.StringProp("integrationId"), tool, "", input); err != nil {
		return Result{}, err
	}
	rec, err := d.patchWithRules(context.WithoutCancel(ctx), msg.Ref(), map[string]any{"status": "replied", "unread": false, "lastReply": text})
	if err != nil {
		return Result{}, fmt.Errorf("the reply was sent, but the message is not marked: %w", err)
	}
	return Result{Message: "Sent the reply to " + msg.StringProp("channel"), Done: rec}, nil
}
