package placement_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
)

func TestTheRetireRefusalNamesTheDryRun_1515(t *testing.T) {
	j := newKeyJournal()
	err := realRetire(context.Background(), j, "kold")
	if !errors.Is(err, placement.ErrKeyInUse) {
		t.Fatalf("err = %v, want ErrKeyInUse", err)
	}
	want := "retnd encryption reencrypt --key kold --dry-run"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal never names %q:\n%s", want, err)
	}
	if len(j.retired) != 0 {
		t.Errorf("the key was retired anyway: %v", j.retired)
	}
}

func TestTheRetireRefusalKeepsTheDryRunWhenTheCopyListIsCut_1515(t *testing.T) {
	j := newKeyJournal()
	for i := 0; i < 25; i++ {
		j.copies = append(j.copies, fakeCopy{ref("many-"+string(rune('a'+i))+".dump", "offsite"), "kold", state.PlacementActive})
	}
	err := realRetire(context.Background(), j, "kold")
	if !errors.Is(err, placement.ErrKeyInUse) {
		t.Fatalf("err = %v, want ErrKeyInUse", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "and 7 more") {
		t.Fatalf("the fixture no longer cuts the list:\n%s", msg)
	}
	want := "retnd encryption reencrypt --key kold --dry-run"
	if strings.Count(msg, want) != 1 {
		t.Errorf("the refusal names %q %d times, want once:\n%s", want, strings.Count(msg, want), msg)
	}
	if strings.Index(msg, want) < strings.Index(msg, "and 7 more") {
		t.Errorf("the dry run is named before the copies it is about:\n%s", msg)
	}
}

func TestTheRetireRefusalForTheActiveKeyDoesNotPointAtADryRun_1515(t *testing.T) {
	j := newKeyJournal()
	err := realRetire(context.Background(), j, "knew")
	if !errors.Is(err, placement.ErrKeyStillActive) {
		t.Fatalf("err = %v, want ErrKeyStillActive", err)
	}
	if strings.Contains(err.Error(), "--dry-run") {
		t.Errorf("the active key's refusal sends the operator to a dry run that cannot help:\n%s", err)
	}
}
