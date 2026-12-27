package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

const onRecordNote_1881 = "only the running engine knows whether a later attempt to read a drive failed"

func drivesDeployment_1881(t *testing.T) (configPath, report string) {
	t.Helper()
	configPath = seededDeployment(t)
	report = filepath.Join(filepath.Dir(configPath), "smart.json")
	block := "drives:\n  report_file: " + report + "\n  devices:\n    - path: /dev/nvme0\n"
	if err := os.WriteFile(configPath, []byte(readFile(t, configPath)+block), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, report
}

func startDriveReads_1881(t *testing.T, svc *service.BackupService) (stop func()) {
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
			t.Fatalf("asking the engine for its drives: %v", err)
		}
		if resp.ReadAt != nil {
			return stop
		}
	}
	stop()
	t.Fatal("the engine never tried to read its drives")
	return nil
}

func leaveOneGoodReading_1881(t *testing.T, configPath, report string) {
	t.Helper()
	smart, err := os.ReadFile(filepath.Join("..", "..", "internal", "drives", "testdata", "smartctl", "nvme-samsung-970-evo-plus-250gb.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, smart, 0o600); err != nil {
		t.Fatal(err)
	}
	svc, closeSvc, err := service.Open(context.Background(), configPath)
	if err != nil {
		t.Fatal(err)
	}
	startDriveReads_1881(t, svc)()
	if err := closeSvc(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(report); err != nil {
		t.Fatal(err)
	}
}

func startReadingEngine_1881(t *testing.T, configPath string) *readEngine {
	t.Helper()
	engine := startReadEngine(t, configPath, configPath)
	t.Cleanup(startDriveReads_1881(t, engine.svc))
	engine.use(t)
	return engine
}

func runDrives_1881(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	stderr = captureStderr(t, func() {
		stdout = captureStdout(t, func() { code = run(append([]string{"drives"}, args...)) })
	})
	return code, stdout, stderr
}

func engineDrives_1881(t *testing.T, engine *readEngine) apicontract.DrivesResponse {
	t.Helper()
	resp, err := engine.svc.Drives(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func withoutRates_1881(resp apicontract.DrivesResponse) apicontract.DrivesResponse {
	for i := range resp.Drives {
		resp.Drives[i].Rates = nil
	}
	return resp
}

func requireEngineAnswer_1881(t *testing.T, code int, stdout, stderr string, served apicontract.DrivesResponse) {
	t.Helper()
	if code != 0 {
		t.Fatalf("drives exited %d beside a running engine\n%s\n%s", code, stdout, stderr)
	}
	requireOnly(t, "drives", stderr, engineAttachedReadLine, directReadLine, unconfirmedReadLine)
	if strings.Contains(stderr, onRecordNote_1881) {
		t.Errorf("drives printed the engine's own answer and called it a reading from the record:\n%s", stderr)
	}
	if want := "read_at: " + *served.ReadAt + "\n"; !strings.Contains(stdout, want) {
		t.Errorf("drives does not say when the engine last tried to read the drives, want %q in:\n%s", want, stdout)
	}
	for _, d := range served.Drives {
		for _, m := range d.Missing {
			if !strings.Contains(stdout, m.Why) {
				t.Errorf("the engine says %q about %s and drives does not:\n%s", m.Why, d.Path, stdout)
			}
			if m.Allow != nil && !strings.Contains(stdout, *m.Allow) {
				t.Errorf("the engine says how to allow it (%q) about %s and drives does not:\n%s", *m.Allow, d.Path, stdout)
			}
		}
	}
}

func TestDrivesSaysWhyTheRunningEngineHasNoReading_1881(t *testing.T) {
	configPath, report := drivesDeployment_1881(t)
	engine := startReadingEngine_1881(t, configPath)

	code, stdout, stderr := runDrives_1881(t, "--config", configPath)

	requireEngineAnswer_1881(t, code, stdout, stderr, engineDrives_1881(t, engine))
	for _, want := range []string{"report_file: drives: report file: open " + report, "Pass /dev/nvme0 into the container"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("drives does not print %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "No reading") {
		t.Errorf("the engine tried and failed, and drives says no reading was tried:\n%s", stdout)
	}
}

func TestDrivesSaysTheLastAttemptFailedAfterAGoodReading_1881(t *testing.T) {
	configPath, report := drivesDeployment_1881(t)
	leaveOneGoodReading_1881(t, configPath, report)
	engine := startReadingEngine_1881(t, configPath)

	code, stdout, stderr := runDrives_1881(t, "--config", configPath)

	requireEngineAnswer_1881(t, code, stdout, stderr, engineDrives_1881(t, engine))
	for _, want := range []string{"The last attempt to read this drive failed (report_file: ", "  health: passed\n", "  last_good_read_at: "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("drives does not print %q:\n%s", want, stdout)
		}
	}
}

func TestDrivesJSONIsTheRunningEnginesBody_1881(t *testing.T) {
	configPath, report := drivesDeployment_1881(t)
	leaveOneGoodReading_1881(t, configPath, report)
	engine := startReadingEngine_1881(t, configPath)
	time.Sleep(1100 * time.Millisecond)

	code, stdout, stderr := runDrives_1881(t, "--config", configPath, "--json")
	if code != 0 {
		t.Fatalf("drives --json exited %d\n%s", code, stderr)
	}
	var printed apicontract.DrivesResponse
	if err := json.Unmarshal([]byte(stdout), &printed); err != nil {
		t.Fatalf("drives --json did not print one document: %v\n%s", err, stdout)
	}

	served := engineDrives_1881(t, engine)
	if !reflect.DeepEqual(withoutRates_1881(printed), withoutRates_1881(served)) {
		want, err := json.MarshalIndent(served, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("drives --json is not what the engine serves\nprinted:\n%s\nserved:\n%s", stdout, want)
	}
	requireOnly(t, "drives --json", stderr, engineAttachedReadLine, directReadLine, unconfirmedReadLine)
}

func TestDrivesWithoutAnEngineSaysItPrintsTheLastReadingOnRecord_1881(t *testing.T) {
	for _, tc := range []struct {
		name          string
		announced     bool
		want, notWant string
	}{
		{"nothing serving", false, directReadLine, unconfirmedReadLine},
		{"an engine with no route to it", true, unconfirmedReadLine, directReadLine},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configPath, report := drivesDeployment_1881(t)
			leaveOneGoodReading_1881(t, configPath, report)
			t.Setenv(apiURLEnv, "")
			if tc.announced {
				release, err := service.AnnounceServing(configPath)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = release() })
			}

			code, stdout, stderr := runDrives_1881(t, "--config", configPath)
			if code != 0 {
				t.Fatalf("drives exited %d with a reading on record\n%s", code, stderr)
			}
			requireOnly(t, "drives", stderr, tc.want, tc.notWant, engineAttachedReadLine)
			if !strings.Contains(stderr, onRecordNote_1881) {
				t.Errorf("drives shows the last reading as if it were current:\n%s\n%s", stdout, stderr)
			}
			if !strings.Contains(stdout, "  last_good_read_at: ") {
				t.Errorf("drives does not date the reading it shows:\n%s", stdout)
			}

			code, stdout, stderr = runDrives_1881(t, "--config", configPath, "--json")
			if code != 0 {
				t.Fatalf("drives --json exited %d with a reading on record\n%s", code, stderr)
			}
			if !strings.Contains(stderr, onRecordNote_1881) {
				t.Errorf("drives --json shows the last reading as if it were current:\n%s", stderr)
			}
			var printed apicontract.DrivesResponse
			if err := json.Unmarshal([]byte(stdout), &printed); err != nil {
				t.Fatalf("drives --json did not print one document: %v\n%s", err, stdout)
			}
			if printed.ReadAt != nil {
				t.Errorf("no engine was asked and read_at is %s", *printed.ReadAt)
			}
			for _, d := range printed.Drives {
				if d.RetndCountedSince != nil || d.RetndReadBytes != nil || d.RetndWrittenBytes != nil {
					t.Errorf("%s carries this command's own counters as the engine's:\n%s", d.Path, stdout)
				}
			}
		})
	}
}

func TestDrivesWithNothingOnRecordDoesNotClaimNobodyTried_1881(t *testing.T) {
	configPath, _ := drivesDeployment_1881(t)
	t.Setenv(apiURLEnv, "")

	code, stdout, stderr := runDrives_1881(t, "--config", configPath)
	if code != 0 {
		t.Fatalf("drives exited %d with nothing on record\n%s", code, stderr)
	}
	if strings.Contains(stdout, "No reading has been taken yet") {
		t.Errorf("drives cannot know whether an engine tried to read this drive, and says none did:\n%s", stdout)
	}
	if !strings.Contains(stdout, "No reading is on record yet") || !strings.Contains(stderr, onRecordNote_1881) {
		t.Errorf("drives does not say that nothing is on record and who would know more:\n%s\n%s", stdout, stderr)
	}
}

func TestDrivesSwitchedOffIsTheSameAnswerWithAndWithoutAnEngine_1881(t *testing.T) {
	const off = "drives: off (there is no drives: block in the configuration)\n"
	configPath := seededDeployment(t)
	t.Setenv(apiURLEnv, "")
	code, stdout, stderr := runDrives_1881(t, "--config", configPath)
	if code != 0 || stdout != off {
		t.Errorf("drives exited %d and printed %q with nothing serving", code, stdout)
	}
	requireOnly(t, "drives", stderr, directReadLine, engineAttachedReadLine, unconfirmedReadLine)
	if strings.Contains(stderr, onRecordNote_1881) {
		t.Errorf("drives are off and the command talks about readings:\n%s", stderr)
	}

	engine := startReadEngine(t, configPath, configPath)
	engine.use(t)
	code, stdout, stderr = runDrives_1881(t, "--config", configPath)
	if code != 0 || stdout != off {
		t.Errorf("drives exited %d and printed %q beside an engine", code, stdout)
	}
	requireOnly(t, "drives", stderr, engineAttachedReadLine, directReadLine, unconfirmedReadLine)
}

func TestDrivesPrintsNothingWhenTheEngineCannotAnswer_1881(t *testing.T) {
	configPath, report := drivesDeployment_1881(t)
	leaveOneGoodReading_1881(t, configPath, report)
	engine := startReadEngine(t, configPath, configPath)
	engine.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == apicontract.BasePath+"/drives" {
			engine.fail(w, errors.New("the journal is locked"))
			return
		}
		engine.serve(w, r)
	})
	engine.use(t)

	code, stdout, stderr := runDrives_1881(t, "--config", configPath)
	if code == 0 || stdout != "" {
		t.Errorf("the engine could not answer, and drives exited %d and printed:\n%s", code, stdout)
	}
	if !strings.Contains(stderr, "was asked what its drives say") {
		t.Errorf("drives does not say which question the engine left open:\n%s", stderr)
	}
}

func TestDrivesRefusesWhenTheEngineHoldsADifferentConfiguration_1881(t *testing.T) {
	configPath, report := drivesDeployment_1881(t)
	leaveOneGoodReading_1881(t, configPath, report)
	engine := startReadEngine(t, configPath, divergedConfig(t, configPath))
	engine.use(t)

	code, stdout, stderr := runDrives_1881(t, "--config", configPath)
	if code == 0 || stdout != "" {
		t.Errorf("the engine holds another configuration, and drives exited %d and printed:\n%s", code, stdout)
	}
	requireOnly(t, "drives", stderr, "is holding a different configuration", engineAttachedReadLine, directReadLine)
}
