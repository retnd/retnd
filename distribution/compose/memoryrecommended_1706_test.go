package compose_test

import (
	"os"
	"strings"
	"testing"
)

func TestTheEngineIsRecommendedOneGiBAndTheFormulaIsWrittenBesideIt_1706(t *testing.T) {
	for _, path := range []string{"../../container/compose.yaml", "../../scripts/install/install_docker_host.py"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}

		text := string(raw)

		if strings.Contains(text, "memory_recommended: 512Mi") {
			t.Errorf("%s still recommends 512Mi for the engine, which the measured line puts at about 200,000 entries", path)
		}

		_, engine, found := strings.Cut(text, "    engine:\n      memory_idle: 128Mi\n")
		if !found || !strings.HasPrefix(engine, "      memory_recommended: 1Gi\n") {
			t.Errorf("%s does not recommend 1Gi for the engine", path)
		}

		for _, want := range []string{"250 MiB plus 0.7 KiB", "about 200,000 entries", "100,000 if most are directories wants 1Gi", "1Gi about 500,000", "2Gi for 1m", "24Mi per CPU above 4"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q beside the memory figure", path, want)
			}
		}
	}
}
