package office

import (
	"bytes"
	"encoding/json"
	"os"
	"strconv"
	"unicode/utf16"
)

// jsSliceUnits is JavaScript's s.slice(0, n): n UTF-16 code units, not bytes or runes.
func jsSliceUnits(s string, n int) string {
	units := 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

func itoa(n int) string { return strconv.Itoa(n) }

// writeJSON saves v as JSON.stringify(v, null, 2) does, readable only by the office's user.
func writeJSON(file string, v any) error {
	b, err := indented(v)
	if err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o600)
}

// writeJSONLine is writeJSON with a newline at the end.
func writeJSONLine(file string, v any) error {
	b, err := indented(v)
	if err != nil {
		return err
	}
	return os.WriteFile(file, append(b, '\n'), 0o600)
}

func indented(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
