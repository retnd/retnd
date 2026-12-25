package drives

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	out  []byte
	err  error
	name string
	args []string
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	f.name, f.args = name, args
	return f.out, f.err
}

func TestSmartctlArgsAskForReadsOnly(t *testing.T) {
	got := SmartctlArgs("/dev/sda", "megaraid,0")
	want := []string{"--json", "--info", "--health", "--attributes", "--nocheck=standby", "--device=megaraid,0", "/dev/sda"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v", got)
	}
	for _, a := range SmartctlArgs("/dev/nvme0", "") {
		for _, forbidden := range []string{"-t", "--test", "-X", "--abort", "-s", "--set", "-C", "--captive", "-o", "-S", "--smart", "-T", "--tolerance", "-F", "--firmware-bug", "-l", "--log"} {
			if a == forbidden || strings.HasPrefix(a, forbidden+"=") {
				t.Fatalf("argument %q can start a test or change the drive", a)
			}
		}
	}
	if len(SmartctlArgs("/dev/nvme0", "")) != 6 {
		t.Fatalf("no device type, no -d: %v", SmartctlArgs("/dev/nvme0", ""))
	}
}

func TestSmartctlSourceReadsTheFixtureAndKeepsAnExitStatusWithOutput(t *testing.T) {
	runner := &fakeRunner{out: fixture(t, "hdd-behind-megaraid-wd4000fyyx.json"), err: errors.New("exit status 4")}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	src := SmartctlSource{Binary: "/usr/sbin/smartctl", Runner: runner, Now: func() time.Time { return now }}
	r, at, err := src.Read(context.Background(), Setting{Path: "/dev/sda", Type: "megaraid,0"})
	if err != nil || r.Model != "WD4000FYYX" || !at.Equal(now) {
		t.Fatalf("%+v %v %v", r, at, err)
	}
	if runner.name != "/usr/sbin/smartctl" || runner.args[len(runner.args)-1] != "/dev/sda" {
		t.Fatalf("%s %v", runner.name, runner.args)
	}
}

func TestSmartctlSourceWithNoOutputIsAnError(t *testing.T) {
	src := SmartctlSource{Binary: "smartctl", Runner: &fakeRunner{err: errors.New("not found")}, Now: time.Now}
	if _, _, err := src.Read(context.Background(), Setting{Path: "/dev/sda"}); err == nil {
		t.Fatal("want an error")
	}
}

func TestExecRunnerKeepsStdoutOfAProgramThatExitsNonZero(t *testing.T) {
	out, err := ExecRunner{}.Run(context.Background(), "/bin/sh", "-c", "printf '{}'; exit 4")
	if err != nil || string(out) != "{}" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := (ExecRunner{}).Run(context.Background(), "/no/such/smartctl"); err == nil {
		t.Fatal("a missing program is an error")
	}
}

func TestFindSmartctl(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "smartctl")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, ok := FindSmartctl(bin, nil, os.Stat); !ok || p != bin {
		t.Fatalf("%s %v", p, ok)
	}
	if _, ok := FindSmartctl(filepath.Join(dir, "none"), nil, os.Stat); ok {
		t.Fatal("a configured path that is not there")
	}
	found := func(string) (string, error) { return "/usr/sbin/smartctl", nil }
	if p, ok := FindSmartctl("", found, os.Stat); !ok || p != "/usr/sbin/smartctl" {
		t.Fatalf("%s %v", p, ok)
	}
	if _, ok := FindSmartctl("", func(string) (string, error) { return "", errors.New("no") }, os.Stat); ok {
		t.Fatal("not on the path")
	}
}

func writeReport(t *testing.T, body string) (string, time.Time) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "smart.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	return p, mt
}

func reportSource(p string) ReportFileSource {
	return ReportFileSource{Path: p, ReadFile: os.ReadFile, Stat: os.Stat}
}

func TestReportFileAsAnArrayMatchesByDeviceAndRaidType(t *testing.T) {
	body := "[" + string(fixture(t, "hdd-behind-megaraid-wd4000fyyx.json")) + "," + string(fixture(t, "nvme-samsung-970-evo-plus-250gb.json")) + "]"
	p, mt := writeReport(t, body)
	src := reportSource(p)
	r, at, err := src.Read(context.Background(), Setting{Path: "/dev/sda", Type: "megaraid,0"})
	if err != nil || r.Model != "WD4000FYYX" || !at.Equal(mt) {
		t.Fatalf("%+v %v %v", r, at, err)
	}
	if _, _, err := src.Read(context.Background(), Setting{Path: "/dev/sda", Type: "megaraid,7"}); err == nil {
		t.Fatal("another disk behind the same controller must not match")
	}
	n, _, err := src.Read(context.Background(), Setting{Path: "/dev/nvme0"})
	if err != nil || n.Kind != KindNVMe {
		t.Fatalf("%+v %v", n, err)
	}
}

func TestReportFileAsAnObjectOrASingleDocument(t *testing.T) {
	nvme := string(fixture(t, "nvme-samsung-970-evo-plus-250gb.json"))
	for _, body := range []string{`{"devices":[` + nvme + `]}`, nvme} {
		p, _ := writeReport(t, body)
		if r, _, err := reportSource(p).Read(context.Background(), Setting{Path: "/dev/nvme0"}); err != nil || r.Kind != KindNVMe {
			t.Fatalf("%v %+v", err, r)
		}
	}
}

func TestReportFileProblemsAreErrorsNotZeros(t *testing.T) {
	ctx := context.Background()
	if _, _, err := reportSource(filepath.Join(t.TempDir(), "absent")).Read(ctx, Setting{Path: "/dev/sda"}); err == nil {
		t.Fatal("absent")
	}
	for _, body := range []string{"", "[", "not json", "[{}]"} {
		p, _ := writeReport(t, body)
		if _, _, err := reportSource(p).Read(ctx, Setting{Path: "/dev/sda"}); err == nil {
			t.Fatalf("%q must be an error", body)
		}
	}
}

func TestControllerPath(t *testing.T) {
	cases := map[string]string{
		"/dev/nvme0n1": "/dev/nvme0", "/dev/nvme12n3": "/dev/nvme12", "/dev/nvme0": "/dev/nvme0", "/dev/sda": "/dev/sda", "/dev/nvme0n1p2": "/dev/nvme0",
	}
	for in, want := range cases {
		if got := ControllerPath(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}
