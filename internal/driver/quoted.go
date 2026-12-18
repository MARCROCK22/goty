package driver

import (
	"errors"
	"fmt"
	"strings"
)

// splitQuoted and joinQuoted follow cmd/internal/quoted, which the go command
// reads GOFLAGS and the -toolexec flag with.

// splitQuoted splits s into fields separated by spaces, allowing single or
// double quotes around a field. There is no escaping.
func splitQuoted(s string) ([]string, error) {
	var fields []string
	for {
		s = strings.TrimLeft(s, " \t\n\r")
		if s == "" {
			return fields, nil
		}
		if s[0] == '"' || s[0] == '\'' {
			field, rest, ok := strings.Cut(s[1:], s[:1])
			if !ok {
				return nil, fmt.Errorf("unterminated %c string", s[0])
			}
			fields = append(fields, field)
			s = rest
			continue
		}
		end := strings.IndexAny(s, " \t\n\r")
		if end < 0 {
			end = len(s)
		}
		fields = append(fields, s[:end])
		s = s[end:]
	}
}

// joinQuoted joins fields into a string that splitQuoted splits again.
func joinQuoted(fields []string) (string, error) {
	quoted := make([]string, len(fields))
	for i, f := range fields {
		switch {
		case f != "" && !strings.ContainsAny(f, " \t\n\r'\""):
			quoted[i] = f
		case !strings.Contains(f, "'"):
			quoted[i] = "'" + f + "'"
		case !strings.Contains(f, `"`):
			quoted[i] = `"` + f + `"`
		default:
			return "", errors.New(f + " contains both single and double quotes and cannot be quoted")
		}
	}
	return strings.Join(quoted, " "), nil
}
