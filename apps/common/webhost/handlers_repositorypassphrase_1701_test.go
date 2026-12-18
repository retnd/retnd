package webhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/service"
)

type passphraseFixture struct {
	lastDomain      string
	lastDestination string
	calls           int
	custody         service.RepositoryPassphraseCustody
	err             error
}

var (
	passphraseFixturesMu sync.Mutex
	passphraseFixtures   = map[any]*passphraseFixture{}
)

func passphrasesOf(fake any) *passphraseFixture {
	passphraseFixturesMu.Lock()
	defer passphraseFixturesMu.Unlock()
	f, ok := passphraseFixtures[fake]
	if !ok {
		f = &passphraseFixture{}
		passphraseFixtures[fake] = f
	}
	return f
}

func (f *syncFakeBackend) ExportRepositoryPassphrase(_ context.Context, domain, destination string) (service.RepositoryPassphraseCustody, error) {
	fx := passphrasesOf(f)
	fx.calls++
	fx.lastDomain, fx.lastDestination = domain, destination
	return fx.custody, fx.err
}

func (f *syncFakeBackend) ConfirmRepositoryPassphraseExport(_ context.Context, domain string) (service.RepositoryPassphraseCustody, error) {
	fx := passphrasesOf(f)
	fx.calls++
	fx.lastDomain = domain
	return fx.custody, fx.err
}

func (f *asyncFakeBackend) ExportRepositoryPassphrase(_ context.Context, domain, destination string) (service.RepositoryPassphraseCustody, error) {
	fx := passphrasesOf(f)
	fx.calls++
	fx.lastDomain, fx.lastDestination = domain, destination
	return fx.custody, fx.err
}

func (f *asyncFakeBackend) ConfirmRepositoryPassphraseExport(_ context.Context, domain string) (service.RepositoryPassphraseCustody, error) {
	fx := passphrasesOf(f)
	fx.calls++
	fx.lastDomain = domain
	return fx.custody, fx.err
}

const exportPath = "/api/v1/repositories/vault/passphrase/export"
const confirmPath = "/api/v1/repositories/vault/passphrase/confirm-export"
const exportBody = `{"destination":"/config/exports/vault.passphrase"}`

