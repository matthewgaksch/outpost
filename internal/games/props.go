package games

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ParseKeyValueFile reads a key=value config file (server.properties or Terraria serverconfig.txt),
// ignoring comments (# or //) and blank lines.
func ParseKeyValueFile(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseKeyValue(b), nil
}

func parseKeyValue(b []byte) map[string]string {
	res := make(map[string]string)
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx == -1 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimRight(line[idx+1:], "\r")
		if key != "" {
			res[key] = val
		}
	}
	return res
}

// WriteKeyValueFile updates existing keys in-place while preserving comments, blank lines,
// and unknown keys. New keys are appended deterministically.
func WriteKeyValueFile(path string, updates map[string]string, headerComment string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	var existingLines []string
	if b, err := os.ReadFile(path); err == nil {
		existingLines = strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		// Trim trailing empty element created by trailing newline
		if len(existingLines) > 0 && existingLines[len(existingLines)-1] == "" {
			existingLines = existingLines[:len(existingLines)-1]
		}
	} else if headerComment != "" {
		existingLines = append(existingLines, "# "+headerComment)
	}

	applied := make(map[string]bool, len(updates))
	outLines := make([]string, 0, len(existingLines)+len(updates))
	for _, line := range existingLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
			outLines = append(outLines, line)
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx == -1 {
			outLines = append(outLines, line)
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if newVal, ok := updates[key]; ok {
			outLines = append(outLines, key+"="+sanitizePropValue(newVal))
			applied[key] = true
		} else {
			outLines = append(outLines, line)
		}
	}

	var remainingKeys []string
	for k := range updates {
		if !applied[k] && isValidPropKey(k) {
			remainingKeys = append(remainingKeys, k)
		}
	}
	sort.Strings(remainingKeys)
	for _, k := range remainingKeys {
		outLines = append(outLines, k+"="+sanitizePropValue(updates[k]))
	}

	content := strings.Join(outLines, "\n") + "\n"
	return atomicWriteFile(path, []byte(content), 0o644)
}

func isValidPropKey(k string) bool {
	return k != "" && !strings.ContainsAny(k, "\r\n=")
}

func sanitizePropValue(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", " ")
	v = strings.ReplaceAll(v, `\`, `\\`)
	return v
}
