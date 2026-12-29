package processenv

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"miya/internal/prefs"
)

type WSLTarget struct{ Distribution, Binary, MountRoot string }

// WSLBinary is an opaque launch target, not a host filesystem path. Keeping
// the distribution in the target pins already running sessions to their host.
func WSLBinary(distribution, binary string) string {
	b, _ := json.Marshal(WSLTarget{Distribution: distribution, Binary: binary})
	return "wsl:" + base64.RawURLEncoding.EncodeToString(b)
}
func WSL(path string) (WSLTarget, bool) {
	var t WSLTarget
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(path, "wsl:"))
	ok := strings.HasPrefix(path, "wsl:") && err == nil && json.Unmarshal(b, &t) == nil && t.Binary != ""
	return t, ok
}
func IsWSL(path string) bool { _, ok := WSL(path); return ok }
func DisplayBinary(path string) string {
	if t, ok := WSL(path); ok {
		d := t.Distribution
		if d == "" {
			d = "default"
		}
		return "WSL (" + d + "): " + t.Binary
	}
	return path
}
func AgentWSL() string {
	if runtime.GOOS == "windows" {
		return prefs.Load("agentWSL")
	}
	return ""
}
func AgentBinary(name string) (string, error) {
	if d := AgentWSL(); d != "" {
		if d == "*" {
			d = ""
		}
		return WSLBinary(d, name), nil
	}
	return LookPath(name)
}

