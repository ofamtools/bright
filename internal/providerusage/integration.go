package providerusage

import (
	"cmp"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// CheckIntegration validates one integration record against local environment and config.
// It NEVER reads, stores, or returns secret values — only env var presence booleans.
func CheckIntegration(spec IntegrationSpec, opts ProviderUsageCollectOptions) IntegrationCheckResult {
	opts = normalizeCollectOptions(opts)
	checkedAt := opts.Now.Format(time.RFC3339)
	res := IntegrationCheckResult{
		ID:        spec.ID,
		Title:     cmp.Or(spec.Title, spec.ID),
		Provider:  cmp.Or(spec.Provider, "custom"),
		Enabled:   spec.Enabled,
		AuthKind:  cmp.Or(spec.AuthKind, "env"),
		EnvVar:    spec.EnvVar,
		CheckedAt: checkedAt,
	}

	if !spec.Enabled {
		res.Status = IntegrationStatusDisabled
		res.Message = "Disabled (opt-in; set enabled=true to activate)"
		return res
	}

	// Guard against accidentally pasting a raw secret into envVar instead of a variable name.
	if spec.EnvVar != "" && !isValidEnvVarName(spec.EnvVar) {
		res.EnvVar = "<invalid-env-var-name>"
		res.Status = IntegrationStatusError
		res.Message = "envVar must be an environment variable name (e.g. SLACK_BOT_TOKEN), never a raw secret"
		return res
	}

	// Validate endpoint syntax if provided.
	if spec.Endpoint != "" {
		if validEndpoint(spec.Endpoint, spec.AuthKind == "mcp") {
			res.EndpointValid = true
		} else {
			res.Status = IntegrationStatusError
			res.Message = "Invalid endpoint URL (expected http:// or https:// with host)"
			return res
		}
	}

	// Check env var presence without ever retaining or printing its value.
	if spec.EnvVar != "" {
		if val, ok := opts.EnvLookup(spec.EnvVar); ok && strings.TrimSpace(val) != "" {
			res.EnvPresent = true
		}
	}

	switch res.AuthKind {
	case "env", "token":
		if spec.EnvVar == "" {
			res.Status = IntegrationStatusError
			res.Message = fmt.Sprintf("authKind=%s requires envVar name", res.AuthKind)
			return res
		}
		if res.Provider == "webhook" && !res.EndpointValid {
			res.Status = IntegrationStatusError
			res.Message = "webhook integration requires a valid http(s) endpoint"
			return res
		}
		if res.EnvPresent {
			res.Status = IntegrationStatusConfigured
			res.Message = fmt.Sprintf("Ready (%s is set)", spec.EnvVar)
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = fmt.Sprintf("Missing env var %s", spec.EnvVar)
		}
		return res

	case "mcp":
		res.MCPReady = res.EndpointValid || spec.ChannelOrScope != "" || res.EnvPresent
		if res.MCPReady {
			res.Status = IntegrationStatusConfigured
			res.Message = "MCP integration configured"
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = "Set endpoint, channelOrScope (MCP server name), or envVar to connect"
		}
		return res

	case "oauth":
		if res.EnvPresent || res.EndpointValid || spec.ChannelOrScope != "" {
			res.Status = IntegrationStatusConfigured
			res.Message = "OAuth integration configured"
		} else {
			res.Status = IntegrationStatusDisconnected
			res.Message = "OAuth not yet connected (configure envVar, endpoint, or channelOrScope)"
		}
		return res

	default:
		res.Status = IntegrationStatusError
		res.Message = fmt.Sprintf("Unsupported authKind %q", res.AuthKind)
		return res
	}
}

func isValidEnvVarName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i, r := range name {
		if i == 0 && !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')) {
			return false
		}
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func validEndpoint(raw string, allowMCP bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "http" || scheme == "https" {
		return strings.TrimSpace(u.Host) != ""
	}
	if allowMCP && (scheme == "mcp" || scheme == "stdio") {
		return strings.TrimSpace(u.Host) != "" || strings.TrimSpace(u.Path) != ""
	}
	return false
}
