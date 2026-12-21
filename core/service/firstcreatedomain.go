package service

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
)

const repositoryDomainDeclarationFlags = "--repository-isolation shared or isolated, --generate-repository-passphrase (or a reference with --repository-passphrase-file, --repository-passphrase-env or --repository-passphrase-command) and, while this deployment has no storage location yet, --repository-location with an absolute directory (repository_domain_declaration on the API)"

func declareNamedRepositoryDomain(ctx context.Context, cfg *config.Config, configPath string, logger *obs.Logger, req CreateBackupSetRequest) (func(written bool), error) {
	id := strings.TrimSpace(req.RepositoryDomain)
	declaration := req.RepositoryDomainDeclaration
	if declaration == nil {
		if req.Engine == string(model.EngineKopia) && id != "" && !declaresRepositoryDomain(cfg, id) {
			return nil, fmt.Errorf("%w: repository domain %q is not declared in this deployment, and a create declares the domain it names only when it carries that domain's answers, never on its own: add %s",
				ErrInvalidRequest, id, repositoryDomainDeclarationFlags)
		}
		return func(bool) {}, nil
	}

	if req.Engine != string(model.EngineKopia) {
		return nil, fmt.Errorf("%w: a repository domain is declared beside an incremental set only, and this create is for the %s engine; leave the declaration out, or create the set with engine: kopia",
			ErrInvalidRequest, req.Engine)
	}
	if id == "" {
		return nil, fmt.Errorf("%w: a declaration needs the domain it declares, so name it with repository_domain (--repository-domain)", ErrInvalidRequest)
	}
	if err := repositoryDomainIDIsWellFormed(id); err != nil {
		return nil, err
	}
	if err := refuseGatedIncrementalEngine(cfg); err != nil {
		return nil, err
	}
	if declaresRepositoryDomain(cfg, id) {
		return nil, fmt.Errorf("%w: %s; leave the declaration out to store this set in the domain that is already there", ErrRepositoryDomainExists, id)
	}

	isolation := strings.TrimSpace(declaration.Isolation)
	if _, err := model.ParseRepositoryIsolation(isolation); err != nil {
		return nil, fmt.Errorf("%w: declaring %s needs its isolation answer and there is no default, so add --repository-isolation shared or --repository-isolation isolated: %v",
			ErrInvalidRequest, id, err)
	}
	switch {
	case declaration.GeneratePassphrase && !declaration.Passphrase.isZero():
		return nil, fmt.Errorf("%w: name a passphrase reference or ask for a generated passphrase, not both", ErrInvalidRequest)
	case !declaration.GeneratePassphrase && declaration.Passphrase.isZero():
		return nil, fmt.Errorf("%w: declaring %s needs its passphrase answer, because a repository this product creates is always encrypted: add --generate-repository-passphrase, or a reference with --repository-passphrase-file, --repository-passphrase-env or --repository-passphrase-command",
			ErrInvalidRequest, id)
	}
	owner, err := maintenanceOwnerOf(declaration.MaintenanceOwner)
	if err != nil {
		return nil, err
	}
	if err := refuseGeneratedPassphraseForAnotherInstancesRepository(id, owner, declaration.GeneratePassphrase,
		"--repository-passphrase-file or --repository-passphrase-env, and leave out --generate-repository-passphrase (passphrase, not generate_passphrase, in repository_domain_declaration on the API)"); err != nil {
		return nil, err
	}
	if err := placeDeclaredRepository(cfg, id, declaration.Location); err != nil {
		return nil, err
	}
	if held := (&app.Service{Config: cfg}).MaintenanceOwnerOf(ctx, id); held != "" && owner == maintenanceOwnerThis {
		return nil, fmt.Errorf("%w: %s holds maintenance for %s, and ownership moves by transfer, never by declaration (ADR 0017); add --repository-owner %s (maintenance_owner %s in repository_domain_declaration on the API) to declare the boundary without claiming it",
			ErrRepositoryDomainMaintainedElsewhere, held, id, maintenanceOwnerAnother, maintenanceOwnerAnother)
	}

	passphrase := config.Passphrase{
		File:    declaration.Passphrase.File,
		Env:     declaration.Passphrase.Env,
		Command: declaration.Passphrase.Command,
	}
	finish := func(bool) {}
	if declaration.GeneratePassphrase {
		path, discard, err := generateRepositoryPassphraseIn(ctx, configPath, logger, id)
		if err != nil {
			return nil, err
		}
		passphrase = config.Passphrase{File: path}
		finish = func(written bool) {
			if !written {
				discard()
				return
			}
			logger.Event(ctx, obs.LevelInfo, "repository_passphrase_generated", "a repository domain was declared with a passphrase this deployment generated, beside the backup set that names it",
				slog.String("domain", id))
		}
	}
	declared := config.RepositoryDomainConfig{
		ID:         id,
		Isolation:  isolation,
		Passphrase: passphrase,
	}
	if owner == maintenanceOwnerAnother {
		maintainedElsewhere := false
		declared.Maintenance.Enabled = &maintainedElsewhere
	}
	cfg.RepositoryDomains = append(cfg.RepositoryDomains, declared)
	return finish, nil
}

func declaresRepositoryDomain(cfg *config.Config, id string) bool {
	for i := range cfg.RepositoryDomains {
		if cfg.RepositoryDomains[i].ID == id {
			return true
		}
	}
	return false
}

func placeDeclaredRepository(cfg *config.Config, id, location string) error {
	location = strings.TrimSpace(location)
	if cfg.EffectiveBackupRoot() != "" {
		return refuseForeignLocation(cfg, location)
	}
	if location == "" {
		return fmt.Errorf("%w: this deployment has no storage location yet, so declaring %s needs to say where its repository is stored: add --repository-location with an absolute directory, which becomes this deployment's backup root",
			ErrInvalidRequest, id)
	}
	if !filepath.IsAbs(location) {
		return fmt.Errorf("%w: the repository location %q is not an absolute path", ErrInvalidRequest, location)
	}
	cfg.Capacity.BackupRoot = filepath.Clean(location)
	return nil
}
