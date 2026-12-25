package drives

import (
	"math"
	"sort"
	"time"
)

const (
	weeksPerYear = 365.25 / 7
	hoursPerYear = 365.25 * 24
	minFullWeeks = 4
	week         = 7 * 24 * time.Hour
)

type Basis string

const (
	BasisWeekly   Basis = "weekly"
	BasisLifetime Basis = "lifetime_average"
)

const (
	ReasonNoRating      = "no_rating"
	ReasonNoWrites      = "no_writes"
	ReasonPastRating    = "past_rating"
	ReasonNotEnoughData = "not_enough_data"
)

type Sample struct {
	At           time.Time
	WrittenBytes uint64
	PowerOnHours *uint64
}

type Estimate struct {
	YearsMean       *float64
	YearsSD         *float64
	Basis           Basis
	FullWeeks       int
	WeeklyMeanBytes float64
	Reason          string
}

func EstimateYears(samples []Sample, ratedBytes uint64) Estimate {
	series := currentSeries(samples)
	if len(series) == 0 {
		return Estimate{Reason: ReasonNotEnoughData}
	}
	latest := series[len(series)-1]
	if ratedBytes == 0 {
		return Estimate{Reason: ReasonNoRating}
	}
	if latest.WrittenBytes >= ratedBytes {
		zero := 0.0
		return Estimate{YearsMean: &zero, Reason: ReasonPastRating}
	}
	remaining := float64(ratedBytes - latest.WrittenBytes)

	fullWeeks := int(latest.At.Sub(series[0].At) / week)
	if fullWeeks >= minFullWeeks {
		weekly := weeklyWrites(series, fullWeeks)
		mean, sd := meanSD(weekly)
		if mean <= 0 {
			return Estimate{Basis: BasisWeekly, FullWeeks: fullWeeks, Reason: ReasonNoWrites}
		}
		years := remaining / (mean * weeksPerYear)
		spread := years * sd / mean
		return Estimate{YearsMean: &years, YearsSD: &spread, Basis: BasisWeekly, FullWeeks: fullWeeks, WeeklyMeanBytes: mean}
	}

	if latest.PowerOnHours == nil || *latest.PowerOnHours == 0 {
		return Estimate{Basis: BasisLifetime, FullWeeks: fullWeeks, Reason: ReasonNotEnoughData}
	}
	if latest.WrittenBytes == 0 {
		return Estimate{Basis: BasisLifetime, FullWeeks: fullWeeks, Reason: ReasonNoWrites}
	}
	perYear := float64(latest.WrittenBytes) / (float64(*latest.PowerOnHours) / hoursPerYear)
	years := remaining / perYear
	return Estimate{YearsMean: &years, Basis: BasisLifetime, FullWeeks: fullWeeks, WeeklyMeanBytes: perYear / weeksPerYear}
}

func currentSeries(samples []Sample) []Sample {
	sorted := append([]Sample(nil), samples...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	start := 0
	for i := 1; i < len(sorted); i++ {
		if sorted[i].WrittenBytes < sorted[i-1].WrittenBytes {
			start = i
		}
	}
	return sorted[start:]
}

func weeklyWrites(series []Sample, fullWeeks int) []float64 {
	latest := series[len(series)-1].At
	out := make([]float64, 0, fullWeeks)
	for k := 0; k < fullWeeks; k++ {
		end := latest.Add(-time.Duration(k) * week)
		out = append(out, cumulativeAt(series, end)-cumulativeAt(series, end.Add(-week)))
	}
	return out
}

func cumulativeAt(series []Sample, at time.Time) float64 {
	if !at.After(series[0].At) {
		return float64(series[0].WrittenBytes)
	}
	for i := 1; i < len(series); i++ {
		if at.After(series[i].At) {
			continue
		}
		a, b := series[i-1], series[i]
		span := b.At.Sub(a.At)
		if span <= 0 {
			return float64(b.WrittenBytes)
		}
		frac := float64(at.Sub(a.At)) / float64(span)
		return float64(a.WrittenBytes) + frac*(float64(b.WrittenBytes)-float64(a.WrittenBytes))
	}
	return float64(series[len(series)-1].WrittenBytes)
}

func meanSD(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	if len(values) < 2 {
		return mean, 0
	}
	var squares float64
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	return mean, math.Sqrt(squares / float64(len(values)-1))
}
