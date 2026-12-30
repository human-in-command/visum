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
		case '\'', '"':
			started = true
			end, err := readQuoted(runes, i, &current)
			if err != nil {
				return nil, err
			}
			i = end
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

func readQuoted(runes []rune, open int, current *strings.Builder) (int, error) {
	quote := runes[open]
	for i := open + 1; i < len(runes); i++ {
		if runes[i] == quote {
			return i, nil
		}
		if quote == '"' && runes[i] == '\\' && i+1 < len(runes) {
			switch next := runes[i+1]; next {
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
	return 0, errors.New("no closing quotation")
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