// LinuxPath maps paths passed to an agent through WSL. UNC paths retain their
// Linux root; drive paths use WSL's conventional /mnt mounts. Shell execution
// below uses wslpath instead, so custom automount roots work for CLI arguments.
func LinuxPath(distribution, p string) string { return linuxPath(distribution, "/mnt", p) }
func linuxPath(distribution, root, p string) string {
	if root == "" {
		root = "/mnt"
	}
	s := strings.ReplaceAll(p, `\`, "/")
	for _, root := range []string{"//wsl.localhost/", "//wsl$/"} {
		if strings.HasPrefix(strings.ToLower(s), root) {
			rest := s[len(root):]
			d, path, ok := strings.Cut(rest, "/")
			if ok && (distribution == "" || strings.EqualFold(d, distribution)) {
				return "/" + path
			}
			return p
		}
	}
	if len(s) >= 3 && s[1] == ':' && s[2] == '/' {
		return strings.TrimRight(root, "/") + "/" + strings.ToLower(s[:1]) + s[2:]
	}
	return p
}

const wslBootstrap = `
# Capture forwarded Win32->WSL env vars before profile scripts can override them.
__miya_keys=()
__miya_vals=()
if [ -n "${MIYA_WSL_ENV_KEYS:-}" ]; then
 IFS=: read -ra __miya_raw_keys <<< "$MIYA_WSL_ENV_KEYS"
 for __miya_k in "${__miya_raw_keys[@]}"; do
  if [[ "$__miya_k" =~ ^[a-zA-Z_][a-zA-Z0-9_]*$ ]] && [ "${!__miya_k+x}" = x ]; then
   __miya_keys+=("$__miya_k")
   __miya_vals+=("${!__miya_k}")
  fi
 done
fi
unset MIYA_WSL_ENV_KEYS
# Load the target account's tools without mixing profile banners into JSON RPC.
[ ! -f /etc/profile ] || . /etc/profile >/dev/null 2>&1
for profile in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
 if [ -f "$profile" ]; then . "$profile" >/dev/null 2>&1; break; fi
done
if ! command -v node >/dev/null 2>&1 && [ -s "${NVM_DIR:-$HOME/.nvm}/nvm.sh" ]; then . "${NVM_DIR:-$HOME/.nvm}/nvm.sh" >/dev/null 2>&1; fi
# WSL imports Windows' PATH. Exclude drive-mounted entries so a missing Linux
# agent/npm never silently launches its Windows counterpart.
winroot=$(wslpath -a 'C:\' 2>/dev/null) || winroot=""
if [ -n "$winroot" ]; then
 winroot=${winroot%/}; winroot=${winroot%/*}; cleanpath=""
 IFS=: read -ra pathdirs <<< "$PATH"
 for dir in "${pathdirs[@]}"; do
  case "$dir" in "$winroot"/[a-zA-Z]/*|"$winroot"/[a-zA-Z]) continue;; esac
  cleanpath="${cleanpath:+$cleanpath:}$dir"
 done
 PATH=$cleanpath
fi
export PATH="$HOME/.local/share/miya/agents/npm/bin:$HOME/.local/bin:$HOME/.pi/agent/bin:$HOME/.npm-global/bin:$HOME/.bun/bin:$PATH"
for __miya_i in "${!__miya_keys[@]}"; do
 __miya_k=${__miya_keys[$__miya_i]}
 __miya_v=${__miya_vals[$__miya_i]}
 case "$__miya_v" in
  [a-zA-Z]:\\*|[a-zA-Z]:/*|\\\\wsl.localhost\\*|\\\\wsl\$\\*) __miya_v=$(wslpath -a -- "$__miya_v") || exit $? ;;
 esac
 export "$__miya_k=$__miya_v"
done
unset __miya_keys __miya_vals __miya_raw_keys __miya_k __miya_v __miya_i
shift
while [ "$#" -gt 0 ] && [[ "$1" =~ ^[a-zA-Z_][a-zA-Z0-9_]*= ]]; do
 key=${1%%=*}; value=${1#*=}
 case "$value" in
  [a-zA-Z]:\\*|[a-zA-Z]:/*|\\\\wsl.localhost\\*|\\\\wsl\$\\*) value=$(wslpath -a -- "$value") || exit $? ;;
 esac
 export "$key=$value"
 shift
done
if [ "$#" -gt 0 ] && [ "$1" = "--" ]; then
 shift
fi
args=()
for arg in "$@"; do
 case "$arg" in
  [a-zA-Z]:\\*|[a-zA-Z]:/*|\\\\wsl.localhost\\*|\\\\wsl\$\\*) arg=$(wslpath -a -- "$arg") || exit $? ;;
 esac
 args+=("$arg")
done
exec -- "${args[@]}"
`

func validWSLEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func buildWSLCommand(wsl string, t WSLTarget, dir string, cmdArgs, baseEnv, cmdEnv []string, lookupHost func(string) string) ([]string, []string) {
	args := []string{wsl}
	if t.Distribution != "" {
		args = append(args, "--distribution", t.Distribution)
	}
	if dir != "" {
		args = append(args, "--cd", dir)
	}
	args = append(args, "--exec", "bash", "--noprofile", "--norc", "-c", wslBootstrap, "miya-wsl", "env", "--", t.Binary)
	if len(cmdArgs) > 1 {
		args = append(args, cmdArgs[1:]...)
	}

	// Inherit Linux's HOME/PATH and account files. Forward explicit changes and
	// portable API/proxy settings via cmd.Env + WSLENV rather than argv so
	// secrets are never exposed on wsl.exe's command line.
	var forwardedKeys []string
	forwardedVals := make(map[string]string)
	for _, entry := range cmdEnv {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || !validWSLEnvKey(key) {
			continue
		}
		upper := strings.ToUpper(key)
		if upper == "PATH" || upper == "HOME" || upper == "USERPROFILE" || upper == "WSLENV" || strings.HasPrefix(upper, "MIYA_") {
			continue
		}
		portable := upper == "CODEX_HOME" || upper == "CLAUDE_CONFIG_DIR" || upper == "PI_CODING_AGENT_DIR" || upper == "ANTHROPIC_AUTH_TOKEN" || upper == "ANTHROPIC_MODEL" || strings.HasPrefix(upper, "DISABLE_") || strings.Contains(upper, "API_KEY") || strings.HasSuffix(upper, "_BASE_URL") || strings.HasSuffix(upper, "_PROXY") || upper == "NO_PROXY"
		if portable || lookupHost(key) != val {
			if _, exists := forwardedVals[key]; !exists {
				forwardedKeys = append(forwardedKeys, key)
			}
			forwardedVals[key] = val
		}
	}

	env := make([]string, 0, len(baseEnv)+len(forwardedKeys)+2)
	existingWSLENV := ""
	setEnv := func(key, val string) {
		for i, entry := range env {
			if k, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, key) {
				env[i] = key + "=" + val
				return
			}
		}
		env = append(env, key+"="+val)
	}
	for _, entry := range baseEnv {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, "WSLENV") {
			existingWSLENV = v
			continue
		}
		env = append(env, entry)
	}
	if len(forwardedKeys) > 0 {
		var wslParts []string
		seenWSL := make(map[string]bool)
		if existingWSLENV != "" {
			for _, part := range strings.Split(existingWSLENV, ":") {
				if part == "" {
					continue
				}
				wslParts = append(wslParts, part)
				name, _, _ := strings.Cut(part, "/")
				seenWSL[strings.ToUpper(name)] = true
			}
		}
		for _, key := range forwardedKeys {
			setEnv(key, forwardedVals[key])
			if !seenWSL[strings.ToUpper(key)] {
				seenWSL[strings.ToUpper(key)] = true
				wslParts = append(wslParts, key+"/u")
			}
		}
		setEnv("MIYA_WSL_ENV_KEYS", strings.Join(forwardedKeys, ":"))
		if !seenWSL["MIYA_WSL_ENV_KEYS"] {
			wslParts = append(wslParts, "MIYA_WSL_ENV_KEYS/u")
		}
		setEnv("WSLENV", strings.Join(wslParts, ":"))
	} else if existingWSLENV != "" {
		setEnv("WSLENV", existingWSLENV)
	}
	return args, env
}

func prepareWSL(cmd *exec.Cmd) {
	t, ok := WSL(cmd.Path)
	if !ok {
		return
	}
	if runtime.GOOS != "windows" {
		cmd.Err = errors.New("WSL execution is available only on Windows")
		return
	}
	wsl, err := LookPath("wsl.exe")
	if err != nil {
		cmd.Err = errors.New("WSL is not installed; install a Linux distribution first")
		return
	}
	args, env := buildWSLCommand(wsl, t, cmd.Dir, cmd.Args, os.Environ(), cmd.Env, os.Getenv)
	cmd.Path, cmd.Args, cmd.Dir, cmd.Env, cmd.Err = wsl, args, "", env, nil
}

func ManagedBinDir() string {
	root := filepath.Join(filepath.Dir(prefs.SettingsPath()), "agents", "npm")
	if runtime.GOOS != "windows" {
		return filepath.Join(root, "bin")
	}
	return root
}
