package config

import "testing"

// TestRecommendedRetentionIsTheAdditionalSevenFiveTwelve_1699 holds the
// offered chain to what D13 says and to what Validate accepts, so a form
// that writes it out never meets a refusal.
func TestRecommendedRetentionIsTheAdditionalSevenFiveTwelve_1699(t *testing.T) {
	tiers := RecommendedRetentionTiers()
	if len(tiers) != 3 || tiers[0].Keep != 7 || tiers[1].Keep != 5 || tiers[2].Keep != 12 {
		t.Fatalf("recommended chain = %+v, want daily 7, weekly 5, monthly 12", tiers)
	}
	if RecommendedRetentionSelection != RetentionSelectionAdditional {
		t.Fatalf("recommended selection = %q", RecommendedRetentionSelection)
	}
	r := Retention{Selection: RecommendedRetentionSelection, Tiers: tiers}
	if err := ValidateRetention(&r); err != nil {
		t.Fatalf("the recommended chain does not validate: %v", err)
	}
	// A fresh slice each time, so a caller editing one cannot change the next.
	tiers[0].Keep = 1
	if RecommendedRetentionTiers()[0].Keep != 7 {
		t.Fatal("RecommendedRetentionTiers shares its backing array")
	}
}
