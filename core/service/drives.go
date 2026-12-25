package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/drives"
)

const (
	driveSampleEvery = time.Minute
	sysfsRoot        = "/sys"
	mountInfoPath    = "/proc/self/mountinfo"
	diskstatsPath    = "/proc/diskstats"
)

type driveHolder struct {
	mu  sync.Mutex
	mon *drives.Monitor
}

func (b *BackupService) driveMonitor() *drives.Monitor {
	b.drives.mu.Lock()
	defer b.drives.mu.Unlock()
	if b.drives.mon == nil {
		table, _ := drives.EmbeddedTable()
		attributedFrom := time.Now()
		b.drives.mon = &drives.Monitor{
			Store:     b.journal,
			Table:     table,
			Locate:    drives.LocateOnThisHost(sysfsRoot, mountInfoPath),
			Diskstats: drives.DiskstatsOnThisHost(diskstatsPath),
			Now:       time.Now,
			Retnd: func() drives.Attributed {
				a := b.state.Load().inner.Reads.Attributed()
				since := a.Since
				if since.Before(attributedFrom) {
					since = attributedFrom
				}
				return drives.Attributed{Since: since, Read: a.Read, Written: a.Written}
			},
			SetPaths: b.driveSetPaths,
		}
	}
	return b.drives.mon
}

func driveSettings(devices []config.DriveDevice) []drives.Setting {
	out := make([]drives.Setting, 0, len(devices))
	for _, d := range devices {
		out = append(out, drives.Setting{Path: d.Path, Type: d.Type, RatedTBW: d.RatedTBW})
	}
	return out
}

func (b *BackupService) configureDriveSources() (*drives.Monitor, []drives.Setting, time.Duration, bool) {
	cfg := b.state.Load().inner.Config.Drives
	if !cfg.Enabled {
		return nil, nil, 0, false
	}
	mon := b.driveMonitor()
	b.state.Load().inner.Reads.Attribute(mon.KeyFor)
	var sources []drives.Source
	reader := "none"
	if bin, ok := drives.FindSmartctl(cfg.Smartctl, exec.LookPath, os.Stat); ok {
		sources = append(sources, drives.SmartctlSource{Binary: bin, Runner: drives.ExecRunner{}, Now: time.Now})
		reader = "smartctl"
	}
	if cfg.ReportFile != "" {
		sources = append(sources, drives.ReportFileSource{Path: cfg.ReportFile, ReadFile: os.ReadFile, Stat: os.Stat})
		if reader == "none" {
			reader = "report_file"
		}
	}
	mon.Configure(sources, reader)
	return mon, driveSettings(cfg.Devices), cfg.ReadEvery, true
}

func (b *BackupService) Drives(ctx context.Context) (apicontract.DrivesResponse, error) {
	mon, settings, every, ok := b.configureDriveSources()
	if !ok {
		return apicontract.DrivesResponse{Drives: []apicontract.Drive{}, Missing: []apicontract.DriveMissing{}}, nil
	}
	return mon.Report(ctx, settings, b.driveSetPaths(), every)
}

func (b *BackupService) driveSetPaths() []drives.SetPath {
	sets, _ := b.ListBackupSets(context.Background())
	paths := make([]drives.SetPath, 0, len(sets))
	for _, s := range sets {
		if s.LocalPath != "" {
			paths = append(paths, drives.SetPath{BackupSetID: s.ID, Path: s.LocalPath})
		}
	}
	return paths
}

func (b *BackupService) DrivesMetrics(ctx context.Context) string {
	resp, err := b.Drives(ctx)
	if err != nil {
		return ""
	}
	return drives.RenderMetrics(resp)
}

func (b *BackupService) runDriveReads(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			b.logger.Error(context.Background(), "drive-reads-panic", fmt.Errorf("recovered panic: %v", r))
		}
	}()
	lastRead := time.Time{}
	for {
		mon, settings, every, ok := b.configureDriveSources()
		if ok {
			mon.SampleStats()
			if time.Since(lastRead) >= every {
				if err := mon.Read(ctx, settings); err != nil {
					b.logger.Error(ctx, "drive-readings-failed", err)
				}
				lastRead = time.Now()
			}
		}
		timer := time.NewTimer(driveSampleEvery)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
