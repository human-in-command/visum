// No shell ever sees the result.
package bridge

import (
	"errors"
	"os"
	"os/user"
	"strings"
)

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
		switch ch {
		case ' ', '\t', '\n', '\r':
			flush()
		case '\'':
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
				return nil, errors.New("no closing quotation")
			}
		case '"':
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
				return nil, errors.New("no closing quotation")
			}
		case '\\':
			if i+1 >= len(runes) {
				return nil, errors.New("no escaped character")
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
