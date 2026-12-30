package approval

import (
	"path/filepath"
	"strings"
)

// readOnlyPrograms only read, whatever their arguments, unless an argument
// in readOnlyExceptions says otherwise.
var readOnlyPrograms = map[string]bool{"cat": true, "head": true, "tail": true, "ls": true, "pwd": true, "echo": true, "printf": true, "wc": true,
	"grep": true, "egrep": true, "rg": true, "find": true, "fd": true, "tree": true, "stat": true, "file": true, "du": true, "df": true,
	"which": true, "type": true, "date": true, "sort": true, "uniq": true, "cut": true, "tr": true, "diff": true, "cmp": true, "jq": true,
	"sed": true, "basename": true, "dirname": true, "realpath": true, "true": true, "test": true, "[": true}

// readOnlyExceptions are arguments that make a read-only program write or
// run something else.
var readOnlyExceptions = map[string][]string{
	"find": {"-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls"},
	"fd":   {"-x", "--exec", "-X", "--exec-batch"},
	"rg":   {"--pre"},
	"sed":  {"-i", "--in-place"},
	"sort": {"-o", "--output"},
}

// readOnlySubcommands are the subcommands of these programs that only read.
var readOnlySubcommands = map[string][]string{
	"git": {"log", "show", "status", "diff", "rev-parse", "ls-files", "ls-tree", "grep", "blame", "describe", "shortlog", "cat-file", "reflog", "merge-base"},
	"go":  {"list", "version", "env", "doc"},
}

var (
	readOnlyGitValueFlags = map[string]bool{"-C": true, "--git-dir": true, "--work-tree": true}
	ghWriteReads          = map[string]bool{"checkout": true, "clone": true, "download": true}
)

// ReadOnlyCommand reports whether every part of a shell command only reads:
// programs that read, without redirecting output into a file. It errs
// toward no; a read automation is refused what it is not sure of.
func ReadOnlyCommand(command string) bool {
	if strings.TrimSpace(command) == "" || strings.ContainsAny(command, ">") || OutsideCommand(command) {
		return false
	}
	for _, segment := range splitShell(command) {
		words, ok := stripReadOnlyWrappers(strings.Fields(segment))
		if !ok {
			return false
		}
		if len(words) == 0 {
			continue
		}
		program := filepath.Base(strings.Trim(words[0], `"'`))
		args := words[1:]
		if readOnlyPrograms[program] {
			for _, a := range args {
				for _, bad := range readOnlyExceptions[program] {
					if a == bad || strings.HasPrefix(a, bad+"=") || (len(bad) == 2 && strings.HasPrefix(a, bad) && !strings.HasPrefix(a, "--")) {
						return false
					}
				}
			}
			continue
		}
		if program == "gh" {
			sub := subcommands(args, ghValueFlags)
			if len(sub) < 2 || indexOf(ghReads[sub[0]], sub[1]) < 0 || ghWriteReads[sub[1]] {
				return false
			}
			continue
		}
		reads, known := readOnlySubcommands[program]
		if !known {
			return false
		}
		if program == "git" {
			// -c overrides git config (e.g. core.fsmonitor / diff.external),
			// and --output writes diff/patch output to disk without '>'.
			for _, a := range args {
				if a == "-c" || strings.HasPrefix(a, "-c") && len(a) > 2 && !strings.HasPrefix(a, "--") ||
					a == "--output" || strings.HasPrefix(a, "--output=") {
					return false
				}
			}
		}
		sub := subcommands(args, readOnlyGitValueFlags)
		if len(sub) == 0 || indexOf(reads, sub[0]) < 0 {
			return false
		}
		if program == "go" && sub[0] == "env" {
			// go env -w / -u mutates the persistent Go environment file.
			for _, a := range args {
				if a == "-w" || a == "-u" || strings.HasPrefix(a, "-w=") || strings.HasPrefix(a, "-u=") {
					return false
				}
			}
		}
	}
	return true
}

