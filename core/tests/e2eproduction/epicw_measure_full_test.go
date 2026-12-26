//go:build kopiabench

package e2eproduction_test

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"
)

const epicWRestoreStride = 97

type epicWPhase struct {
	Name          string  `json:"name"`
	Seconds       float64 `json:"seconds"`
	HeapPeakBytes uint64  `json:"heap_peak_bytes"`
}

type epicWRecord struct {
	Workload                        string           `json:"workload"`
	FileBytes                       int              `json:"file_bytes"`
	Iteration                       int              `json:"iteration"`
	WorkloadsBeforeInProcess        int              `json:"workloads_before_in_process"`
	GoOS                            string           `json:"goos"`
	GoArch                          string           `json:"goarch"`
	CPUs                            int              `json:"cpus"`
	GoVersion                       string           `json:"go_version"`
	First                           epicWRunCounters `json:"first_run"`
	Second                          epicWRunCounters `json:"steady_state_run"`
	ChangedFiles                    int              `json:"changed_files"`
	RepositoryBytesAfterFirst       int64            `json:"repository_bytes_after_first"`
	RepositoryBytesAfterSecond      int64            `json:"repository_bytes_after_steady"`
	RepositoryBytesAfterMaintenance int64            `json:"repository_bytes_after_maintenance"`
	RetentionDeleted                int              `json:"retention_deleted"`
	RetentionKept                   int              `json:"retention_kept"`
	MaintenanceReclaimedBytes       int64            `json:"maintenance_reclaimed_bytes"`
	RestoredFiles                   int              `json:"restored_files"`
	RestoredBytes                   int64            `json:"restored_bytes"`
	Phases                          []epicWPhase     `json:"phases"`
	PeakRSSBytes                    int64            `json:"peak_rss_bytes"`
}

var (
	epicWPhases        []epicWPhase
	epicWWorkloadsDone int
)

func epicWWorkloads() []epicWWorkload {
	return []epicWWorkload{
		{name: epicWFullNames[0], entries: 100_000, filesPerGroup: 100, groupDepth: 1, fileBytes: 4 << 10},
		{name: epicWFullNames[1], entries: 1_000_000, filesPerGroup: 100, groupDepth: 1, fileBytes: 4 << 10},
		{name: epicWFullNames[2], entries: 1_000_000, filesPerGroup: 1, groupDepth: 9, fileBytes: 4 << 10},
	}
}

func measurePhase(t *testing.T, name string, fn func()) {
	t.Helper()

	sampler := newHeapSampler()
	started := time.Now()

	fn()

	elapsed := time.Since(started)

	epicWPhases = append(epicWPhases, epicWPhase{Name: name, Seconds: elapsed.Seconds(), HeapPeakBytes: sampler.stop()})
}

func finishEpicWRecord(t *testing.T, res epicWResult) {
	t.Helper()

	iteration, _ := strconv.Atoi(os.Getenv("RETND_W24_ITERATION"))

	line, err := json.Marshal(epicWRecord{
		Workload:                        res.workload.name,
		FileBytes:                       res.workload.fileBytes,
		Iteration:                       iteration,
		WorkloadsBeforeInProcess:        epicWWorkloadsDone,
		GoOS:                            runtime.GOOS,
		GoArch:                          runtime.GOARCH,
		CPUs:                            runtime.NumCPU(),
		GoVersion:                       runtime.Version(),
		First:                           res.first,
		Second:                          res.second,
		ChangedFiles:                    res.changedFiles,
		RepositoryBytesAfterFirst:       res.repositoryBytesAfterFirst,
		RepositoryBytesAfterSecond:      res.repositoryBytesAfterSecond,
		RepositoryBytesAfterMaintenance: res.repositoryBytesAfterMaintenance,
		RetentionDeleted:                res.retentionDeleted,
		RetentionKept:                   res.retentionKept,
		MaintenanceReclaimedBytes:       res.maintenanceReclaimed,
		RestoredFiles:                   res.restoredFiles,
		RestoredBytes:                   res.restoredBytes,
		Phases:                          epicWPhases,
		PeakRSSBytes:                    peakRSSBytes(),
	})
	if err != nil {
		t.Fatalf("encoding the record: %v", err)
	}

	epicWPhases = nil
	epicWWorkloadsDone++

	t.Logf("W24_RECORD %s", line)

	path := os.Getenv("RETND_W24_RECORD")
	if path == "" {
		return
	}

	out, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("opening %s: %v", path, err)
	}

	if _, err := out.Write(append(line, '\n')); err != nil {
		t.Fatalf("appending to %s: %v", path, err)
	}

	if err := out.Close(); err != nil {
		t.Fatalf("closing %s: %v", path, err)
	}
}

func TestTheEpicWFullTableIsTheDocumentedOne(t *testing.T) {
	var names []string

	for _, w := range epicWWorkloads() {
		names = append(names, w.name)
	}

	if want := append(slices.Clone(epicWFullNames), "wide-3m"); !slices.Equal(names, want) {
		t.Errorf("the full table runs %v; the documented names are %v", names, want)
	}
}
