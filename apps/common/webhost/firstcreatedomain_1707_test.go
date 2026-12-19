package webhost

import (
	"net/http"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

const declaringFirstRunBody = `{
	"source_name": "nas",
	"name": "docs",
	"remote_type": "local",
	"remote_path": "/data/sources/docs",
	"host": "",
	"port": 0,
	"user": "",
	"ssh_key_id": "",
	"known_hosts_line": "",
	"local_path": "",
	"completion_strategy": "",
	"repository_domain": "home",
	"repository_domain_declaration": {
		"isolation": "isolated",
		"generate_passphrase": true,
		"location": "/data/backups"
	}
}`

func wantDeclaration(t *testing.T, got *service.RepositoryDomainDeclaration) {
	t.Helper()
	want := service.RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true, Location: "/data/backups"}
	if got == nil {
		t.Fatal("the repository_domain_declaration the body carried never reached the service request")
	}
	if got.Isolation != want.Isolation || got.GeneratePassphrase != want.GeneratePassphrase || got.Location != want.Location || got.Passphrase.File != "" || got.Passphrase.Env != "" || len(got.Passphrase.Command) != 0 {
		t.Fatalf("the declaration arrived as %+v, want %+v", *got, want)
	}
}

func TestCompleteFirstRun_CarriesTheDomainDeclaration_1707(t *testing.T) {
	fr := &fakeFirstRun{}
	rec := postFirstRun(t, unconfiguredRouter(fr), declaringFirstRunBody, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	if fr.created == nil {
		t.Fatal("CreateInitialConfig was never called")
	}
	wantDeclaration(t, fr.created.RepositoryDomainDeclaration)
}

func TestCreateBackupSet_CarriesTheDomainDeclaration_1707(t *testing.T) {
	tr := newBackupSetsTestRouter(t)
	body := strings.TrimSuffix(strings.TrimSpace(validCreateBody), "}") + `, "repository_domain_declaration": {"isolation": "isolated", "generate_passphrase": true, "location": "/data/backups"}}`
	if rec := postBackupSet(t, tr.router, body, true); rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	wantDeclaration(t, tr.backend.lastCreate.RepositoryDomainDeclaration)

	if rec := postBackupSet(t, tr.router, validCreateBody, true); rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if tr.backend.lastCreate.RepositoryDomainDeclaration != nil {
		t.Error("a body that declared no domain arrived as a declaration")
	}
}
