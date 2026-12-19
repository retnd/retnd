package webhost

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/apps/common/platform/capabilities"
)

func TestSystemVersion_StillAnswersAdoptedPathsAsAnEmptyArray_1547(t *testing.T) {
	router := newTestRouterForSystem(t, capabilities.PlatformCapabilities{})
	rec := doGet(t, router, "/api/v1/system/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}

	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	raw, present := body["adopted_paths"]
	if !present {
		t.Fatalf("adopted_paths is gone from the response, but removing a field is an /api/v2 change, so v1 keeps it (always empty) until then: %s", rec.Body.String())
	}
	if string(raw) != "[]" {
		t.Errorf("adopted_paths = %s, want [] now that nothing is adopted", raw)
	}
}

func TestTheContractKeepsAdoptedPathsAsDeprecated_1547(t *testing.T) {
	raw, err := os.ReadFile("../../../api/v1/openapi.json")
	if err != nil {
		t.Fatalf("read the contract: %v", err)
	}
	var contract struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Description string `json:"description"`
				} `json:"properties"`
				Required []string `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatalf("decode the contract: %v", err)
	}

	if _, ok := contract.Components.Schemas["AdoptedPath"]; !ok {
		t.Errorf("the AdoptedPath schema is gone, and VersionResponse.adopted_paths still names it as its items")
	}
	version := contract.Components.Schemas["VersionResponse"]
	field, ok := version.Properties["adopted_paths"]
	if !ok {
		t.Fatalf("VersionResponse no longer declares adopted_paths, and docs/api/contract.md says a removed field waits for /api/v2")
	}
	if !strings.HasPrefix(field.Description, "Deprecated") {
		t.Errorf("VersionResponse.adopted_paths is always empty now and its description does not open by saying it is deprecated: %q", field.Description)
	}
	required := false
	for _, name := range version.Required {
		required = required || name == "adopted_paths"
	}
	if !required {
		t.Errorf("VersionResponse no longer requires adopted_paths, so a v1 client that reads it can no longer count on it")
	}
}
