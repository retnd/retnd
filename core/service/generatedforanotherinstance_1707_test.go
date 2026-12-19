package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func requireExistingPassphraseSentence(t *testing.T, err error, file, env string) {
	t.Helper()
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v, want ErrInvalidRequest", err)
	}
	for _, want := range []string{"another instance", file, env, "passphrase it already has"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}

func TestTheFirstCreateRefusesAGeneratedPassphraseForARepositoryAnotherInstanceMade_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	req := freshFirstCreate(t)
	req.RepositoryDomainDeclaration.MaintenanceOwner = "another-instance"

	_, err := fr.CreateInitialConfig(context.Background(), req)
	requireExistingPassphraseSentence(t, err, "--repository-passphrase-file", "--repository-passphrase-env")

	if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create wrote %s", configPath)
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused first create generated a passphrase: %v", names)
	}
	if _, statErr := os.Stat(req.RepositoryDomainDeclaration.Location); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("a refused first create made %s", req.RepositoryDomainDeclaration.Location)
	}
}

func TestTheFirstCreateStillTakesTheExistingPassphraseOfARepositoryAnotherInstanceMade_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	fr, configPath, _ := newTestFirstRun(t)
	req := freshFirstCreate(t)
	req.RepositoryDomainDeclaration.GeneratePassphrase = false
	req.RepositoryDomainDeclaration.Passphrase = RepositoryPassphraseRef{File: passphraseFile(t)}
	req.RepositoryDomainDeclaration.MaintenanceOwner = "another-instance"

	if _, err := fr.CreateInitialConfig(context.Background(), req); err != nil {
		t.Fatalf("a first create naming the existing passphrase of another instance's repository was refused: %v", err)
	}
	if _, ok := declaredDomainIn(t, configPath, "home"); !ok {
		t.Fatal("the first create did not declare home")
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a create that named its passphrase generated one anyway: %v", names)
	}
}

func TestTheConfiguredCreateRefusesAGeneratedPassphraseForARepositoryAnotherInstanceMade_1707(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")
	svc, configPath := openTestService(t)
	before := readFileForTest(t, configPath)

	req := firstCreateDeclaring(freshLocalSource(t), &RepositoryDomainDeclaration{Isolation: "isolated", GeneratePassphrase: true, MaintenanceOwner: "another-instance"})
	req.SourceName = "production"
	req.RepositoryDomain = "vault"
	req.SkipConnectionCheck = true
	_, err := svc.CreateBackupSet(context.Background(), req)
	requireExistingPassphraseSentence(t, err, "--repository-passphrase-file", "--repository-passphrase-env")

	if after := readFileForTest(t, configPath); after != before {
		t.Error("a refused configured create rewrote the configuration")
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused configured create generated a passphrase: %v", names)
	}
	if _, ok := declaredDomainIn(t, configPath, "vault"); ok {
		t.Error("a refused configured create declared vault")
	}
}

func TestCreateRepositoryDomainRefusesAGeneratedPassphraseForARepositoryAnotherInstanceMade_1707(t *testing.T) {
	svc := openRestoreTestService(t)
	configPath := svc.configPath
	before := readFileForTest(t, configPath)

	req := validDomainRequest(t)
	req.Passphrase = RepositoryPassphraseRef{}
	req.GeneratePassphrase = true
	req.MaintenanceOwner = "another-instance"
	_, err := svc.CreateRepositoryDomain(context.Background(), req)
	requireExistingPassphraseSentence(t, err, "--passphrase-file", "--passphrase-env")

	if after := readFileForTest(t, configPath); after != before {
		t.Error("a refused domain create rewrote the configuration")
	}
	if names := passphraseFilesBeside(t, configPath); len(names) != 0 {
		t.Errorf("a refused domain create generated a passphrase: %v", names)
	}
}
