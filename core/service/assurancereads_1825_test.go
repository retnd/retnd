package service

import (
	"math"
	"testing"
	"time"
)

const (
	estimateSetBytes = int64(678_000_000_000)
	estimateWeek     = 7 * 24 * time.Hour
	estimateDay      = 24 * time.Hour
)

func near(got, want float64) bool { return math.Abs(got-want) <= want*0.001 }

func TestIssue1825_DriveLifeReadsASetOncePerCadenceAndFindsRotWithinIt(t *testing.T) {
	got := EstimateReads("drive_life", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour})
	if !near(float64(got.BytesPerDay), float64(estimateSetBytes)/7) {
		t.Errorf("bytes per day = %d, want a set over its cadence, %d", got.BytesPerDay, estimateSetBytes/7)
	}
	if got.BytesPerDayIsUpperBound {
		t.Error("drive_life is an expected figure, not an upper bound")
	}
	if want := estimateWeek + time.Hour; got.LongestUndetected != want {
		t.Errorf("longest undetected = %s, want the cadence plus one poll interval, %s", got.LongestUndetected, want)
	}
	if got.LongestUndetectedIsLowerBound {
		t.Error("drive_life knows its bound")
	}
	if got.MetadataChangeFoundWithin != time.Hour {
		t.Errorf("a write found within %s, want the poll interval", got.MetadataChangeFoundWithin)
	}
	if want := int64(float64(estimateSetBytes) / 7 * 1.5); !near(float64(got.MostBytesPerDay), float64(want)) {
		t.Errorf("most per day = %d, want the default budget of 1.5 times the due volume, %d", got.MostBytesPerDay, want)
	}
}

func TestIssue1825_AWrittenBudgetBelowWhatIsDueStretchesTheDetectionTime(t *testing.T) {
	budget := int64(50_000_000_000)
	got := EstimateReads("drive_life", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour, ReadBudgetPerDay: &budget})
	if got.BytesPerDay != budget || got.MostBytesPerDay != budget {
		t.Errorf("bytes per day = %d, most = %d, want the budget %d", got.BytesPerDay, got.MostBytesPerDay, budget)
	}
	wantDays := float64(estimateSetBytes) / float64(budget)
	if !near(got.LongestUndetected.Hours(), wantDays*24+1) {
		t.Errorf("longest undetected = %s, want about %.2f days plus a poll interval", got.LongestUndetected, wantDays)
	}
}

func TestIssue1825_ABudgetOfZeroMeansNoBudgetAndReadsWhatIsDue(t *testing.T) {
	zero := int64(0)
	got := EstimateReads("drive_life", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour, ReadBudgetPerDay: &zero})
	if !near(float64(got.BytesPerDay), float64(estimateSetBytes)/7) || got.MostBytesPerDay != 0 {
		t.Errorf("bytes per day = %d, most = %d, want the due volume and no ceiling", got.BytesPerDay, got.MostBytesPerDay)
	}
}

func TestIssue1825_IntegrityWithARateReadsEverythingEachCycleAndSaysHowLongThatTakes(t *testing.T) {
	rate := int64(40_000_000)
	got := EstimateReads("integrity", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour, MaxReadRate: rate})
	readTime := time.Duration(float64(estimateSetBytes) / float64(rate) * float64(time.Second))
	period := time.Hour + readTime
	if want := float64(estimateSetBytes) * float64(estimateDay) / float64(period); !near(float64(got.BytesPerDay), want) {
		t.Errorf("bytes per day = %d, want %.0f (one full read per %s)", got.BytesPerDay, want, period)
	}
	if got.BytesPerDayIsUpperBound {
		t.Error("with a rate written the figure is expected, not an upper bound")
	}
	if !near(float64(got.LongestUndetected), float64(period)) {
		t.Errorf("longest undetected = %s, want one cycle, %s", got.LongestUndetected, period)
	}
	if got.MostBytesPerDay != rate*86400 {
		t.Errorf("most per day = %d, want the rate over a day, %d", got.MostBytesPerDay, rate*86400)
	}
}

func TestIssue1825_IntegrityWithNoRateIsHonestThatItsFiguresAreBounds(t *testing.T) {
	got := EstimateReads("integrity", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour})
	if want := estimateSetBytes * 24; got.BytesPerDay != want || !got.BytesPerDayIsUpperBound {
		t.Errorf("bytes per day = %d upper=%v, want at most one full read per poll interval, %d", got.BytesPerDay, got.BytesPerDayIsUpperBound, want)
	}
	if got.LongestUndetected != time.Hour || !got.LongestUndetectedIsLowerBound {
		t.Errorf("longest undetected = %s lower=%v, want at least one poll interval, said to be a lower bound", got.LongestUndetected, got.LongestUndetectedIsLowerBound)
	}
	if got.MostBytesPerDay != 0 {
		t.Errorf("most per day = %d, want 0 (no ceiling) with no rate", got.MostBytesPerDay)
	}
}

func TestIssue1825_IntegrityWithAMeasuredSpeedPutsARealNumberOnTheReadTime(t *testing.T) {
	got := EstimateReads("integrity", ReadEstimateInput{SetBytes: estimateSetBytes, Cadence: estimateWeek, PollInterval: time.Hour, ObservedBytesPerSecond: 236_000_000})
	readTime := time.Duration(float64(estimateSetBytes) / 236e6 * float64(time.Second))
	if !near(float64(got.LongestUndetected), float64(time.Hour+readTime)) || got.LongestUndetectedIsLowerBound || got.BytesPerDayIsUpperBound {
		t.Errorf("got %+v, want one measured cycle, %s, with no bound caveats", got, time.Hour+readTime)
	}
}

func TestIssue1825_AnEmptyDeploymentEstimatesZeroAndDoesNotDivideByZero(t *testing.T) {
	for _, p := range []string{"drive_life", "integrity"} {
		got := EstimateReads(p, ReadEstimateInput{Cadence: estimateWeek, PollInterval: time.Hour})
		if got.BytesPerDay != 0 {
			t.Errorf("%s with nothing to read = %+v", p, got)
		}
	}
	if got := EstimateReads("drive_life", ReadEstimateInput{SetBytes: 1, PollInterval: time.Hour}); got.BytesPerDay < 0 {
		t.Errorf("a zero cadence gave %+v", got)
	}
}
