package service

import (
	"context"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
)

type ReadEstimateInput struct {
	SetBytes               int64
	Cadence                time.Duration
	PollInterval           time.Duration
	MaxReadRate            int64
	ReadBudgetPerDay       *int64
	ObservedBytesPerSecond int64
}

type ReadEstimate struct {
	Priority                      string
	BytesPerDay                   int64
	BytesPerDayIsUpperBound       bool
	MostBytesPerDay               int64
	LongestUndetected             time.Duration
	LongestUndetectedIsLowerBound bool
	MetadataChangeFoundWithin     time.Duration
}

const (
	defaultBudgetFactor = 1.5
	secondsPerDay       = 86400
)

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func EstimateReads(priority string, in ReadEstimateInput) ReadEstimate {
	out := ReadEstimate{Priority: priority, MetadataChangeFoundWithin: in.PollInterval}
	size := float64(in.SetBytes)
	if priority == config.PriorityIntegrity {
		return estimateIntegrity(out, in, size)
	}
	return estimateDriveLife(out, in, size)
}

func estimateDriveLife(out ReadEstimate, in ReadEstimateInput, size float64) ReadEstimate {
	cadence := effectiveScrubCadence(in.Cadence)
	due := size * float64(24*time.Hour) / float64(cadence)
	most := due * defaultBudgetFactor
	if in.ReadBudgetPerDay != nil {
		most = float64(*in.ReadBudgetPerDay)
	}
	if in.MaxReadRate > 0 {
		if ceiling := float64(in.MaxReadRate) * secondsPerDay; most == 0 || ceiling < most {
			most = ceiling
		}
	}
	perDay := due
	if most > 0 && perDay > most {
		perDay = most
	}
	coverage := cadence
	if perDay < due {
		coverage = seconds(size / perDay * secondsPerDay)
	}
	out.BytesPerDay = int64(perDay)
	out.MostBytesPerDay = int64(most)
	if in.SetBytes <= 0 {
		out.MostBytesPerDay = 0
	}
	out.LongestUndetected = coverage + in.PollInterval
	return out
}

func estimateIntegrity(out ReadEstimate, in ReadEstimateInput, size float64) ReadEstimate {
	rate := in.MaxReadRate
	if rate <= 0 {
		rate = in.ObservedBytesPerSecond
	}
	if in.MaxReadRate > 0 {
		out.MostBytesPerDay = in.MaxReadRate * secondsPerDay
	}
	if rate > 0 {
		period := in.PollInterval + seconds(size/float64(rate))
		out.LongestUndetected = period
		if period > 0 {
			out.BytesPerDay = int64(size * float64(24*time.Hour) / float64(period))
		}
		return out
	}
	out.LongestUndetected = in.PollInterval
	out.LongestUndetectedIsLowerBound = true
	out.BytesPerDayIsUpperBound = true
	if in.PollInterval > 0 {
		out.BytesPerDay = int64(size * float64(24*time.Hour) / float64(in.PollInterval))
	}
	return out
}

type AssuranceReadByOp struct {
	Op    string
	Bytes int64
}

type AssuranceReadsSet struct {
	BackupSetID string
	Priority    string
	LocalBytes  int64
	CoverageAge *time.Duration
}

type AssuranceReads struct {
	GeneratedAt         time.Time
	Since               time.Time
	BytesToday          []AssuranceReadByOp
	ReadBudgetPerDay    int64
	ReadBudgetRemaining *int64
	ReadRateLimit       int64
	PollInterval        time.Duration
	ScrubCadence        time.Duration
	LocalBytes          int64
	LastFullCoverageAt  *time.Time
	Sets                []AssuranceReadsSet
	Modes               []ReadEstimate
}

type localCopySizes interface {
	LocalCopyBytesBySet(ctx context.Context) (map[model.BackupSetID]int64, error)
}

func (b *BackupService) AssuranceReads(ctx context.Context, setID string) (AssuranceReads, error) {
	inner := b.state.Load().inner
	cfg := inner.Config
	out := AssuranceReads{
		GeneratedAt:  assuranceNow().UTC(),
		PollInterval: cfg.PollInterval.Duration(),
		ScrubCadence: effectiveScrubCadence(cfg.Assurance.Scrub.Cadence.Duration()),
		BytesToday:   []AssuranceReadByOp{},
		Sets:         []AssuranceReadsSet{},
	}
	if setID != "" {
		if _, err := lookupConfiguredBackupSet(cfg, setID); err != nil {
			return AssuranceReads{}, err
		}
	}
	uncovered := false
	var sizes map[model.BackupSetID]int64
	if j, ok := inner.Journal.(localCopySizes); ok {
		var err error
		if sizes, err = j.LocalCopyBytesBySet(ctx); err != nil {
			return AssuranceReads{}, fmt.Errorf("service: reading the size of the local copies: %w", err)
		}
	}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			id := src.Name + "/" + bs.Name
			if bs.Disabled || (setID != "" && id != setID) {
				continue
			}
			n := sizes[bs.ID]
			set := AssuranceReadsSet{BackupSetID: id, Priority: bs.Assurance.Priority, LocalBytes: n}
			if oldest, ok := inner.Journal.(interface {
				OldestContentVerifiedAt(context.Context, model.BackupSetID) (time.Time, bool, error)
			}); ok && n > 0 {
				at, found, err := oldest.OldestContentVerifiedAt(ctx, bs.ID)
				if err != nil {
					return AssuranceReads{}, fmt.Errorf("service: reading when %s was last verified: %w", id, err)
				}
				if found && !at.IsZero() {
					age := out.GeneratedAt.Sub(at)
					set.CoverageAge = &age
					if out.LastFullCoverageAt == nil || at.Before(*out.LastFullCoverageAt) {
						covered := at
						out.LastFullCoverageAt = &covered
					}
				} else {
					uncovered = true
				}
			}
			out.Sets = append(out.Sets, set)
			out.LocalBytes += n
		}
	}
	if uncovered {
		out.LastFullCoverageAt = nil
	}
	out.ReadRateLimit = cfg.ScrubMaxReadRate()
	var writtenRate int64
	if cfg.Assurance.Scrub.MaxReadRate != nil {
		writtenRate = *cfg.Assurance.Scrub.MaxReadRate
	}
	if inner.Reads != nil {
		totals, since := inner.Reads.Today()
		out.Since = since
		for _, op := range localread.Sorted(totals) {
			out.BytesToday = append(out.BytesToday, AssuranceReadByOp{Op: string(op), Bytes: totals[op]})
		}
	}
	var written *int64
	if cfg.Assurance.ReadBudgetPerDayWritten {
		perDay := cfg.Assurance.ReadBudgetPerDay
		written = &perDay
		out.ReadBudgetPerDay = perDay
	}
	if reading, ok := inner.ScrubBudgetReading(ctx); ok {
		out.ReadBudgetPerDay = reading.LimitBytesPerDay
		remaining := reading.RemainingBytes
		out.ReadBudgetRemaining = &remaining
	}
	in := ReadEstimateInput{
		SetBytes: out.LocalBytes, Cadence: out.ScrubCadence, PollInterval: out.PollInterval,
		MaxReadRate: writtenRate, ReadBudgetPerDay: written,
	}
	for _, p := range config.Priorities {
		out.Modes = append(out.Modes, EstimateReads(p, in))
	}
	return out, nil
}
