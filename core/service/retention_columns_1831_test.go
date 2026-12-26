package service

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

var timeType = reflect.TypeOf(time.Time{})

func columnsOf(v reflect.Value, path string, visit func(path string)) {
	switch {
	case v.Type() == timeType:
		visit(path)
	case v.Kind() == reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			columnsOf(v.Field(i), path+"."+v.Type().Field(i).Name, visit)
		}
	case v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct && v.Elem().Type() != timeType:
		columnsOf(v.Elem(), path, visit)
	case v.Kind() == reflect.Slice:
	default:
		visit(path)
	}
}

func bump(t *testing.T, v reflect.Value, path string) {
	t.Helper()
	switch {
	case v.Type() == timeType:
		v.Set(reflect.ValueOf(v.Interface().(time.Time).Add(time.Hour)))
	case v.Kind() == reflect.String:
		v.SetString(v.String() + "x")
	case v.Kind() == reflect.Int, v.Kind() == reflect.Int64, v.Kind() == reflect.Int32:
		v.SetInt(v.Int() + 1)
	case v.Kind() == reflect.Bool:
		v.SetBool(!v.Bool())
	case v.Kind() == reflect.Pointer && v.IsNil():
		v.Set(reflect.New(v.Type().Elem()))
		if k := v.Elem().Kind(); k != reflect.Struct || v.Elem().Type() == timeType {
			bump(t, v.Elem(), path)
		}
	case v.Kind() == reflect.Pointer:
		bump(t, v.Elem(), path)
	default:
		t.Fatalf("%s: the test does not know how to change a %s, teach it and decide", path, v.Type())
	}
}

func journalRow() state.Record {
	id, _ := model.NewArtifactID(model.BackupSetID{Source: "production", Set: "postgres-primary"}, "new.dump")
	return state.Record{
		Artifact:   id,
		Transfer:   &state.TransferResult{},
		Placements: []state.Placement{{}},
	}
}

func atPath(rec *state.Record, path string, apply func(reflect.Value)) {
	root := reflect.ValueOf(rec).Elem()
	columnsOf(root, "Record", func(p string) {
		if p == path {
			apply(walkTo(root, "Record", p))
		}
	})
	placement := reflect.ValueOf(&rec.Placements[0]).Elem()
	columnsOf(placement, "Placement", func(p string) {
		if p == path {
			apply(walkTo(placement, "Placement", p))
		}
	})
}

func walkTo(v reflect.Value, prefix, path string) reflect.Value {
	var found reflect.Value
	var rec func(v reflect.Value, p string)
	rec = func(v reflect.Value, p string) {
		if p == path {
			found = v
			return
		}
		switch {
		case v.Type() == timeType:
		case v.Kind() == reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				rec(v.Field(i), p+"."+v.Type().Field(i).Name)
			}
		case v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct && v.Elem().Type() != timeType:
			rec(v.Elem(), p)
		}
	}
	rec(v, prefix)
	return found
}

func TestIssue1831_EveryJournalColumnIsDecidedForTheStalenessCheck(t *testing.T) {
	stops := map[string]bool{
		"Placement.Assurance.AssuranceState":          false,
		"Placement.Assurance.ConsecutiveFailures":     false,
		"Placement.Assurance.ContentVerifiedAt":       false,
		"Placement.Assurance.LastBytesRead":           false,
		"Placement.Assurance.LastCheckedAt":           false,
		"Placement.Assurance.LastCheckedClass":        false,
		"Placement.Assurance.LastDurationMS":          false,
		"Placement.Assurance.LastFailureAt":           true,
		"Placement.Assurance.LastFailureReason":       false,
		"Placement.Assurance.NextDueAt":               false,
		"Placement.Assurance.RecoveryBytesRead":       false,
		"Placement.Assurance.RecoveryCleanupState":    false,
		"Placement.Assurance.RecoveryDigestMatched":   false,
		"Placement.Assurance.RecoveryDurationMS":      false,
		"Placement.Assurance.RecoveryFailureReason":   false,
		"Placement.Assurance.RecoveryNextDueAt":       false,
		"Placement.Assurance.RecoveryOutputTruncated": false,
		"Placement.Assurance.RecoveryState":           false,
		"Placement.Assurance.RecoveryTermination":     false,
		"Placement.Assurance.RecoveryTestedAt":        false,
		"Placement.Assurance.RecoveryValidatorHash":   false,
		"Placement.Assurance.RecoveryValidatorID":     false,
		"Placement.Assurance.ScrubLeaseHolder":        false,
		"Placement.Assurance.ScrubLeaseUntil":         false,
		"Placement.CreatedAt":                         true,
		"Placement.Hash":                              true,
		"Placement.HashAlg":                           true,
		"Placement.ID":                                true,
		"Placement.Location":                          true,
		"Placement.Medium":                            true,
		"Placement.Size":                              true,
		"Placement.Status":                            true,
		"Placement.UpdatedAt":                         false,
		"Placement.VerificationClass":                 false,
		"Placement.VerifiedAt":                        false,
		"Record.Artifact.Name":                        true,
		"Record.Artifact.Set.Set":                     true,
		"Record.Artifact.Set.Source":                  true,
		"Record.DiscoveredAt":                         true,
		"Record.LastError":                            true,
		"Record.LocalHash":                            true,
		"Record.LocalHashAlg":                         true,
		"Record.LocalPath":                            true,
		"Record.NextRetryAt":                          true,
		"Record.Remote.BackendID":                     true,
		"Record.Remote.Hash":                          true,
		"Record.Remote.HashAlg":                       true,
		"Record.Remote.ModTime":                       true,
		"Record.DeletedByRetention":                   true,
		"Record.Remote.Size":                          true,
		"Record.RemoteDeleteError":                    true,
		"Record.RemoteDeletedAt":                      true,
		"Record.RemotePath":                           true,
		"Record.RetentionExpiresAt":                   true,
		"Record.RetentionTier":                        true,
		"Record.RetryCount":                           true,
		"Record.State":                                true,
		"Record.Transfer.BytesTransferred":            true,
		"Record.Transfer.Checksummed":                 true,
		"Record.UpdatedAt":                            true,
		"Record.ValidationDetail":                     true,
		"Record.ValidationPassed":                     true,
	}
	var paths []string
	base := journalRow()
	columnsOf(reflect.ValueOf(&base).Elem(), "Record", func(p string) { paths = append(paths, p) })
	columnsOf(reflect.ValueOf(&base.Placements[0]).Elem(), "Placement", func(p string) { paths = append(paths, p) })
	sort.Strings(paths)
	for _, path := range paths {
		want, decided := stops[path]
		if !decided {
			t.Errorf("%s: nobody has decided whether a change of it during the read must stop the apply, add it to the table", path)
			continue
		}
		changed := journalRow()
		atPath(&changed, path, func(v reflect.Value) { bump(t, v, path) })
		got := decidingChanged([]state.Record{journalRow()}, []state.Record{changed})
		if got != want {
			t.Errorf("%s: a change of it during the read stops the apply = %v, want %v", path, got, want)
		}
	}
	for path := range stops {
		found := false
		for _, p := range paths {
			found = found || p == path
		}
		if !found {
			t.Errorf("%s is in the table but is not a column any more", path)
		}
	}
}
