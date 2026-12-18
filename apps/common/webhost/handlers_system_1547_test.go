package webhost

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/retnd/retnd/apps/common/platform/capabilities"
)

func TestSystemVersion_DoesNotReportAdoptedPaths_1547(t *testing.T) {
	router := newTestRouterForSystem(t, capabilities.PlatformCapabilities{})
	rec := doGet(t, router, "/api/v1/system/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body: %s", rec.Code, rec.Body.String())
	}

	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if raw, present := body["adopted_paths"]; present {
		t.Errorf("adopted_paths = %s is still on the response, but no path is adopted any more", raw)
	}
}

func TestTheContractDeclaresNoAdoptedPaths_1547(t *testing.T) {
	raw, err := os.ReadFile("../../../api/v1/openapi.json")
	if err != nil {
		t.Fatalf("read the contract: %v", err)
	}
	var contract struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatalf("decode the contract: %v", err)
	}

	if _, ok := contract.Components.Schemas["AdoptedPath"]; ok {
		t.Errorf("the AdoptedPath schema is still declared")
	}
	version := contract.Components.Schemas["VersionResponse"]
	if _, ok := version.Properties["adopted_paths"]; ok {
		t.Errorf("VersionResponse still declares adopted_paths")
	}
	for _, name := range version.Required {
		if name == "adopted_paths" {
			t.Errorf("VersionResponse still requires adopted_paths")
		}
	}
}
