package compat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var moneyRoutes = map[string]bool{
	"GET /storage-costs":            true,
	"GET /settings/storage-costs":   true,
	"PATCH /settings/storage-costs": true,
	"GET /settings/drives":          true,
	"PATCH /settings/drives":        true,
}

func isMoneySchema(name string) bool {
	return strings.HasPrefix(name, "StorageCost") || strings.HasPrefix(name, "UpdateStorageCost") ||
		name == "StoragePriceFile" || name == "DriveDeviceSetting"
}

func schemasReachedFrom(node any, schemas map[string]any, seen map[string]bool) {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/components/schemas/")
			if !seen[name] {
				seen[name] = true
				schemasReachedFrom(schemas[name], schemas, seen)
			}
		}
		for _, child := range v {
			schemasReachedFrom(child, schemas, seen)
		}
	case []any:
		for _, child := range v {
			schemasReachedFrom(child, schemas, seen)
		}
	}
}

func TestMoneyIsServedOnlyByTheStorageCostComparisonAndItsSettings_1827(t *testing.T) {
	blob, err := os.ReadFile(filepath.Join("..", "..", "..", "api", "v1", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(blob, &doc); err != nil {
		t.Fatal(err)
	}
	schemas := mapAt(doc, "components", "schemas")
	var money []string
	for name := range schemas {
		if isMoneySchema(name) {
			money = append(money, name)
		}
	}
	sort.Strings(money)
	if len(money) < 8 {
		t.Fatalf("only %d schemas are known to carry money, so the guard would inspect almost nothing: %v", len(money), money)
	}

	usedOn := map[string][]string{}
	for path, item := range mapAt(doc, "paths") {
		for method, op := range mapOf(item) {
			reached := map[string]bool{}
			schemasReachedFrom(op, schemas, reached)
			for name := range reached {
				if isMoneySchema(name) {
					usedOn[name] = append(usedOn[name], strings.ToUpper(method)+" "+path)
				}
			}
		}
	}
	var misplaced []string
	for _, name := range money {
		if len(usedOn[name]) == 0 {
			continue
		}
		for _, route := range usedOn[name] {
			if !moneyRoutes[route] {
				misplaced = append(misplaced, name+" is used by "+route)
			}
		}
	}
	if len(misplaced) > 0 {
		sort.Strings(misplaced)
		t.Errorf("money is shown in one place, the storage cost comparison (#1827) at GET /storage-costs, GET and PATCH /settings/storage-costs and the purchase fields at /settings/drives, and these use a schema that carries it somewhere else:\n  %s", strings.Join(misplaced, "\n  "))
	}
	for _, route := range []string{"GET /storage-costs", "PATCH /settings/storage-costs", "PATCH /settings/drives"} {
		found := false
		for _, routes := range usedOn {
			for _, r := range routes {
				found = found || r == route
			}
		}
		if !found {
			t.Errorf("no money schema is reached from %s, so the route list in this test is stale", route)
		}
	}
	if usedOn["StorageCostsResponse"] == nil || usedOn["DriveDeviceSetting"] == nil {
		t.Fatalf("the walk did not reach the comparison or the drive purchase fields: %v", usedOn)
	}
}
