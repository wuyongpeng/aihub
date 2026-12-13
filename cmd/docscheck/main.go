package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

func main() {
	files := []string{"docs/openapi/admin.yaml", "docs/openapi/data-plane.yaml"}
	failed := false
	for _, name := range []string{"admin.yaml", "data-plane.yaml"} {
		a, errA := os.ReadFile("docs/openapi/" + name)
		b, errB := os.ReadFile("internal/admin/swagger/" + name)
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			fmt.Fprintf(os.Stderr, "%s: embedded copy does not match docs/openapi\n", name)
			failed = true
		}
	}
	for _, path := range files {
		if err := check(path); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func check(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if doc["openapi"] == nil || doc["paths"] == nil || doc["info"] == nil {
		return fmt.Errorf("missing openapi, info, or paths")
	}
	var missing []string
	walk(doc, doc, &missing)
	if len(missing) > 0 {
		return fmt.Errorf("unresolved refs: %s", strings.Join(missing, ", "))
	}
	return nil
}

func walk(root, node any, missing *[]string) {
	switch n := node.(type) {
	case map[string]any:
		if ref, ok := n["$ref"].(string); ok {
			if !resolve(root, ref) {
				*missing = append(*missing, ref)
			}
		}
		for _, v := range n {
			walk(root, v, missing)
		}
	case []any:
		for _, v := range n {
			walk(root, v, missing)
		}
	}
}

func resolve(root any, ref string) bool {
	if !strings.HasPrefix(ref, "#/") {
		return false
	}
	cur := root
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur, ok = m[part]
		if !ok {
			return false
		}
	}
	return true
}
