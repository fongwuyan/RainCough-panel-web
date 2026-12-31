// Command ddos-schema-dump prints the Go DDoS method registry as JSON for the
// embedded Python node schema generator.
package main

import (
	"encoding/json"
	"os"

	"raincough/internal/ddos"
)

func main() {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(ddos.AllMethodSpecs()); err != nil {
		panic(err)
	}
}
