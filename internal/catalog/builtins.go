package catalog

// BuiltinActions declares the complete data-driven action catalog.
// Every action is loaded from embedded validated JSON under builtin_actions/*.json
// and automatically appears in:
//  1. Keybindings (Vim major + Emacs minor modes)
//  2. Command Palette (':' / ';')
//  3. Contextual Help ('?') & Inspector Top Actions
//  4. CLI subcommands ('bright <noun> <verb>')
//  5. MCP Server Tools ('bright mcp serve')
func BuiltinActions() []ActionSpec {
	return groupedActions()
}
