// Package rules decides which shell commands are heavy enough to queue.
package rules

import (
	"regexp"
	"strings"
)

// Segment is one simple command inside a compound command line.
type Segment struct {
	Text  string
	Start int
	Op    string // the operator that follows it: && || ; | & or a newline
	End   int    // index just past Op
}

var heredoc = regexp.MustCompile(`^<<-?\s*['"]?([A-Za-z_]\w*)['"]?`)

// Split breaks a command line into segments. It understands quotes, $( ) and
// bash heredocs. It is a heuristic, not a full shell parser.
func Split(cmd, shell string) []Segment {
	var out []Segment
	esc := byte('\\')
	if shell == "powershell" {
		esc = '`'
	}
	start, sub := 0, 0
	var quote byte
	add := func(end int, op string, next int) {
		text := strings.TrimSpace(cmd[start:end])
		if text != "" {
			out = append(out, Segment{Text: text, Start: start, Op: op, End: next})
		}
		start = next
	}
	pending := ""
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			if c == esc && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		rest := cmd[i:]
		switch {
		case c == esc:
			i++
		case c == '\'' || c == '"':
			quote = c
		case strings.HasPrefix(rest, "$("):
			sub++
			i++
		case sub > 0:
			if c == '(' {
				sub++
			} else if c == ')' {
				sub--
			}
		case c == '#' && (i == 0 || strings.ContainsRune(" \t\n;", rune(cmd[i-1]))):
			// A comment runs to the end of the line.
			nl := strings.IndexByte(rest, '\n')
			if nl < 0 {
				nl = len(rest)
			}
			end := i
			i += nl
			if i >= len(cmd) {
				add(end, "", len(cmd))
				return out
			}
			add(end, "\n", i+1)
		case strings.HasPrefix(rest, "<<<"):
			i += 2
		case shell != "powershell" && strings.HasPrefix(rest, "<<"):
			if m := heredoc.FindStringSubmatch(rest); m != nil {
				pending = m[1]
				i += len(m[0]) - 1
			}
		case strings.HasPrefix(rest, "&&") || strings.HasPrefix(rest, "||"):
			add(i, rest[:2], i+2)
			i++
		case c == '&':
			if (i > 0 && cmd[i-1] == '>') || strings.HasPrefix(rest, "&>") {
				continue
			}
			if strings.TrimSpace(cmd[start:i]) == "" { // PowerShell call operator
				start = i + 1
				continue
			}
			add(i, "&", i+1)
		case c == '|':
			next := i + 1
			if strings.HasPrefix(rest, "|&") {
				next++
			}
			add(i, "|", next)
			i = next - 1
		case c == ';':
			add(i, ";", i+1)
		case c == '\n':
			next := i + 1
			if pending != "" {
				next = skipHeredoc(cmd, next, pending)
				pending = ""
			}
			add(i, "\n", next)
			i = next - 1
		}
	}
	add(len(cmd), "", len(cmd))
	return out
}

func skipHeredoc(cmd string, from int, word string) int {
	for from < len(cmd) {
		nl := strings.IndexByte(cmd[from:], '\n')
		line, next := cmd[from:], len(cmd)
		if nl >= 0 {
			line, next = cmd[from:from+nl], from+nl+1
		}
		from = next
		if strings.TrimSpace(line) == word {
			break
		}
	}
	return from
}

var (
	assign   = regexp.MustCompile(`^[A-Za-z_]\w*=(?:"[^"]*"|'[^']*'|[^\s"']*)\s+`)
	wrapper  = regexp.MustCompile(`(?i)^(?:time|nohup|command|builtin|call|winpty|sudo|nice(?:\s+-n\s*\S+)?|stdbuf(?:\s+-\S+)+|timeout(?:\s+-\S+)*\s+[\d.]+[smhd]?|npx(?:\s+(?:--yes|-y|--no-install))*|bunx|pnpm\s+(?:exec|dlx)|yarn\s+(?:exec|dlx)|uv\s+run|poetry\s+run|python3?\s+-m|py\s+-m)\s+`)
	nested   = regexp.MustCompile(`(?is)^(?:\S*[\\/])?(?:(bash|sh|zsh)(?:\.exe)?\s+-\w*c|(powershell|pwsh)(?:\.exe)?\s+(?:-\w+\s+(?:bypass\s+)?)*?-c(?:ommand)?|(cmd)(?:\.exe)?\s+/{1,2}[cC])\s+(.+)$`)
	firstTok = regexp.MustCompile(`^(?:"([^"]+)"|'([^']+)'|(\S+))`)
	extTok   = regexp.MustCompile(`(?i)\.(exe|bat|cmd|ps1)$`)
	nodeFlag = regexp.MustCompile(`\s(?:(?:--prefix|-C|--dir|--cwd|--filter|-F|-w|--workspace)(?:=|\s+)\S+|-r|--recursive|--silent|-s|--if-present|-ws|--workspaces|workspace\s+\S+)(?:\s|$)`)
	nodePM   = regexp.MustCompile(`^(npm|pnpm|yarn|bun)\b`)
)

// Normalize strips variables, wrappers, paths and file extensions, so
// `FOO=1 ./gradlew.bat build` becomes `gradlew build`.
func Normalize(seg string) string {
	s := strings.TrimSpace(strings.TrimLeft(seg, "({! \t"))
	for {
		t := assign.ReplaceAllString(s, "")
		t = wrapper.ReplaceAllString(t, "")
		if t == s {
			break
		}
		s = t
	}
	m := firstTok.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	name := m[1] + m[2] + m[3]
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.ToLower(extTok.ReplaceAllString(name, ""))
	s = strings.TrimRight(name+s[len(m[0]):], ") \t")
	if nodePM.MatchString(s) {
		for {
			t := strings.TrimSpace(nodeFlag.ReplaceAllString(s, " "))
			if t == s {
				break
			}
			s = t
		}
	}
	return s
}

// inner returns the script inside `bash -c "..."` and similar.
func inner(seg string) (script, shell string, ok bool) {
	m := nested.FindStringSubmatch(strings.TrimSpace(seg))
	if m == nil {
		return "", "", false
	}
	s := strings.TrimSpace(m[4])
	if len(s) > 1 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	}
	shell = "bash"
	if m[2] != "" {
		shell = "powershell"
	}
	return s, shell, true
}
