//go:build kopiabench

package e2eproduction_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	epicWCgroupDir   = "/sys/fs/cgroup"
	epicWSampleEvery = 200 * time.Millisecond
	epicWBeforeFirst = "seeding"
)

func epicWCgroupValue(dir, file string) (int64, error) {
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, err
	}

	return strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
}

func epicWCgroupStat(dir, file, key string) (int64, error) {
	raw, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return 0, err
	}

	for line := range strings.Lines(string(raw)) {
		if name, value, found := strings.Cut(strings.TrimSpace(line), " "); found && name == key {
			return strconv.ParseInt(value, 10, 64)
		}
	}

	return 0, fmt.Errorf("%s has no %q line", file, key)
}

func epicWPhaseLog(path string) (done []epicWPhase, current string, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, epicWBeforeFirst, nil
	}

	if err != nil {
		return nil, "", err
	}

	current = epicWBeforeFirst

	for line := range strings.Lines(string(raw)) {
		if !strings.HasSuffix(line, "\n") {
			break
		}

		var phase epicWPhase
		if err := json.Unmarshal([]byte(line), &phase); err != nil {
			return nil, "", err
		}

		if phase.Seconds == 0 {
			current = phase.Name

			continue
		}

		done = append(done, phase)
		current = "after " + phase.Name
	}

	return done, current, nil
}

func superviseEpicW(t *testing.T, cgroup, scratch string, w epicWWorkload, pattern string) epicWCappedRecord {
	t.Helper()

	iteration, _ := strconv.Atoi(os.Getenv("RETND_W24_ITERATION"))

	rec := epicWCappedRecord{
		Workload: w.name, Files: w.files(), Directories: w.directories(), FileBytes: w.fileBytes,
		Iteration: iteration,
		Commit:    os.Getenv("RETND_W24_COMMIT"),
		Host:      os.Getenv("RETND_W24_HOST"),
		Disk:      os.Getenv("RETND_W24_DISK"),
	}

	must := func(value int64, err error) int64 {
		t.Helper()

		if err != nil {
			t.Fatalf("reading the memory cgroup: %v", err)
		}

		return value
	}

	rec.MemoryMaxBytes = must(epicWCgroupValue(cgroup, "memory.max"))
	rec.SwapMaxBytes = must(epicWCgroupValue(cgroup, "memory.swap.max"))

	phases := filepath.Join(scratch, "phases.jsonl")
	counters := filepath.Join(scratch, "record.jsonl")
	temp := filepath.Join(scratch, "tmp")

	if err := os.Mkdir(temp, 0o700); err != nil {
		t.Fatalf("preparing %s: %v", temp, err)
	}

	cmd := exec.Command(os.Args[0], "-test.run", pattern, "-test.v", "-test.timeout", "12h")
	cmd.Env = append(os.Environ(), "TMPDIR="+temp, "RETND_W24_PHASES="+phases, "RETND_W24_RECORD="+counters)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the measured process: %v", err)
	}

	ended := make(chan error, 1)

	go func() { ended <- cmd.Wait() }()

	anon := map[string]int64{}
	ticker := time.NewTicker(epicWSampleEvery)

	defer ticker.Stop()

	var waitErr error

	for running := true; running; {
		select {
		case waitErr = <-ended:
			running = false
		case <-ticker.C:
			_, current, err := epicWPhaseLog(phases)
			if err != nil {
				t.Fatalf("reading the phase log: %v", err)
			}

			now := must(epicWCgroupStat(cgroup, "memory.stat", "anon"))
			anon[current] = max(anon[current], now)
			rec.AnonPeakBytes = max(rec.AnonPeakBytes, now)
		}
	}

	done, current, err := epicWPhaseLog(phases)
	if err != nil {
		t.Fatalf("reading the phase log: %v", err)
	}

	rec.Phase = current
	rec.Exit = cmd.ProcessState.String()

	for _, phase := range done {
		rec.Phases = append(rec.Phases, epicWCappedPhase{Name: phase.Name, Seconds: phase.Seconds, AnonPeakBytes: anon[phase.Name]})
	}

	rec.OOMKills = must(epicWCgroupStat(cgroup, "memory.events", "oom_kill"))
	rec.LimitHits = must(epicWCgroupStat(cgroup, "memory.events", "max"))
	rec.CgroupPeakBytes = must(epicWCgroupValue(cgroup, "memory.peak"))
	rec.SupervisorPeakBytes = peakRSSBytes()

	if usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		rec.PeakRSSBytes = rssBytes(int64(usage.Maxrss))
	}

	run, readErr := os.ReadFile(counters)
	rec.Run = bytes.TrimSpace(run)

	status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)

	switch {
	case waitErr == nil && readErr == nil:
		rec.Outcome = epicWFinished
	case status.Signaled() && status.Signal() == syscall.SIGKILL:
		rec.Outcome = epicWKilled
	default:
		rec.Outcome = epicWFailed
	}

	return rec
}

