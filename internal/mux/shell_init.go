package mux

import (
	"os"
	"path/filepath"
	"strings"
)

// prepareInteractiveShellInit configures a native shell startup hook so an interactive
// shell executes cmdText deterministically once its rc/profile files finish loading,
// without fragile PTY sleep/prompt-scraping heuristics that can lose input during ZLE
// or termios initialization (slow .zshrc, p10k instant prompt, starship, direnv, etc.).
//
// Returns native=true when the shell itself will execute cmdText (zsh, bash, fish),
// or native=false when the caller should fall back to PTY keystroke submission (sh, etc.).
func prepareInteractiveShellInit(bin string, args []string, baseEnv []string, cmdText string) (newArgs []string, env []string, cleanupDir string, native bool) {
	normalized := strings.ReplaceAll(strings.TrimSpace(cmdText), "\r\n", "\n")
	if normalized == "" {
		return args, baseEnv, "", false
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(bin)))
	switch base {
	case "zsh":
		dir, err := buildZshInitDir()
		if err != nil {
			return args, baseEnv, "", false
		}
		origZdot, hasOrigZdot := lookupEnv(baseEnv, "ZDOTDIR")
		merged := stripEnvKeys(baseEnv, "ZDOTDIR", "BRIGHT_ORIG_ZDOTDIR", "BRIGHT_INIT_CMD")
		if hasOrigZdot {
			merged = append(merged, "BRIGHT_ORIG_ZDOTDIR="+origZdot)
		}
		merged = append(merged,
			"ZDOTDIR="+dir,
			"BRIGHT_INIT_CMD="+normalized,
		)
		return args, merged, dir, true

	case "bash":
		login := false
		filtered := make([]string, 0, len(args)+3)
		hasInteractive := false
		for _, a := range args {
			switch a {
			case "-l", "--login":
				login = true
			case "-i", "--interactive":
				hasInteractive = true
				filtered = append(filtered, a)
			default:
				filtered = append(filtered, a)
			}
		}
		dir, rcPath, err := buildBashInitDir(login)
		if err != nil {
			return args, baseEnv, "", false
		}
		if !hasInteractive {
			filtered = append(filtered, "-i")
		}
		// GNU bash (including macOS bash 3.2) requires long options like --rcfile BEFORE short options like -i.
		outArgs := append([]string{"--rcfile", rcPath}, filtered...)
		merged := stripEnvKeys(baseEnv, "BRIGHT_INIT_CMD", "BRIGHT_INIT_DIR")
		merged = append(merged,
			"BRIGHT_INIT_CMD="+normalized,
			"BRIGHT_INIT_DIR="+dir,
		)
		return outArgs, merged, dir, true

	case "fish":
		outArgs := append(append([]string(nil), args...), "-C", normalized)
		return outArgs, baseEnv, "", true

	default:
		return args, baseEnv, "", false
	}
}

