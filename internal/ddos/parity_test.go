package ddos

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"testing"
)

// Keep the Go registry and embedded Python node agent from drifting.
func TestGoPythonMethodRegistryParity(t *testing.T) {
	b, err := os.ReadFile("../../cmd/raincough/node_ddos_agent.py")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\("([a-z][a-z0-9_]+)","`)
	ms := re.FindAllStringSubmatch(string(b), -1)
	py := make([]string, 0, len(ms))
	for _, m := range ms {
		py = append(py, m[1])
	}
	goIDs := make([]string, 0)
	for _, sp := range AllMethodSpecs() {
		goIDs = append(goIDs, sp.ID)
	}
	sort.Strings(py)
	sort.Strings(goIDs)
	if len(py) != len(goIDs) {
		t.Fatalf("method registry drift: go=%d python=%d", len(goIDs), len(py))
	}
	for i := range py {
		if py[i] != goIDs[i] {
			t.Fatalf("method registry drift at %d: go=%s python=%s", i, goIDs[i], py[i])
		}
	}
}

// TestGoPythonParamSchemaParity ensures every method's option schema embedded
// in the Python node agent matches the Go registry exactly, including defaults,
// enum values, min/max and required markers.
func TestGoPythonParamSchemaParity(t *testing.T) {
	b, err := os.ReadFile("../../cmd/raincough/node_ddos_agent.py")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)_METHOD_PARAM_SCHEMAS_JSON = r'''(.*?)'''`).FindSubmatch(b)
	if len(m) != 2 {
		t.Fatal("embedded _METHOD_PARAM_SCHEMAS_JSON block not found")
	}
	var py map[string]map[string]OptionField
	if err := json.Unmarshal(m[1], &py); err != nil {
		t.Fatalf("decode embedded schema: %v", err)
	}
	if len(py) != len(methodSpecs) {
		t.Fatalf("schema count drift: go=%d python=%d", len(methodSpecs), len(py))
	}
	for _, sp := range methodSpecs {
		got, ok := py[sp.ID]
		if !ok {
			t.Fatalf("python schema missing method %s", sp.ID)
		}
		wantJSON, err := json.Marshal(sp.ParamsSchema)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(wantJSON, gotJSON) {
			t.Fatalf("param schema drift for %s:\n go=%s\n py=%s", sp.ID, wantJSON, gotJSON)
		}
	}
}
