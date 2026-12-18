package config

import (
	"reflect"
	"testing"
)

func TestTheKeyProviderHasExactlyTwoKinds_1513(t *testing.T) {
	want := []struct {
		name string
		typ  reflect.Type
		tag  string
	}{
		{"Managed", reflect.TypeOf(false), `yaml:"managed,omitempty"`},
		{"External", reflect.TypeOf(&SecretSource{}), `yaml:"external,omitempty"`},
	}
	typ := reflect.TypeOf(RetainedCopyKeyProvider{})
	if typ.NumField() != len(want) {
		var names []string
		for i := 0; i < typ.NumField(); i++ {
			names = append(names, typ.Field(i).Name)
		}
		t.Fatalf("RetainedCopyKeyProvider has fields %v, want exactly Managed and External: a third provider kind is a decision ADR 0036 rejected, not a field to add", names)
	}
	for i, w := range want {
		f := typ.Field(i)
		if f.Name != w.name || f.Type != w.typ || string(f.Tag) != w.tag {
			t.Errorf("field %d is %s %s %q, want %s %s %q", i, f.Name, f.Type, f.Tag, w.name, w.typ, w.tag)
		}
	}
}
