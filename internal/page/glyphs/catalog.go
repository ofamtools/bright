package glyphs

// Glyph describes one curated visual symbol in the known glyph table.
type Glyph struct {
	Symbol   string
	Name     string
	Category string
	Keywords string
}

// Categories is the ordered tab list for browsing glyphs.
var Categories = []string{"All", "Shapes", "Status", "Navigation", "Code & Dev", "Objects"}

// Known is Mabuchii's curated table of icons and symbols (all built-in noun/page icons
// plus clean geometric, status, navigation, dev, and object symbols).
var Known = []Glyph{
	// Shapes (Mabuchii core noun icons & geometric markers)
	{Symbol: "◈", Name: "diamond-dot", Category: "Shapes", Keywords: "project noun topic core"},
	{Symbol: "◆", Name: "diamond", Category: "Shapes", Keywords: "task record gem"},
	{Symbol: "◇", Name: "diamond-open", Category: "Shapes", Keywords: "show milestone hollow"},
	{Symbol: "❖", Name: "four-diamonds", Category: "Shapes", Keywords: "lane cluster group"},
	{Symbol: "●", Name: "circle-solid", Category: "Shapes", Keywords: "dot active status bullet"},
	{Symbol: "○", Name: "circle-open", Category: "Shapes", Keywords: "todo empty ring"},
	{Symbol: "◉", Name: "fisheye", Category: "Shapes", Keywords: "focus target pomodoro noise"},
	{Symbol: "◎", Name: "bullseye", Category: "Shapes", Keywords: "scope goal ring"},
	{Symbol: "◐", Name: "half-circle", Category: "Shapes", Keywords: "theme contrast mode"},
	{Symbol: "◔", Name: "quarter-circle", Category: "Shapes", Keywords: "progress timer pie"},
	{Symbol: "▪", Name: "square-small", Category: "Shapes", Keywords: "queue item spot"},
	{Symbol: "▫", Name: "square-open", Category: "Shapes", Keywords: "slot empty box"},
	{Symbol: "■", Name: "square-solid", Category: "Shapes", Keywords: "block stop solid"},
	{Symbol: "□", Name: "square-box", Category: "Shapes", Keywords: "frame outline"},
	{Symbol: "⬢", Name: "hexagon-solid", Category: "Shapes", Keywords: "release package build"},
	{Symbol: "⬡", Name: "hexagon-open", Category: "Shapes", Keywords: "release-part node"},
	{Symbol: "▲", Name: "triangle-up", Category: "Shapes", Keywords: "high alert peak"},
	{Symbol: "▼", Name: "triangle-down", Category: "Shapes", Keywords: "dropdown expand"},
	{Symbol: "▸", Name: "triangle-right", Category: "Shapes", Keywords: "pane play next"},
	{Symbol: "▶", Name: "play", Category: "Shapes", Keywords: "replay run start"},

	// Status & Marks
	{Symbol: "★", Name: "star-solid", Category: "Status", Keywords: "starred favorite important"},
	{Symbol: "☆", Name: "star-open", Category: "Status", Keywords: "unstarred outline"},
	{Symbol: "✦", Name: "sparkle", Category: "Status", Keywords: "prompt change highlight ai"},
	{Symbol: "✧", Name: "sparkle-open", Category: "Status", Keywords: "idea gleam"},
	{Symbol: "✓", Name: "check", Category: "Status", Keywords: "done pass ok success"},
	{Symbol: "✕", Name: "cross", Category: "Status", Keywords: "fail close error cancel"},
	{Symbol: "☑", Name: "ballot-check", Category: "Status", Keywords: "checklist complete"},
	{Symbol: "☐", Name: "ballot-open", Category: "Status", Keywords: "checklist item todo"},
	{Symbol: "⚡", Name: "bolt", Category: "Status", Keywords: "signal trigger fast event"},
	{Symbol: "⏱", Name: "timer", Category: "Status", Keywords: "schedule clock duration"},
	{Symbol: "?", Name: "question", Category: "Status", Keywords: "decision ask help"},
	{Symbol: "!", Name: "bang", Category: "Status", Keywords: "warning urgent alert"},
	{Symbol: "⊘", Name: "slashed-circle", Category: "Status", Keywords: "ignore blocked muted"},
	{Symbol: "⊕", Name: "circled-plus", Category: "Status", Keywords: "add create new"},

	// Navigation & Layout
	{Symbol: "→", Name: "arrow-right", Category: "Navigation", Keywords: "step flow next"},
	{Symbol: "←", Name: "arrow-left", Category: "Navigation", Keywords: "back prev"},
	{Symbol: "↑", Name: "arrow-up", Category: "Navigation", Keywords: "up push top"},
	{Symbol: "↓", Name: "arrow-down", Category: "Navigation", Keywords: "down pull bottom"},
	{Symbol: "↗", Name: "arrow-ne", Category: "Navigation", Keywords: "link external open"},
	{Symbol: "⇄", Name: "arrows-lr", Category: "Navigation", Keywords: "sync bridge swap"},
	{Symbol: "⇆", Name: "arrows-rl", Category: "Navigation", Keywords: "connector exchange"},
	{Symbol: "⟳", Name: "cycle", Category: "Navigation", Keywords: "loop refresh run pipeline"},
	{Symbol: "⊞", Name: "grid-plus", Category: "Navigation", Keywords: "directory folder workspace"},
	{Symbol: "▦", Name: "grid-fill", Category: "Navigation", Keywords: "table view data"},
	{Symbol: "▤", Name: "card-lines", Category: "Navigation", Keywords: "page document file form"},
	{Symbol: "◫", Name: "split-pane", Category: "Navigation", Keywords: "bypane layout window"},
	{Symbol: "∥", Name: "parallel", Category: "Navigation", Keywords: "lanes concurrent threads"},
	{Symbol: "≡", Name: "menu-lines", Category: "Navigation", Keywords: "activity list log"},
	{Symbol: "≣", Name: "strict-lines", Category: "Navigation", Keywords: "queue stack"},

	// Code & Dev
	{Symbol: "⎇", Name: "branch", Category: "Code & Dev", Keywords: "git worktree repo helm"},
	{Symbol: "⑂", Name: "fork", Category: "Code & Dev", Keywords: "pr pull-request git"},
	{Symbol: "λ", Name: "lambda", Category: "Code & Dev", Keywords: "function verb harness"},
	{Symbol: "⌘", Name: "command", Category: "Code & Dev", Keywords: "keybinding action shortcut"},
	{Symbol: "⌥", Name: "option", Category: "Code & Dev", Keywords: "mode alt key"},
	{Symbol: "⚙", Name: "gear", Category: "Code & Dev", Keywords: "setting config system"},
	{Symbol: "$", Name: "dollar", Category: "Code & Dev", Keywords: "shell command cli"},
	{Symbol: "#", Name: "hash", Category: "Code & Dev", Keywords: "tag channel slack"},
	{Symbol: "⌗", Name: "code-grid", Category: "Code & Dev", Keywords: "code-file matrix source"},
	{Symbol: "⌕", Name: "search", Category: "Code & Dev", Keywords: "query filter picker find"},
	{Symbol: "⚿", Name: "key-lock", Category: "Code & Dev", Keywords: "trusted folder security"},

	// Objects & Media
	{Symbol: "✉", Name: "envelope", Category: "Objects", Keywords: "message mail inbox"},
	{Symbol: "❞", Name: "quote", Category: "Objects", Keywords: "comment note review"},
	{Symbol: "♪", Name: "music-note", Category: "Objects", Keywords: "audio sound voice"},
	{Symbol: "📎", Name: "paperclip", Category: "Objects", Keywords: "attachment context file"},
	{Symbol: "📌", Name: "pushpin", Category: "Objects", Keywords: "pin bookmark sticky"},
	{Symbol: "📋", Name: "clipboard", Category: "Objects", Keywords: "clipboard copy paste"},
	{Symbol: "🖼", Name: "frame", Category: "Objects", Keywords: "image picture media"},
	{Symbol: "🚀", Name: "rocket", Category: "Objects", Keywords: "launch ship deploy"},
	{Symbol: "🔥", Name: "fire", Category: "Objects", Keywords: "hot urgent flame"},
	{Symbol: "💡", Name: "bulb", Category: "Objects", Keywords: "idea tip insight"},
}
