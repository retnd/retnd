package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/secretref"
)

const repositoryPassphrasesDirName = "repository_passphrases"

const (
	passphraseCustodyReference = "reference"
	passphraseCustodyGenerated = "generated"
	passphraseCustodyExported  = "exported"
	passphraseCustodyConfirmed = "confirmed"
)

var (
	ErrRepositorySecretsDirectoryUnsafe = errors.New("service: the directory a generated repository passphrase is written to, or one above it, can be written by another account, so nothing was generated; this deployment's log names the directory, and chmod go-w on it is the fix")
	ErrRepositoryPassphraseExists       = errors.New("service: a passphrase file for this repository domain id is already beside the configuration, which is what a removed domain leaves behind, and a passphrase is never written over; move it aside or choose another id")
	ErrRepositoryPassphraseNotGenerated = errors.New("service: this repository domain's passphrase is a reference the operator declared, so its custody is theirs and there is nothing here to export or confirm")
	ErrRepositoryPassphraseNotExported  = errors.New("service: this repository domain's generated passphrase has not been exported, so there is no export to confirm; export it first")
)

var repositoryPassphraseMu sync.Mutex

type RepositoryPassphraseCustody struct {
	Domain      string
	State       string
	GeneratedAt time.Time
	ExportedAt  time.Time
	ConfirmedAt time.Time
}