// ReadOnlyOnlineCommand reports whether every part of a shell command only
// performs local reads or explicit read-only network queries (such as HTTP
// GET/HEAD without writing to disk, DNS lookups, or read-only gh queries).
// Note: deterministic shell classification is a review filter, not a hard
// security boundary.
func ReadOnlyOnlineCommand(command string) bool {
	if ReadOnlyCommand(command) {
		return true
	}
	if strings.TrimSpace(command) == "" || strings.ContainsAny(command, ">") || OutsideCommand(command) {
		return false
	}
	for _, segment := range splitShell(command) {
		words, ok := stripReadOnlyWrappers(strings.Fields(segment))
		if !ok {
			return false
		}
		if len(words) == 0 {
			continue
		}
		if ReadOnlyCommand(strings.Join(words, " ")) {
			continue
		}
		if !readOnlyOnlineSegment(words) {
			return false
		}
	}
	return true
}

var readOnlyOnlinePrograms = map[string]bool{
	"dig":      true,
	"nslookup": true,
	"host":     true,
	"whois":    true,
	"ping":     true,
}

func readOnlyOnlineSegment(words []string) bool {
	program := filepath.Base(strings.Trim(words[0], `"'`))
	args := words[1:]
	if readOnlyOnlinePrograms[program] {
		return true
	}
	switch program {
	case "curl":
		// Reject any request body, upload, write method, or file output.
		if hasAny(args, "-o", "--output", "-O", "--remote-name", "--remote-name-all", "-D", "--dump-header", "-c", "--cookie-jar", "-K", "--config",
			"-d", "--data", "--data-raw", "--data-binary", "--data-urlencode", "--json", "-F", "--form", "-T", "--upload-file") {
			return false
		}
		if writeMethod(args, "-X", "--request") {
			return false
		}
		return len(args) > 0
	case "wget":
		if hasAny(args, "--post-data", "--post-file", "--body-data", "--body-file", "--mirror", "-m", "-r", "--recursive") || writeMethod(args, "--method") {
			return false
		}
		// Only allow stdout or spider checks; default wget writes to disk.
		stdout := false
		for i, a := range args {
			if a == "--spider" || a == "-qO-" || a == "-O-" || a == "--output-document=-" {
				stdout = true
				continue
			}
			if (a == "-O" || a == "--output-document") && i+1 < len(args) && args[i+1] == "-" {
				stdout = true
				continue
			}
			if a == "-O" || strings.HasPrefix(a, "-O") || a == "--output-document" || strings.HasPrefix(a, "--output-document=") {
				return false
			}
		}
		return stdout
	case "http", "https", "xh", "httpie":
		if hasAny(args, "-d", "--download", "-o", "--output", "--session") {
			return false
		}
		for _, a := range args {
			if isWriteMethod(a) {
				return false
			}
		}
		return len(args) > 0
	}
	return false
}

// stripReadOnlyWrappers mirrors stripWrappers for ReadOnlyCommand, except it
// never strips sudo and explicitly rejects any command invoking sudo.
func stripReadOnlyWrappers(words []string) ([]string, bool) {
	for {
		for len(words) > 0 {
			base := filepath.Base(strings.Trim(words[0], `"'`))
			if base == "sudo" {
				return nil, false
			}
			if wrappers[words[0]] || isAssignment(words[0]) || (strings.HasPrefix(words[0], "-") && len(words) > 1) {
				words = words[1:]
				continue
			}
			break
		}
		if len(words) == 0 || filepath.Base(strings.Trim(words[0], `"'`)) != "rtk" {
			return words, true
		}
		words = words[1:]
		for len(words) > 1 && strings.HasPrefix(words[0], "-") {
			words = words[1:]
		}
		if len(words) == 0 {
			return words, true
		}
		switch words[0] {
		case "proxy", "err", "test", "summary":
			words = words[1:]
		case "read", "smart", "json", "log":
			words = append([]string{"cat"}, words[1:]...)
		}
	}
}
