package service

import (
	"time"

	"github.com/retnd/retnd/core/internal/config"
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