func TestCreateRepositoryDomain_AGeneratedPassphraseCrossesAsAFlagAndNothingElse_1701(t *testing.T) {
	tr := newOperationsTestRouter(t, alwaysPassGate{})
	snapshotsOf(tr.backend).created = service.RepositoryHealth{Domain: "vault", State: "DEGRADED", PassphraseCustody: "generated"}

	rec := postRepositoryDomain(t, tr.router, `{"id":"vault","isolation":"isolated","generate_passphrase":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	got := snapshotsOf(tr.backend).lastCreate
	if !got.GeneratePassphrase {
		t.Error("generate_passphrase did not reach the service")
	}
	if got.Passphrase.File != "" || got.Passphrase.Env != "" || len(got.Passphrase.Command) != 0 {
		t.Errorf("the service was handed a reference nobody sent: %+v", got.Passphrase)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["passphrase_custody"] != "generated" {
		t.Errorf("the created domain does not report its passphrase custody: %s", rec.Body.String())
	}
}

func TestRepositoryPassphraseExport_IsBehindTheKeyExportGate_1701(t *testing.T) {
	t.Run("a shut gate refuses and nothing is exported", func(t *testing.T) {
		b := newSyncFakeBackend()
		router := validatorRouter(b, NotYetImplementedGate{}, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, validatorRequest(http.MethodPost, exportPath, exportBody, ""))
		if rec.Code != http.StatusForbidden || responseErrorCode(rec.Body.String()) != "DESTRUCTIVE_OPERATIONS_DISABLED" {
			t.Errorf("got %d %s", rec.Code, rec.Body.String())
		}
		if passphrasesOf(b).calls != 0 {
			t.Error("a shut gate still reached the export")
		}
	})
	t.Run("an open gate without the password asks for it", func(t *testing.T) {
		b := newSyncFakeBackend()
		router := validatorRouter(b, alwaysPassGate{}, &stubStepUp{user: "alice", password: stepUpPassword})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, validatorRequest(http.MethodPost, exportPath, exportBody, ""))
		if rec.Code != http.StatusForbidden || responseErrorCode(rec.Body.String()) != "STEP_UP_REQUIRED" {
			t.Errorf("got %d %s", rec.Code, rec.Body.String())
		}
		if passphrasesOf(b).calls != 0 {
			t.Error("an export without the password reached the backend")
		}
	})
	t.Run("with the password the engine writes the file and answers custody only", func(t *testing.T) {
		b := newSyncFakeBackend()
		passphrasesOf(b).custody = service.RepositoryPassphraseCustody{Domain: "vault", State: "exported", ExportedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
		router := validatorRouter(b, alwaysPassGate{}, &stubStepUp{user: "alice", password: stepUpPassword})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, validatorRequest(http.MethodPost, exportPath, exportBody, stepUpPassword))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		fx := passphrasesOf(b)
		if fx.lastDomain != "vault" || fx.lastDestination != "/config/exports/vault.passphrase" {
			t.Errorf("the service was handed %q and %q", fx.lastDomain, fx.lastDestination)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["domain"] != "vault" || body["state"] != "exported" || body["exported_at"] != "2026-12-18T09:00:00Z" {
			t.Errorf("the answer is not the custody record: %s", rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("the export answer may be cached: %q", rec.Header().Get("Cache-Control"))
		}
	})
}

func TestRepositoryPassphrase_TellsItsRefusalsApart_1701(t *testing.T) {
	for _, tc := range []struct {
		name       string
		op         string
		path       string
		body       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"export: an undeclared domain", "exportRepositoryPassphrase", exportPath, exportBody, fmt.Errorf("%w: vault", service.ErrRepositoryDomainNotFound), http.StatusNotFound, "REPOSITORY_DOMAIN_NOT_FOUND"},
		{"export: a passphrase the operator referenced", "exportRepositoryPassphrase", exportPath, exportBody, service.ErrRepositoryPassphraseNotGenerated, http.StatusConflict, "REPOSITORY_PASSPHRASE_NOT_GENERATED"},
		{"export: a destination that exists", "exportRepositoryPassphrase", exportPath, exportBody, fmt.Errorf("%w: the destination already exists", service.ErrInvalidRequest), http.StatusBadRequest, "INVALID_REQUEST"},
		{"confirm: an undeclared domain", "confirmRepositoryPassphraseExport", confirmPath, "", fmt.Errorf("%w: vault", service.ErrRepositoryDomainNotFound), http.StatusNotFound, "REPOSITORY_DOMAIN_NOT_FOUND"},
		{"confirm: a passphrase the operator referenced", "confirmRepositoryPassphraseExport", confirmPath, "", service.ErrRepositoryPassphraseNotGenerated, http.StatusConflict, "REPOSITORY_PASSPHRASE_NOT_GENERATED"},
		{"confirm: nothing was exported", "confirmRepositoryPassphraseExport", confirmPath, "", service.ErrRepositoryPassphraseNotExported, http.StatusConflict, "REPOSITORY_PASSPHRASE_NOT_EXPORTED"},
		{"create: a directory another account can write", "createRepositoryDomain", "/api/v1/repositories", `{"id":"vault","isolation":"isolated","generate_passphrase":true}`, service.ErrRepositorySecretsDirectoryUnsafe, http.StatusConflict, "REPOSITORY_SECRETS_DIRECTORY_UNSAFE"},
		{"create: a passphrase file already there", "createRepositoryDomain", "/api/v1/repositories", `{"id":"vault","isolation":"isolated","generate_passphrase":true}`, service.ErrRepositoryPassphraseExists, http.StatusConflict, "REPOSITORY_PASSPHRASE_EXISTS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSyncFakeBackend()
			passphrasesOf(b).err = tc.err
			snapshotsOf(b).errOnCreate = tc.err
			router := validatorRouter(b, alwaysPassGate{}, &stubStepUp{user: "alice", password: stepUpPassword})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, validatorRequest(http.MethodPost, tc.path, tc.body, stepUpPassword))
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if code := responseErrorCode(rec.Body.String()); code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
			declared := contractEndpoints()[tc.op].ErrorCodes[tc.wantStatus]
			found := false
			for _, c := range declared {
				if string(c) == tc.wantCode {
					found = true
				}
			}
			if !found {
				t.Errorf("%s answered %d %s, which api/v1/openapi.json does not declare (it declares %v)", tc.op, tc.wantStatus, tc.wantCode, declared)
			}
			if strings.Contains(rec.Body.String(), "/config/exports") {
				t.Errorf("the refusal echoes the destination path: %s", rec.Body.String())
			}
		})
	}
}
