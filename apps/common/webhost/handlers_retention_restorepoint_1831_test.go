package webhost

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestIssue1831_PreviewRetentionCarriesTheRestorePointReadAndTheCopiesSetAside(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	tr.backend.previewPlan = func(p service.RetentionPlan) service.RetentionPlan {
		p.RestorePointRead = "Before the first delete, new.dump is read in full."
		p.SetAside = []string{"new.dump"}
		return p
	}

	body := decodePlan(t, previewRetention(t, tr.router, "production", "postgres-primary"))

	var sentence string
	if raw, ok := body["restore_point_read"]; !ok {
		t.Fatalf("the response carries no restore_point_read: %s", mustJSON(t, body))
	} else if err := json.Unmarshal(raw, &sentence); err != nil || sentence != "Before the first delete, new.dump is read in full." {
		t.Errorf("restore_point_read = %s (%v)", raw, err)
	}
	var names []string
	if raw, ok := body["set_aside"]; !ok {
		t.Fatalf("the response carries no set_aside: %s", mustJSON(t, body))
	} else if err := json.Unmarshal(raw, &names); err != nil || !reflect.DeepEqual(names, []string{"new.dump"}) {
		t.Errorf("set_aside = %s (%v)", raw, err)
	}
}

func TestIssue1831_PreviewRetentionOmitsBothWhenThereIsNothingToSay(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})

	body := decodePlan(t, previewRetention(t, tr.router, "production", "postgres-primary"))

	for _, key := range []string{"restore_point_read", "set_aside"} {
		if _, ok := body[key]; ok {
			t.Errorf("%s is on a plan that has nothing to say about it", key)
		}
	}
}