func buildZshInitDir() (string, error) {
	dir, err := os.MkdirTemp("", "bright-zdot-*")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}

	const zshenvSrc = `__bright_zdot="$ZDOTDIR"
if [[ -n "${BRIGHT_ORIG_ZDOTDIR+x}" ]]; then
  export ZDOTDIR="$BRIGHT_ORIG_ZDOTDIR"
else
  unset ZDOTDIR
fi
[[ -r "${ZDOTDIR:-$HOME}/.zshenv" ]] && source "${ZDOTDIR:-$HOME}/.zshenv"
__bright_user_zdot_set="${ZDOTDIR+1}"
__bright_user_zdot="${ZDOTDIR:-}"
export ZDOTDIR="$__bright_zdot"
`

	const zprofileSrc = `if [[ -n "${__bright_user_zdot_set:-}" ]]; then
  export ZDOTDIR="$__bright_user_zdot"
else
  unset ZDOTDIR
fi
[[ -r "${ZDOTDIR:-$HOME}/.zprofile" ]] && source "${ZDOTDIR:-$HOME}/.zprofile"
__bright_user_zdot_set="${ZDOTDIR+1}"
__bright_user_zdot="${ZDOTDIR:-}"
export ZDOTDIR="$__bright_zdot"
`

	const zshrcSrc = `if [[ -n "${__bright_user_zdot_set:-}" ]]; then
  export ZDOTDIR="$__bright_user_zdot"
else
  unset ZDOTDIR
fi
[[ -r "${ZDOTDIR:-$HOME}/.zshrc" ]] && source "${ZDOTDIR:-$HOME}/.zshrc"
__bright_user_zdot_set="${ZDOTDIR+1}"
__bright_user_zdot="${ZDOTDIR:-}"
__bright_run_init_cmd() {
  typeset -ga precmd_functions
  precmd_functions=(${precmd_functions:#__bright_run_init_cmd})
  unfunction __bright_run_init_cmd 2>/dev/null
  if [[ -n "${__bright_user_zdot_set:-}" ]]; then
    export ZDOTDIR="$__bright_user_zdot"
  else
    unset ZDOTDIR
  fi
  local __cmd="${BRIGHT_INIT_CMD:-}"
  unset BRIGHT_INIT_CMD BRIGHT_ORIG_ZDOTDIR __bright_user_zdot_set __bright_user_zdot
  if [[ -n "${__bright_zdot:-}" && "$__bright_zdot" == */bright-zdot-* ]]; then
    rm -rf -- "$__bright_zdot" 2>/dev/null
  fi
  unset __bright_zdot
  if [[ -n "$__cmd" ]]; then
    print -s -- "$__cmd"
    print -r -- "$ $__cmd"
    eval "$__cmd"
  fi
}
typeset -ga precmd_functions
precmd_functions=(__bright_run_init_cmd $precmd_functions)
[[ -o login ]] && export ZDOTDIR="$__bright_zdot"
`

	const zloginSrc = `if [[ -n "${__bright_user_zdot_set:-}" ]]; then
  export ZDOTDIR="$__bright_user_zdot"
else
  unset ZDOTDIR
fi
[[ -r "${ZDOTDIR:-$HOME}/.zlogin" ]] && source "${ZDOTDIR:-$HOME}/.zlogin"
__bright_user_zdot_set="${ZDOTDIR+1}"
__bright_user_zdot="${ZDOTDIR:-}"
`

	files := map[string]string{
		".zshenv":   zshenvSrc,
		".zprofile": zprofileSrc,
		".zshrc":    zshrcSrc,
		".zlogin":   zloginSrc,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

func buildBashInitDir(login bool) (string, string, error) {
	dir, err := os.MkdirTemp("", "bright-bash-*")
	if err != nil {
		return "", "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	var b strings.Builder
	if login {
		b.WriteString(`[ -r /etc/profile ] && source /etc/profile
if [ -r "$HOME/.bash_profile" ]; then
  source "$HOME/.bash_profile"
elif [ -r "$HOME/.bash_login" ]; then
  source "$HOME/.bash_login"
elif [ -r "$HOME/.profile" ]; then
  source "$HOME/.profile"
fi
`)
	} else {
		b.WriteString(`[ -r /etc/bash.bashrc ] && source /etc/bash.bashrc
[ -r "$HOME/.bashrc" ] && source "$HOME/.bashrc"
`)
	}
	b.WriteString(`__bright_run_init_cmd() {
  if [[ "${PROMPT_COMMAND:-}" == "__bright_run_init_cmd;"* ]]; then
    PROMPT_COMMAND="${PROMPT_COMMAND#__bright_run_init_cmd;}"
  elif [[ "${PROMPT_COMMAND:-}" == "__bright_run_init_cmd" ]]; then
    unset PROMPT_COMMAND
  fi
  unset -f __bright_run_init_cmd
  local __cmd="${BRIGHT_INIT_CMD:-}"
  local __dir="${BRIGHT_INIT_DIR:-}"
  unset BRIGHT_INIT_CMD BRIGHT_INIT_DIR
  if [[ -n "$__dir" && "$__dir" == */bright-bash-* ]]; then
    rm -rf -- "$__dir" 2>/dev/null
  fi
  if [[ -n "$__cmd" ]]; then
    history -s -- "$__cmd"
    printf '$ %s\n' "$__cmd"
    eval "$__cmd"
  fi
}
if [[ -n "${PROMPT_COMMAND:-}" ]]; then
  PROMPT_COMMAND="__bright_run_init_cmd;${PROMPT_COMMAND}"
else
  PROMPT_COMMAND="__bright_run_init_cmd"
fi
`)
	rcPath := filepath.Join(dir, "rcfile")
	if err := os.WriteFile(rcPath, []byte(b.String()), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	return dir, rcPath, nil
}

func lookupEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	val := ""
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			val = kv[len(prefix):]
			found = true
		}
	}
	return val, found
}

func stripEnvKeys(env []string, keys ...string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		drop := false
		for _, k := range keys {
			if strings.HasPrefix(kv, k+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return out
}