type repositoryPassphraseRecord struct {
	GeneratedAt time.Time  `json:"generated_at"`
	ExportedAt  *time.Time `json:"exported_at,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
}

func (r repositoryPassphraseRecord) state() string {
	switch {
	case r.ConfirmedAt != nil:
		return passphraseCustodyConfirmed
	case r.ExportedAt != nil:
		return passphraseCustodyExported
	default:
		return passphraseCustodyGenerated
	}
}

func (r repositoryPassphraseRecord) custody(domain string) RepositoryPassphraseCustody {
	out := RepositoryPassphraseCustody{Domain: domain, State: r.state(), GeneratedAt: r.GeneratedAt}
	if r.ExportedAt != nil {
		out.ExportedAt = *r.ExportedAt
	}
	if r.ConfirmedAt != nil {
		out.ConfirmedAt = *r.ConfirmedAt
	}
	return out
}

func repositoryPassphrasesDir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), repositoryPassphrasesDirName)
}

func generatedPassphraseFile(configPath, domain string) string {
	return filepath.Join(repositoryPassphrasesDir(configPath), domain+".passphrase")
}

func passphraseRecordFile(configPath, domain string) string {
	return filepath.Join(repositoryPassphrasesDir(configPath), domain+".custody.json")
}

func generateRepositoryPassphraseIn(ctx context.Context, configPath string, logger *obs.Logger, domain string) (string, func(), error) {
	dir := repositoryPassphrasesDir(configPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("service: creating the directory a generated repository passphrase is written to: %w", err)
	}
	if err := secretref.CheckDirectoryCustody(dir); err != nil {
		logger.Event(ctx, obs.LevelWarn, "repository_passphrase_refused", "a repository passphrase was not generated because its directory is not in this account's sole custody",
			slog.String("domain", domain), slog.String("reason", err.Error()))
		return "", nil, ErrRepositorySecretsDirectoryUnsafe
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", nil, fmt.Errorf("service: setting permissions on the repository passphrase directory: %w", err)
	}

	final := generatedPassphraseFile(configPath, domain)
	if _, err := os.Lstat(final); err == nil {
		return "", nil, ErrRepositoryPassphraseExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("service: checking for an existing repository passphrase: %w", err)
	}

	partial := final + ".partial"
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("service: removing a partial repository passphrase left behind: %w", err)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("service: drawing a repository passphrase: %w", err)
	}
	encoded := []byte(hex.EncodeToString(raw) + "\n")
	zeroBytes(raw)
	defer zeroBytes(encoded)

	if err := writeOwnerOnlyExclusive(partial, encoded); err != nil {
		_ = os.Remove(partial)
		return "", nil, fmt.Errorf("service: writing the generated repository passphrase: %w", err)
	}
	if err := os.Link(partial, final); err != nil {
		if errors.Is(err, os.ErrExist) {
			_ = os.Remove(partial)
			return "", nil, ErrRepositoryPassphraseExists
		}
		if rerr := os.Rename(partial, final); rerr != nil {
			_ = os.Remove(partial)
			return "", nil, fmt.Errorf("service: putting the generated repository passphrase in place: %w", rerr)
		}
	} else if err := os.Remove(partial); err != nil {
		return "", nil, fmt.Errorf("service: removing the partial repository passphrase: %w", err)
	}
	syncDir(dir)

	cleanup := func() {
		_ = os.Remove(final)
		_ = os.Remove(passphraseRecordFile(configPath, domain))
	}
	if err := writePassphraseRecord(configPath, domain, repositoryPassphraseRecord{GeneratedAt: now()}); err != nil {
		cleanup()
		return "", nil, err
	}

	return final, cleanup, nil
}

func writeOwnerOnlyExclusive(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func readPassphraseRecord(configPath, domain string) (repositoryPassphraseRecord, error) {
	raw, err := os.ReadFile(passphraseRecordFile(configPath, domain)) //nolint:gosec // a file this package writes beside the passphrase.
	if errors.Is(err, os.ErrNotExist) {
		info, serr := os.Stat(generatedPassphraseFile(configPath, domain))
		if serr != nil {
			return repositoryPassphraseRecord{}, nil
		}
		return repositoryPassphraseRecord{GeneratedAt: info.ModTime().UTC()}, nil
	}
	if err != nil {
		return repositoryPassphraseRecord{}, fmt.Errorf("service: reading the custody record of a generated repository passphrase: %w", err)
	}
	var record repositoryPassphraseRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return repositoryPassphraseRecord{}, fmt.Errorf("service: the custody record of a generated repository passphrase is unreadable: %w", err)
	}
	return record, nil
}

func writePassphraseRecord(configPath, domain string, record repositoryPassphraseRecord) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("service: encoding the custody record of a generated repository passphrase: %w", err)
	}
	path := passphraseRecordFile(configPath, domain)
	tmp := path + ".partial"
	_ = os.Remove(tmp)
	if err := writeOwnerOnlyExclusive(tmp, encoded); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("service: writing the custody record of a generated repository passphrase: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("service: writing the custody record of a generated repository passphrase: %w", err)
	}
	syncDir(filepath.Dir(path))
	return nil
}

func passphraseIsGenerated(configPath string, declared config.RepositoryDomainConfig) bool {
	if configPath == "" || declared.PassphraseRef.File == "" {
		return false
	}
	return filepath.Clean(declared.PassphraseRef.File) == filepath.Clean(generatedPassphraseFile(configPath, declared.Domain.ID.String()))
}

func (b *BackupService) declaredDomain(domain string) (config.RepositoryDomainConfig, error) {
	cfg := b.state.Load().inner.Config
	if cfg != nil {
		for _, d := range cfg.RepositoryDomains {
			if d.Domain.ID.String() == domain {
				return d, nil
			}
		}
	}
	return config.RepositoryDomainConfig{}, fmt.Errorf("%w: %s", ErrRepositoryDomainNotFound, domain)
}

func (b *BackupService) generatedDomain(domain string) (config.RepositoryDomainConfig, error) {
	declared, err := b.declaredDomain(domain)
	if err != nil {
		return config.RepositoryDomainConfig{}, err
	}
	if !passphraseIsGenerated(b.configPath, declared) {
		return config.RepositoryDomainConfig{}, ErrRepositoryPassphraseNotGenerated
	}
	return declared, nil
}

func (b *BackupService) ExportRepositoryPassphrase(ctx context.Context, domain, destination string) (RepositoryPassphraseCustody, error) {
	declared, err := b.generatedDomain(domain)
	if err != nil {
		return RepositoryPassphraseCustody{}, err
	}
	destination = strings.TrimSpace(destination)
	if destination == "" {
		return RepositoryPassphraseCustody{}, fmt.Errorf("%w: an export needs a destination file", ErrInvalidRequest)
	}
	if !filepath.IsAbs(destination) {
		return RepositoryPassphraseCustody{}, fmt.Errorf("%w: an export destination has to be an absolute path", ErrInvalidRequest)
	}

	repositoryPassphraseMu.Lock()
	defer repositoryPassphraseMu.Unlock()

	record, err := readPassphraseRecord(b.configPath, domain)
	if err != nil {
		return RepositoryPassphraseCustody{}, err
	}

	secret, err := secretref.Resolve(ctx, declared.PassphraseRef)
	if err != nil {
		return RepositoryPassphraseCustody{}, errors.New("service: this domain's generated passphrase file could not be read, so nothing was exported; repository health says what is wrong with it")
	}
	content := []byte(secret.Reveal() + "\n")
	defer zeroBytes(content)

	if err := writeOwnerOnlyExclusive(destination, content); err != nil {
		if errors.Is(err, os.ErrExist) {
			return RepositoryPassphraseCustody{}, fmt.Errorf("%w: the export destination already exists, and an export never writes over a file", ErrInvalidRequest)
		}
		if _, statErr := os.Lstat(destination); statErr == nil {
			_ = os.Remove(destination)
		}
		return RepositoryPassphraseCustody{}, fmt.Errorf("%w: the export destination could not be created, so nothing was exported", ErrInvalidRequest)
	}

	at := now()
	record.ExportedAt = &at
	if err := writePassphraseRecord(b.configPath, domain, record); err != nil {
		return RepositoryPassphraseCustody{}, err
	}
	b.logger.Event(ctx, obs.LevelInfo, "repository_passphrase_exported", "a generated repository passphrase was written to the file the operator named",
		slog.String("domain", domain))

	return record.custody(domain), nil
}

func (b *BackupService) ConfirmRepositoryPassphraseExport(ctx context.Context, domain string) (RepositoryPassphraseCustody, error) {
	if _, err := b.generatedDomain(domain); err != nil {
		return RepositoryPassphraseCustody{}, err
	}

	repositoryPassphraseMu.Lock()
	defer repositoryPassphraseMu.Unlock()

	record, err := readPassphraseRecord(b.configPath, domain)
	if err != nil {
		return RepositoryPassphraseCustody{}, err
	}
	if record.ExportedAt == nil {
		return RepositoryPassphraseCustody{}, ErrRepositoryPassphraseNotExported
	}
	at := now()
	record.ConfirmedAt = &at
	if err := writePassphraseRecord(b.configPath, domain, record); err != nil {
		return RepositoryPassphraseCustody{}, err
	}
	b.logger.Event(ctx, obs.LevelInfo, "repository_passphrase_export_confirmed", "the operator confirmed an exported repository passphrase is kept somewhere other than this machine",
		slog.String("domain", domain))

	return record.custody(domain), nil
}

func (b *BackupService) passphraseCustodyOf(declared config.RepositoryDomainConfig) string {
	if !passphraseIsGenerated(b.configPath, declared) {
		return passphraseCustodyReference
	}
	record, err := readPassphraseRecord(b.configPath, declared.Domain.ID.String())
	if err != nil {
		return passphraseCustodyGenerated
	}
	return record.state()
}

func passphraseCustodySentence(domain, custody string) string {
	switch custody {
	case passphraseCustodyGenerated:
		return "this deployment generated this repository's passphrase and nobody has exported it, so the only copy of the key lives on the machine it protects: run retnd repository passphrase export " + domain + " --to <file>, keep that file somewhere else, then run retnd repository passphrase confirm-export " + domain + "."
	case passphraseCustodyExported:
		return "this repository's generated passphrase was exported and nobody has confirmed the copy is kept somewhere else, so as far as this deployment knows the only copy of the key still lives on the machine it protects: run retnd repository passphrase confirm-export " + domain + " once it is."
	default:
		return ""
	}
}

func (b *BackupService) applyPassphraseCustody(out *RepositoryHealth) {
	declared, err := b.declaredDomain(out.Domain)
	if err != nil {
		out.PassphraseCustody = passphraseCustodyReference
		return
	}
	out.PassphraseCustody = b.passphraseCustodyOf(declared)
	sentence := passphraseCustodySentence(out.Domain, out.PassphraseCustody)
	if sentence == "" {
		return
	}
	if out.State == health.Healthy.String() {
		out.State = health.Degraded.String()
	}
	if out.Detail == "" {
		out.Detail = sentence
	} else {
		out.Detail += " " + sentence
	}
}

func RepositoryPassphraseCustodyWire(c RepositoryPassphraseCustody) apicontract.RepositoryPassphraseCustody {
	return apicontract.RepositoryPassphraseCustody{
		Domain:      c.Domain,
		State:       c.State,
		GeneratedAt: readWireTime(c.GeneratedAt),
		ExportedAt:  readWireTime(c.ExportedAt),
		ConfirmedAt: readWireTime(c.ConfirmedAt),
	}
}
