package main

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startupLines(o *childOutput) []string {
	var found []string
	for _, line := range o.snapshot() {
		if strings.Contains(line, `"event":"startup"`) {
			found = append(found, line)
		}
	}
	return found
}

func TestServe_1615_TheEngineWritesOneStartupEventWithTheSchemaVersion(t *testing.T) {
	configured := writeServeTestConfig(t)
	fresh := filepath.Join(t.TempDir(), "config.yaml")

	for name, configPath := range map[string]string{"configured": configured, "first run": fresh} {
		t.Run(name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := l.Addr().String()
			_ = l.Close()

			cmd, out := startServeChild(t, configPath, t.TempDir(), serveChildListen+"="+addr)
			defer stopServeChild(t, cmd)

			line := out.waitFor(t, startupWithinTimeout, `"event":"startup"`)
			if !strings.Contains(line, `"log_schema":"1"`) {
				t.Errorf("the startup event carries no log_schema: %s", line)
			}
			time.Sleep(2 * time.Second)
			if got := startupLines(out); len(got) != 1 {
				t.Errorf("want exactly one startup event, got %d:\n%s", len(got), strings.Join(got, "\n"))
			}
		})
	}
}
