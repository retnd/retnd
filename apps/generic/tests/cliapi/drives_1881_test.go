package cliapi_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func readDrivesOnSchedule_1881(t *testing.T, svc *service.BackupService) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = svc.RunOnSchedule(ctx)
	}()
	stop = func() {
		cancel()
		<-stopped
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		resp, err := svc.Drives(ctx)
		if err != nil {
			stop()
			t.Fatal(err)
		}
		if resp.ReadAt != nil {
			return stop
		}
	}
	stop()
	t.Fatal("the engine never tried to read its drives")
	return nil
}

func TestTheDrivesCommandSaysWhatTheDrivesPageIsServed_1881(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real CLI")
	}
	root := repoRoot(t)
	bin := buildCLI(t, root)
	smart, err := os.ReadFile(filepath.Join(root, "core", "internal", "drives", "testdata", "smartctl", "nvme-samsung-970-evo-plus-250gb.json"))
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name        string
		goodReading bool
		says        string
	}{
		{"no reading ever worked", false, "report_file: drives: report file: open "},
		{"one good reading and then a failure", true, "The last attempt to read this drive failed (report_file: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, configPath := writeFixture(t)
			report := filepath.Join(dir, "smart.json")
			block := "drives:\n  report_file: " + report + "\n  devices:\n    - path: /dev/nvme0\n"
			if err := os.WriteFile(configPath, []byte(readFile(t, configPath)+block), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.goodReading {
				if err := os.WriteFile(report, smart, 0o600); err != nil {
					t.Fatal(err)
				}
				svc, closeSvc, err := service.Open(context.Background(), configPath)
				if err != nil {
					t.Fatal(err)
				}
				readDrivesOnSchedule_1881(t, svc)()
				if err := closeSvc(); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(report); err != nil {
					t.Fatal(err)
				}
			}
			live := startStack(t, configPath)
			t.Cleanup(readDrivesOnSchedule_1881(t, live.backend))
			page := signIn(t, live.uiURL)

			text := runCLI(t, bin, routeTo(live.engineURL), "drives", "--config", configPath)
			asJSON := runCLI(t, bin, routeTo(live.engineURL), "drives", "--config", configPath, "--json")
			var served, printed apicontract.DrivesResponse
			page.get("/api/v1/drives", &served)
			if text.code != 0 || asJSON.code != 0 {
				t.Fatalf("drives failed beside a running engine\n%s\n%s", text, asJSON)
			}
			if !strings.Contains(text.stdout, tc.says) {
				t.Errorf("drives does not print %q:\n%s", tc.says, text)
			}
			for _, d := range served.Drives {
				for _, m := range d.Missing {
					if !strings.Contains(text.stdout, m.Why) {
						t.Errorf("the page is served %q about %s and drives does not print it:\n%s", m.Why, d.Path, text)
					}
				}
			}
			if err := json.Unmarshal([]byte(asJSON.stdout), &printed); err != nil {
				t.Fatalf("drives --json did not print one document: %v\n%s", err, asJSON)
			}
			for _, resp := range []apicontract.DrivesResponse{served, printed} {
				for i := range resp.Drives {
					resp.Drives[i].Rates = nil
				}
			}
			if !reflect.DeepEqual(printed, served) {
				want, err := json.MarshalIndent(served, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				t.Errorf("drives --json is not what GET /api/v1/drives serves\nprinted:\n%s\nserved:\n%s", asJSON.stdout, want)
			}

			unrouted := runCLI(t, bin, nil, "drives", "--config", configPath)
			if unrouted.code != 0 || !strings.Contains(unrouted.stderr, "mode: unconfirmed") || !strings.Contains(unrouted.stderr, "only the running engine knows whether a later attempt to read a drive failed") {
				t.Errorf("with no route to the engine, drives shows the record as if it were current:\n%s", unrouted)
			}
		})
	}
}
