package domain

import (
	"path/filepath"
	"strings"
)

// CodeFileKind is the first-class noun for source code and build files, separate from
// prose documents and artifacts.
const CodeFileKind = "code_file"

// CodeFileCaptureSetting controls whether source code and build files mentioned in panes or
// hooks are captured into the store. Default false (rely on Git instead).
const CodeFileCaptureSetting = "signals.capture_code_files"

// CodeFileSeparateNounSetting classifies captured source code files under the code_file
// noun instead of document. Off: capture code files as documents.
const CodeFileSeparateNounSetting = "signals.separate_code_files"

// CodeFileInArtifactsSetting includes code_file records (and any legacy code-file documents)
// in Artifact/Document lists (Tasks Hub, Feed, By pane, project context). Default false.
const CodeFileInArtifactsSetting = "ui.code_files_in_artifacts"

var codeFileExts = map[string]string{
	"go":      "go",
	"ts":      "typescript",
	"tsx":     "typescript",
	"js":      "javascript",
	"jsx":     "javascript",
	"mjs":     "javascript",
	"cjs":     "javascript",
	"py":      "python",
	"rb":      "ruby",
	"rs":      "rust",
	"java":    "java",
	"kt":      "kotlin",
	"kts":     "kotlin",
	"swift":   "swift",
	"c":       "c",
	"h":       "c",
	"cc":      "cpp",
	"cpp":     "cpp",
	"cxx":     "cpp",
	"hpp":     "cpp",
	"cs":      "csharp",
	"php":     "php",
	"lua":     "lua",
	"zig":     "zig",
	"ex":      "elixir",
	"exs":     "elixir",
	"erl":     "erlang",
	"scala":   "scala",
	"clj":     "clojure",
	"dart":    "dart",
	"vue":     "vue",
	"svelte":  "svelte",
	"sql":     "sql",
	"graphql": "graphql",
	"gql":     "graphql",
	"proto":   "protobuf",
	"sh":      "shell",
	"bash":    "shell",
	"zsh":     "shell",
	"fish":    "shell",
	"ps1":     "powershell",
	"css":     "css",
	"scss":    "scss",
	"sass":    "sass",
	"less":    "less",
	"tf":      "terraform",
	"tfvars":  "terraform",
	"hcl":     "hcl",
	"nix":     "nix",
	"mk":      "makefile",
	"gradle":  "gradle",
	"s":       "asm",
	"asm":     "asm",
	"mod":     "gomod",
	"sum":     "gosum",
}

var codeFilenames = map[string]string{
	"Makefile":      "makefile",
	"GNUmakefile":   "makefile",
	"Dockerfile":    "dockerfile",
	"Containerfile": "dockerfile",
	"Justfile":      "justfile",
	"Procfile":      "procfile",
	"Gemfile":       "ruby",
	"Rakefile":      "ruby",
	"Brewfile":      "ruby",
	"Vagrantfile":   "ruby",
	"Jenkinsfile":   "groovy",
	"Tiltfile":      "starlark",
	"Earthfile":     "dockerfile",
}

var codeFormatNames = map[string]string{
	"makefile":   "makefile",
	"dockerfile": "dockerfile",
	"justfile":   "justfile",
	"procfile":   "procfile",
	"ruby":       "ruby",
	"groovy":     "groovy",
	"starlark":   "starlark",
	"typescript": "typescript",
	"javascript": "javascript",
	"python":     "python",
	"rust":       "rust",
	"shell":      "shell",
	"golang":     "go",
	"terraform":  "terraform",
}

// IsCodeFilePath reports whether path names a source code or build script file rather than
// a prose document, media asset, or structured report/manifest.
func IsCodeFilePath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	base := filepath.Base(p)
	if _, ok := codeFilenames[base]; ok {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(base), "."))
	_, ok := codeFileExts[ext]
	return ok
}

// IsCodeFormat reports whether a normalized format string corresponds to a code file.
func IsCodeFormat(format string) bool {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		return false
	}
	if _, ok := codeFileExts[f]; ok {
		return true
	}
	_, ok := codeFormatNames[f]
	return ok
}

// CodeLanguage returns a readable language label for a code file path or format.
func CodeLanguage(path, format string) string {
	p := strings.TrimSpace(path)
	if p != "" {
		base := filepath.Base(p)
		if lang, ok := codeFilenames[base]; ok {
			return lang
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(base), "."))
		if lang, ok := codeFileExts[ext]; ok {
			return lang
		}
	}
	f := strings.ToLower(strings.TrimSpace(format))
	if lang, ok := codeFileExts[f]; ok {
		return lang
	}
	if lang, ok := codeFormatNames[f]; ok {
		return lang
	}
	return f
}

// ShouldFileAsCodeFile reports whether a document record represents a captured source code
// file (not an authored document with a prose body) that belongs under code_file.
func ShouldFileAsCodeFile(rec Record) bool {
	if rec.Kind != "document" {
		return false
	}
	if strings.TrimSpace(rec.StringProp("body")) != "" {
		return false
	}
	if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
		return IsCodeFilePath(p)
	}
	if IsCodeFormat(rec.StringProp("format")) {
		return true
	}
	return IsCodeFilePath(rec.StringProp("title"))
}

// IsCodeFileRecord reports whether rec is a code_file record or an unmigrated code-file document.
func IsCodeFileRecord(rec Record) bool {
	return rec.Kind == CodeFileKind || ShouldFileAsCodeFile(rec)
}
