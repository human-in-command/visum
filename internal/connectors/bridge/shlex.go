// Splitting [bridge] cmd into an argv the POSIX way (the shlex.split half of `assistant/pont.py`):
// whitespace separates words, single quotes are literal, double quotes resolve a backslash only
// before $, `, ", \ or a newline, and a backslash outside quotes escapes the next character. No
// shell ever sees the result.
package bridge

import (
	"errors"
	"os"
	"os/user"
	"strings"
)

// SplitCommand splits one configured command line into words.
func SplitCommand(text string) ([]string, error) {
	var words []string
	var current strings.Builder
	started := false
	runes := []rune(text)
	flush := func() {
		if started {
			words = append(words, current.String())
			current.Reset()
			started = false
		}
	}
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			flush()
		case ch == '\'':
			started = true
			closed := false
			for i++; i < len(runes); i++ {
				if runes[i] == '\'' {
					closed = true
					break
				}
				current.WriteRune(runes[i])
			}
			if !closed {
				return nil, errors.New("No closing quotation")
			}
		case ch == '"':
			started = true
			closed := false
			for i++; i < len(runes); i++ {
				if runes[i] == '"' {
					closed = true
					break
				}
				if runes[i] == '\\' && i+1 < len(runes) {
					next := runes[i+1]
					switch next {
					case '$', '`', '"', '\\':
						current.WriteRune(next)
						i++
						continue
					case '\n':
						i++
						continue
					}
				}
				current.WriteRune(runes[i])
			}
			if !closed {
				return nil, errors.New("No closing quotation")
			}
		case ch == '\\':
			if i+1 >= len(runes) {
				return nil, errors.New("No escaped character")
			}
			started = true
			i++
			current.WriteRune(runes[i])
		default:
			started = true
			current.WriteRune(ch)
		}
	}
	flush()
	return words, nil
}

// expandUser is os.path.expanduser for the executable word.
func expandUser(path string) string {
	if path == "" || path[0] != '~' {
		return path
	}
	rest := path[1:]
	name, tail := rest, ""
	if cut := strings.IndexByte(rest, '/'); cut >= 0 {
		name, tail = rest[:cut], rest[cut:]
	}
	if name == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return home + tail
		}
		return path
	}
	if account, err := user.Lookup(name); err == nil {
		return account.HomeDir + tail
	}
	return path
}
