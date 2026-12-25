package drives

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

var documentedDriveFamilyCount = regexp.MustCompile("(\\d+)\\s+`retnd_drive_\\*`\\s+families")

func TestDeploymentDocNamesTheDriveFamilyCountAFullyReportingDriveRenders_1615(t *testing.T) {
	i := func(v int64) *int64 { return &v }
	f := func(v float64) *float64 { return &v }
	readAt := "2026-12-25T00:00:00Z"
	resp := apicontract.DrivesResponse{Enabled: true, Reader: "smartctl", ReadAt: &readAt, Drives: []apicontract.Drive{{
		ID: "nvme0", Model: "m", Kind: "ssd", Health: "passed",
		ReadBytes: i(1), WrittenBytes: i(1), ReadOps: i(1), WriteOps: i(1), WearUsed: i(1), TemperatureC: i(1),
		PowerOnDays: f(1), RatingTbw: f(1), RetndReadBytes: i(1), RetndWrittenBytes: i(1),
		YearsLeft: &apicontract.DriveYearsLeft{Basis: "b", Mean: 1, Sd: f(1)},
		Workload:  &apicontract.DriveWorkload{TbPerYear: f(1), RatedTbPerYear: f(1)},
		Rates:     &apicontract.DriveRates{ReadBps: 1, WriteBps: 1, ReadOpsPs: 1, WriteOpsPs: 1, RetndReadBps: f(1), RetndWriteBps: f(1)},
		Warnings:  []apicontract.DriveWarning{{Code: "w"}},
	}}}

	families := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^# TYPE (retnd_drive_[a-z_]+)").FindAllStringSubmatch(RenderMetrics(resp), -1) {
		families[m[1]] = true
	}

	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "deployment.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := documentedDriveFamilyCount.FindSubmatch(doc)
	if m == nil {
		t.Fatal("docs/deployment.md no longer says how many retnd_drive_* families a scrape can carry")
	}
	documented, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if documented != len(families) {
		t.Errorf("docs/deployment.md says %d retnd_drive_* families, and a drive that reports everything renders %d", documented, len(families))
	}
}
