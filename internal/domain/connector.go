package domain

const (
	// RunlayerEndpoint is where the Runlayer proxy answers on this machine, unless its record says
	// something else.
	RunlayerEndpoint = "http://localhost:15245/mcp/4"
	// RunlayerRunSetting lets agents and the command line run tools of Runlayer.
	RunlayerRunSetting = "runlayer.others_run_tools"
)

// What became of the last sync of a connector.
const (
	ConnectorOK    = "ok"
	ConnectorWaits = "waits" // it lacks something that the owner has to fill in
	ConnectorError = "error"
)
