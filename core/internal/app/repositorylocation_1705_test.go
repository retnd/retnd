package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
)

type locationRecorder struct {
	mu   sync.Mutex
	seen []backupengine.RepositoryLocation
}

func (r *locationRecorder) CreateRepository(_ context.Context, loc backupengine.RepositoryLocation) error {
	r.record(loc)
	return backupengine.ErrRepositoryExists
}

func (r *locationRecorder) OpenRepository(_ context.Context, loc backupengine.RepositoryLocation) (backupengine.Repository, error) {
	r.record(loc)
	return nil, backupengine.ErrRepositoryNotFound
}

func (r *locationRecorder) record(loc backupengine.RepositoryLocation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, loc)
}

func (r *locationRecorder) only(t *testing.T) backupengine.RepositoryLocation {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seen) == 0 {
		t.Fatal("nothing asked the engine for a repository")
	}
	return r.seen[0]
}

func bucketDomainService(t *testing.T, engine backupengine.Engine) (*Service, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "backups")
	creds := filepath.Join(dir, "bucket.creds")
	passphrase := filepath.Join(dir, "repo.passphrase")
	for _, p := range []string{creds, passphrase} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	content := "poll_interval: 15m\n" +
		"state:\n  database: " + filepath.Join(dir, "state.db") + "\n" +
		"capacity:\n  backup_root: " + root + "\n" +
		"incremental_engine:\n  enabled: true\n" +
		"storage_mediums:\n" +
		"  - id: offsite_s3\n" +
		"    type: s3\n" +
		"    region: eu-central-1\n" +
		"    endpoint: http://minio.lan:9000\n" +
		"    bucket: nas-backups\n" +
		"    prefix: retnd\n" +
		"    credentials:\n      file: " + creds + "\n" +
		"repository_domains:\n" +
		"  - id: offsite\n" +
		"    isolation: isolated\n" +
		"    medium: offsite_s3\n" +
		"    passphrase:\n      file: " + passphrase + "\n" +
		"sources:\n" +
		"  - id: offsite-src\n" +
		"    backup_sets:\n" +
		"      - id: offsite-tree\n" +
		"        engine: kopia\n" +
		"        uuid: 7c1f0a52-3e4b-4d6a-9b8c-1d2e3f405162\n" +
		"        repository_domain: offsite\n" +
		"        source_consistency: live_best_effort\n" +
		"        verification_level: structural\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: " + filepath.Join(dir, "tree") + "\n" +
		"        stale_after: 24h\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("loading a configuration whose domain names a medium: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validating a configuration whose domain names a medium: %v", err)
	}
	return &Service{Config: cfg, Journal: openJournal(t), Repositories: engine, Now: fixedNow(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))}, root, creds, passphrase
}

func assertBucketLocation(t *testing.T, loc backupengine.RepositoryLocation, root, creds, passphrase string) {
	t.Helper()
	if loc.Kind != backupengine.LocationS3 {
		t.Fatalf("a domain naming an s3 medium is placed as %q, want %q", loc.Kind, backupengine.LocationS3)
	}
	if loc.Domain.String() != "offsite" {
		t.Errorf("the location names domain %q, want offsite", loc.Domain)
	}
	if loc.S3.Endpoint != "http://minio.lan:9000" || loc.S3.Region != "eu-central-1" || loc.S3.Bucket != "nas-backups" {
		t.Errorf("the bucket is not the medium's: %+v", loc.S3)
	}
	if loc.S3.Prefix != "retnd/.retnd/repositories" {
		t.Errorf("the repository's key prefix is %q, want retnd/.retnd/repositories so its blobs never sit among the medium's artifact keys", loc.S3.Prefix)
	}
	if loc.S3.Credentials.File != creds {
		t.Errorf("the bucket credential is %v, want the medium's own reference %s", loc.S3.Credentials, creds)
	}
	if loc.Passphrase.File != passphrase {
		t.Errorf("the passphrase reference is %v, want %s", loc.Passphrase, passphrase)
	}
	want, err := backupengine.ReservedLocalStateDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if loc.StateDir != want {
		t.Errorf("the local state for a bucket repository is at %q, want %q", loc.StateDir, want)
	}
}

func TestRepositoryLocation_ADomainOnAnS3MediumIsPlacedInItsBucket_1705(t *testing.T) {
	s, root, creds, passphrase := bucketDomainService(t, &locationRecorder{})
	bs := s.Config.Sources[0].BackupSets[0]
	loc, err := s.repositoryLocation(bs)
	if err != nil {
		t.Fatalf("repositoryLocation: %v", err)
	}
	assertBucketLocation(t, loc, root, creds, passphrase)
}

func TestRepositoryHealth_ProbesADomainOnAnS3MediumInItsBucket_1705(t *testing.T) {
	rec := &locationRecorder{}
	s, root, creds, passphrase := bucketDomainService(t, rec)
	if _, err := s.RepositoryHealth(context.Background()); err != nil {
		t.Fatalf("RepositoryHealth: %v", err)
	}
	assertBucketLocation(t, rec.only(t), root, creds, passphrase)
}
