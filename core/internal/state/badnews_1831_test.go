package state

import (
	"reflect"
	"testing"
	"time"
)

func at(h int) *time.Time {
	t := time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC)
	return &t
}

func local(a Assurance) []Placement { return []Placement{{Medium: MediumLocal, Assurance: a}} }

func TestIssue1831_NewBadNewsFromAnyCheckOfACopyIsToldApartFromGoodNews(t *testing.T) {
	scrubFailed := func(h int) Assurance {
		return Assurance{AssuranceState: AssuranceFailed, LastFailureAt: at(h), ConsecutiveFailures: 1}
	}
	scrubCouldNot := func(h int) Assurance {
		return Assurance{AssuranceState: AssuranceCouldNotComplete, LastFailureAt: at(h), ConsecutiveFailures: 1}
	}
	scrubPassedAfterFailure := Assurance{AssuranceState: AssurancePassed, LastFailureAt: at(1), LastCheckedAt: at(5)}
	recovery := func(state string, tested, next int) Assurance {
		return Assurance{AssuranceState: AssurancePassed, RecoveryState: state, RecoveryTestedAt: at(tested), RecoveryNextDueAt: at(next)}
	}
	rows := []struct {
		name          string
		before, after []Placement
		news          bool
	}{
		{"scrub: nothing to failed", local(Assurance{}), local(scrubFailed(2)), true},
		{"scrub: nothing to could not complete", local(Assurance{}), local(scrubCouldNot(2)), true},
		{"scrub: passed to failed", local(Assurance{AssuranceState: AssurancePassed}), local(scrubFailed(2)), true},
		{"scrub: failed to failed again", local(scrubFailed(1)), local(scrubFailed(2)), true},
		{"scrub: failed to could not complete", local(scrubFailed(1)), local(scrubCouldNot(2)), true},
		{"scrub: starts failed and stays so", local(scrubFailed(1)), local(scrubFailed(1)), false},
		{"scrub: failed to passed", local(scrubFailed(1)), local(scrubPassedAfterFailure), false},
		{"scrub: nothing to passed", local(Assurance{}), local(Assurance{AssuranceState: AssurancePassed, LastCheckedAt: at(3)}), false},
		{"scrub: requires restore is no news about the bytes", local(Assurance{}), local(Assurance{AssuranceState: AssuranceRequiresRestore}), false},
		{"recovery: nothing to failed", local(Assurance{}), local(recovery(RecoveryFailed, 2, 9)), true},
		{"recovery: passed to failed", local(recovery(RecoveryPassed, 1, 8)), local(recovery(RecoveryFailed, 2, 9)), true},
		{"recovery: passed to could not complete", local(recovery(RecoveryPassed, 1, 8)), local(recovery(RecoveryCouldNotComplete, 1, 9)), true},
		{"recovery: failed to could not complete", local(recovery(RecoveryFailed, 1, 8)), local(recovery(RecoveryCouldNotComplete, 1, 9)), true},
		{"recovery: could not complete again", local(recovery(RecoveryCouldNotComplete, 1, 8)), local(recovery(RecoveryCouldNotComplete, 1, 9)), true},
		{"recovery: starts failed and stays so", local(recovery(RecoveryFailed, 1, 8)), local(recovery(RecoveryFailed, 1, 8)), false},
		{"recovery: failed to passed", local(recovery(RecoveryFailed, 1, 8)), local(recovery(RecoveryPassed, 2, 9)), false},
		{"recovery: nothing to passed", local(Assurance{}), local(recovery(RecoveryPassed, 2, 9)), false},
		{"recovery: refused for cost is no news about the bytes", local(Assurance{}), local(recovery(RecoveryRefusedForCost, 2, 9)), false},
		{"a copy on another medium turns bad", local(Assurance{}), []Placement{{Medium: MediumLocal}, {Medium: "offsite", Assurance: scrubFailed(2)}}, true},
		{"a bad copy on another medium that was already bad", []Placement{{Medium: "offsite", Assurance: scrubFailed(2)}}, []Placement{{Medium: "offsite", Assurance: scrubFailed(2)}}, false},
		{"a scrub fails after a recovery test failed", local(recovery(RecoveryFailed, 1, 8)), local(Assurance{RecoveryState: RecoveryFailed, RecoveryTestedAt: at(1), RecoveryNextDueAt: at(8), LastFailureAt: at(3), AssuranceState: AssuranceFailed}), true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if got := BadNewsSince(row.before, row.after); got != row.news {
				t.Errorf("BadNewsSince = %v, want %v", got, row.news)
			}
		})
	}
}

func TestIssue1831_EveryAssuranceColumnIsDecidedForBadNews(t *testing.T) {
	reads := map[string]bool{
		"AssuranceState": true, "LastFailureAt": true, "RecoveryState": true, "RecoveryTestedAt": true, "RecoveryNextDueAt": true,
		"NextDueAt": false, "LastCheckedAt": false, "LastCheckedClass": false, "ContentVerifiedAt": false,
		"LastFailureReason": false, "ConsecutiveFailures": false, "LastBytesRead": false, "LastDurationMS": false,
		"ScrubLeaseUntil": false, "ScrubLeaseHolder": false, "RecoveryFailureReason": false,
		"RecoveryValidatorID": false, "RecoveryValidatorHash": false, "RecoveryDigestMatched": false,
		"RecoveryTermination": false, "RecoveryOutputTruncated": false, "RecoveryCleanupState": false,
		"RecoveryBytesRead": false, "RecoveryDurationMS": false,
	}
	bad := Assurance{AssuranceState: AssuranceFailed, LastFailureAt: at(1), RecoveryState: RecoveryFailed, RecoveryTestedAt: at(1), RecoveryNextDueAt: at(8)}
	typ := reflect.TypeOf(Assurance{})
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		read, decided := reads[name]
		if !decided {
			t.Errorf("%s: nobody has decided whether a change of it can be news about a copy, add it to the table", name)
			continue
		}
		if read {
			continue
		}
		for label, start := range map[string]Assurance{"clean": {}, "bad": bad} {
			changed := start
			field := reflect.ValueOf(&changed).Elem().Field(i)
			switch field.Kind() {
			case reflect.String:
				field.SetString("changed")
			case reflect.Int, reflect.Int64:
				field.SetInt(7)
			case reflect.Bool:
				field.SetBool(true)
			case reflect.Pointer:
				field.Set(reflect.New(field.Type().Elem()))
			}
			if BadNewsSince(local(start), local(changed)) {
				t.Errorf("%s: a change of it from a %s start is read as bad news, but the table says it is not read", name, label)
			}
		}
	}
	for name := range reads {
		if _, ok := typ.FieldByName(name); !ok {
			t.Errorf("%s is in the table but is not a column any more", name)
		}
	}
}
