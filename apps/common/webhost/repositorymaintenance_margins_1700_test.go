package webhost

import (
	"reflect"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestTheMaintenanceRunRequestCarriesNoMargin_1700(t *testing.T) {
	for _, v := range []any{runRepositoryMaintenanceRequest{}, apicontract.RunRepositoryMaintenanceRequest{}} {
		typ := reflect.TypeOf(v)
		var fields []string
		for i := 0; i < typ.NumField(); i++ {
			fields = append(fields, typ.Field(i).Name)
		}
		if !reflect.DeepEqual(fields, []string{"Full"}) {
			t.Errorf("%s carries %v, want only Full: a maintenance window runs at the engine's own safety margins and no route may name one", typ, fields)
		}
	}
}
