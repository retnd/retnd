package compose_test

import (
	"testing"

	"github.com/retnd/retnd/distribution/compose"
)

func TestTheEngineServicePassesTheIncrementalEngineSwitchThrough_1702(t *testing.T) {
	doc := canonical(t)
	engines := 0
	for name, role := range doc.Roles() {
		if role != compose.RoleEngine {
			continue
		}
		engines++
		env, _ := doc.Service(name)["environment"].(map[string]any)
		if got := env["RETND_INCREMENTAL_ENGINE"]; got != "${RETND_INCREMENTAL_ENGINE:-}" {
			t.Errorf("the %s service passes RETND_INCREMENTAL_ENGINE through as %v, want ${RETND_INCREMENTAL_ENGINE:-}, so the kill switch on a compose deployment is a file edit and a restart", name, got)
		}
	}
	if engines == 0 {
		t.Fatal("the canonical definition has no engine service, so nothing above checked anything")
	}
}
