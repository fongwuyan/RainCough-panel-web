package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed core_codes.json
var coreCodesJSON []byte

type coreCodeCatalog struct {
	Schema         int               `json:"schema"`
	CatalogVersion string            `json:"catalog_version"`
	Codes          []responseCodeDef `json:"codes"`
}

var (
	coreOnce    sync.Once
	coreCatalog coreCodeCatalog
	coreErr     error
)

func loadCoreCodes() (coreCodeCatalog, error) {
	coreOnce.Do(func() {
		coreErr = json.Unmarshal(coreCodesJSON, &coreCatalog)
	})
	return coreCatalog, coreErr
}

func coreResponseCodes() []responseCodeDef {
	c, err := loadCoreCodes()
	if err != nil {
		return minimalResponseCodes()
	}
	return append([]responseCodeDef(nil), c.Codes...)
}

func coreCatalogVersion() string {
	c, err := loadCoreCodes()
	if err != nil || c.CatalogVersion == "" {
		return "core-min"
	}
	return c.CatalogVersion
}

// pluginResponseCodes 从插件 manifest 读取可选 response_codes 声明。
// 支持:
//
//	"response_codes": [ {code,...}, ... ]
//	"response_codes": "codes.json"
func pluginResponseCodes(pluginsDir string) map[string][]responseCodeDef {
	out := map[string][]responseCodeDef{}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(pluginsDir, e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if err != nil {
			continue
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal(b, &raw) != nil {
			continue
		}
		name := e.Name()
		if v, ok := raw["name"]; ok {
			var s string
			if json.Unmarshal(v, &s) == nil && s != "" {
				name = s
			}
		}
		v, ok := raw["response_codes"]
		if !ok {
			v = raw["responseCodes"]
		}
		if len(v) == 0 {
			continue
		}
		var codes []responseCodeDef
		var file string
		if json.Unmarshal(v, &codes) != nil {
			if json.Unmarshal(v, &file) != nil || strings.TrimSpace(file) == "" {
				continue
			}
			p := file
			if !filepath.IsAbs(p) {
				p = filepath.Join(dir, filepath.FromSlash(p))
			}
			cb, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			var doc struct {
				Codes []responseCodeDef `json:"codes"`
			}
			if json.Unmarshal(cb, &doc) != nil {
				if json.Unmarshal(cb, &codes) != nil {
					continue
				}
			} else {
				codes = doc.Codes
			}
		}
		valid := make([]responseCodeDef, 0, len(codes))
		seen := map[string]bool{}
		for _, c := range codes {
			if !strings.HasPrefix(c.Code, "RC-") || seen[c.Code] {
				continue
			}
			seen[c.Code] = true
			valid = append(valid, c)
		}
		if len(valid) > 0 {
			out[name] = valid
		}
	}
	return out
}
