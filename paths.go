package superjson

import (
	"errors"
	"strings"
)

func escapeKey(key string) string {
	if !strings.ContainsAny(key, `\.`) {
		return key
	}
	key = strings.ReplaceAll(key, `\`, `\\`)
	return strings.ReplaceAll(key, ".", `\.`)
}

func stringifyPath(path []string) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = escapeKey(p)
	}
	return strings.Join(parts, ".")
}

var errInvalidPath = errors.New("superjson: invalid path")

func parsePath(text string, legacy bool) ([]string, error) {
	if !strings.Contains(text, `\`) {
		return strings.Split(text, "."), nil
	}
	var result []string
	var segment strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		}
		if !legacy && c == '\\' {
			if next == '\\' {
				segment.WriteByte('\\')
				i++
				continue
			}
			if next != '.' {
				return nil, errInvalidPath
			}
		}
		if c == '\\' && next == '.' {
			segment.WriteByte('.')
			i++
			continue
		}
		if c == '.' {
			result = append(result, segment.String())
			segment.Reset()
			continue
		}
		segment.WriteByte(c)
	}
	return append(result, segment.String()), nil
}
