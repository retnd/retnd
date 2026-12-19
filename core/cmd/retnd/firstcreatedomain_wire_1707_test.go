package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestBackupSetSpecToWire_CarriesTheDomainDeclaration_1707(t *testing.T) {
	spec, err := backupSetSpecToWire(service.CreateBackupSetRequest{
		Name:             "docs",
		RemoteType:       "local",
		RemotePath:       "/data/sources/docs",
		Engine:           "kopia",
		RepositoryDomain: "home",
		RepositoryDomainDeclaration: &service.RepositoryDomainDeclaration{
			Isolation:          "isolated",
			GeneratePassphrase: true,
			Location:           "/data/backups",
			MaintenanceOwner:   "another-instance",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	declaration, ok := body["repository_domain_declaration"]
	if !ok {
		t.Fatalf("a routed first create dropped the domain declaration: %s", raw)
	}
	for _, want := range []string{`"isolation":"isolated"`, `"generate_passphrase":true`, `"location":"/data/backups"`, `"maintenance_owner":"another-instance"`} {
		if !strings.Contains(string(declaration), want) {
			t.Errorf("the routed declaration %s does not carry %s", declaration, want)
		}
	}

	plain, err := backupSetSpecToWire(service.CreateBackupSetRequest{Name: "docs", RemoteType: "local", RemotePath: "/data/sources/docs"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "repository_domain_declaration") {
		t.Errorf("a create that declared nothing sent a declaration: %s", raw)
	}
}