func TestEpicWInsideAMemoryLimit(t *testing.T) {
	if limit, err := epicWCgroupValue(epicWCgroupDir, "memory.max"); err != nil {
		t.Skipf("this measures a container with a memory limit, and here the limit reads %d (%v)", limit, err)
	}

	for _, w := range epicWWorkloads() {
		t.Run(w.name, func(t *testing.T) {
			rec := superviseEpicW(t, epicWCgroupDir, t.TempDir(), w, "^TestEpicWBaseline$/^"+w.name+"$")

			line, err := json.Marshal(rec)
			if err != nil {
				t.Fatalf("encoding the record: %v", err)
			}

			t.Logf("W24_CAPPED %s", line)

			appendEpicWLine(t, os.Getenv("RETND_W24_RECORD"), rec)

			if rec.Outcome == epicWFailed {
				t.Errorf("the measured process ended %s in phase %q, which is neither finished nor killed", rec.Exit, rec.Phase)
			}
		})
	}
}

func TestEpicWDiesInTheSteadyRun(t *testing.T) {
	if os.Getenv("RETND_W24_DIE") == "" {
		t.Skip("only TestAKilledRunIsRecordedWithThePhaseItWasIn_1873 starts this")
	}

	measurePhase(t, "first_run", func() { time.Sleep(3 * epicWSampleEvery) })
	measurePhase(t, "steady_run", func() {
		time.Sleep(3 * epicWSampleEvery)

		if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
			t.Fatalf("killing this process: %v", err)
		}

		select {}
	})
}

func TestAKilledRunIsRecordedWithThePhaseItWasIn_1873(t *testing.T) {
	cgroup := t.TempDir()

	for name, content := range map[string]string{
		"memory.max":      "2147483648\n",
		"memory.swap.max": "0\n",
		"memory.peak":     "2147483648\n",
		"memory.stat":     "anon 1048576\nfile 4096\n",
		"memory.events":   "low 0\nhigh 0\nmax 12\noom 1\noom_kill 1\noom_group_kill 0\n",
	} {
		if err := os.WriteFile(filepath.Join(cgroup, name), []byte(content), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}

	t.Setenv("RETND_W24_DIE", "1")

	rec := superviseEpicW(t, cgroup, t.TempDir(), epicWWorkloads()[0], "^TestEpicWDiesInTheSteadyRun$")

	if rec.Outcome != epicWKilled || rec.Phase != "steady_run" || rec.OOMKills != 1 || rec.LimitHits != 12 {
		t.Errorf("a run killed in the steady run is recorded as %q in %q with %d kills and %d limit hits (%s)", rec.Outcome, rec.Phase, rec.OOMKills, rec.LimitHits, rec.Exit)
	}

	if len(rec.Phases) != 1 || rec.Phases[0].Name != "first_run" || rec.Phases[0].AnonPeakBytes != 1<<20 {
		t.Errorf("the phases it finished are recorded as %+v", rec.Phases)
	}

	if rec.PeakRSSBytes <= 0 || len(rec.Run) != 0 {
		t.Errorf("a killed run is recorded with a peak of %d bytes and %d bytes of counters", rec.PeakRSSBytes, len(rec.Run))
	}
}
