// Command gen writes protocol_gen.go from schema.json; `go generate ./internal/protocol` runs it.
package main

import (
	"fmt"
	"os"

	"github.com/kritnambutt/agent-office/internal/protocol/internal/gogen"
)

func main() {
	schema, err := os.ReadFile("schema.json")
	if err == nil {
		var src []byte
		var raw []string
		if src, raw, err = gogen.Generate(schema); err == nil {
			err = os.WriteFile("protocol_gen.go", src, 0o644)
			for _, r := range raw {
				fmt.Fprintf(os.Stderr, "gen: left as json.RawMessage: %s\n", r)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}
