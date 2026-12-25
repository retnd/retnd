package drives

import (
	"math"
	"testing"
	"time"
)

const tb = 1e12

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func dailySamples(base float64, weekly []float64) []Sample {
	samples := []Sample{{At: epoch, WrittenBytes: uint64(base)}}
	written := base
	for w, bytes := range weekly {
		for d := 1; d <= 7; d++ {
			at := epoch.Add(time.Duration(w*7+d) * 24 * time.Hour)
			samples = append(samples, Sample{At: at, WrittenBytes: uint64(written + bytes*float64(d)/7)})
		}
		written += bytes
	}
	return samples
}

func near(t *testing.T, label string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: nil, want %v", label, want)
	}
	if math.Abs(*got-want) > tol {
		t.Fatalf("%s: got %v, want %v", label, *got, want)
	}
}

func TestEstimateFourWeeksByHand(t *testing.T) {
	samples := dailySamples(100*tb, []float64{10 * tb, 20 * tb, 10 * tb, 20 * tb})
	e := EstimateYears(samples, uint64(6000*tb))
	if e.Basis != BasisWeekly || e.FullWeeks != 4 || e.Reason != "" {
		t.Fatalf("%+v", e)
	}
	near(t, "mean years", e.YearsMean, 7.461556, 1e-4)
	near(t, "sd years", e.YearsSD, 2.871954, 1e-4)
	if math.Abs(e.WeeklyMeanBytes-15*tb) > 1e6 {
		t.Fatalf("weekly mean: %v", e.WeeklyMeanBytes)
	}
}

func TestEstimateSteadyWritesHaveNoDeviation(t *testing.T) {
	samples := dailySamples(0, []float64{7 * tb, 7 * tb, 7 * tb, 7 * tb, 7 * tb})
	e := EstimateYears(samples, uint64(700*tb))
	near(t, "mean years", e.YearsMean, (700-35)/(7*365.25/7), 1e-6)
	near(t, "sd years", e.YearsSD, 0, 1e-6)
}

func TestEstimateNoWritesGivesNoYears(t *testing.T) {
	samples := dailySamples(50*tb, []float64{0, 0, 0, 0, 0})
	e := EstimateYears(samples, uint64(600*tb))
	if e.YearsMean != nil || e.Reason != ReasonNoWrites {
		t.Fatalf("%+v", e)
	}
}

func TestEstimateUnderFourWeeksUsesLifetimeAverageAndNoDeviation(t *testing.T) {
	hours := uint64(8766)
	samples := dailySamples(99*tb, []float64{1 * tb})
	samples[len(samples)-1].PowerOnHours = &hours
	e := EstimateYears(samples, uint64(600*tb))
	if e.Basis != BasisLifetime || e.YearsSD != nil || e.FullWeeks != 1 {
		t.Fatalf("%+v", e)
	}
	near(t, "mean years", e.YearsMean, 5, 1e-9)
}

func TestEstimateOneWeekWithoutPowerOnHoursSaysNotEnoughData(t *testing.T) {
	samples := dailySamples(100*tb, []float64{1 * tb})
	e := EstimateYears(samples, uint64(600*tb))
	if e.YearsMean != nil || e.Reason != ReasonNotEnoughData {
		t.Fatalf("%+v", e)
	}
}

func TestEstimateCounterResetStartsANewSeries(t *testing.T) {
	old := dailySamples(400*tb, []float64{50 * tb, 50 * tb, 50 * tb})
	replacement := dailySamples(0, []float64{7 * tb, 7 * tb, 7 * tb, 7 * tb})
	shift := old[len(old)-1].At.Add(24 * time.Hour).Sub(replacement[0].At)
	for i := range replacement {
		replacement[i].At = replacement[i].At.Add(shift)
	}
	e := EstimateYears(append(old, replacement...), uint64(700*tb))
	if e.Basis != BasisWeekly || e.FullWeeks != 4 {
		t.Fatalf("%+v", e)
	}
	near(t, "mean years", e.YearsMean, (700-28)/(7*365.25/7), 1e-6)
}

func TestEstimatePastRatingIsZeroYears(t *testing.T) {
	samples := dailySamples(590*tb, []float64{5 * tb, 5 * tb, 5 * tb, 5 * tb})
	e := EstimateYears(samples, uint64(600*tb))
	if e.Reason != ReasonPastRating {
		t.Fatalf("%+v", e)
	}
	near(t, "years", e.YearsMean, 0, 0)
}

func TestEstimateWithoutRatingOrSamples(t *testing.T) {
	if e := EstimateYears(dailySamples(0, []float64{1 * tb, 1 * tb, 1 * tb, 1 * tb}), 0); e.Reason != ReasonNoRating || e.YearsMean != nil {
		t.Fatalf("%+v", e)
	}
	if e := EstimateYears(nil, uint64(600*tb)); e.Reason != ReasonNotEnoughData {
		t.Fatalf("%+v", e)
	}
}

func TestEstimateInterpolatesAcrossAMissedDay(t *testing.T) {
	full := dailySamples(0, []float64{7 * tb, 7 * tb, 7 * tb, 7 * tb})
	gappy := append([]Sample(nil), full[:10]...)
	gappy = append(gappy, full[12:]...)
	a := EstimateYears(full, uint64(700*tb))
	b := EstimateYears(gappy, uint64(700*tb))
	near(t, "years with a missed day", b.YearsMean, *a.YearsMean, 1e-6)
}
