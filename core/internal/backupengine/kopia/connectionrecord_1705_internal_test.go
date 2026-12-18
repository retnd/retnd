package kopia

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/blob"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/secretref"
)

func TestLastConnectedIsWhereTheLastSuccessfulOpenWent_1705(t *testing.T) {
	domain, err := model.NewRepositoryDomainID("production")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	passphrase := filepath.Join(dir, "passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-one"), 0o600); err != nil {
		t.Fatal(err)
	}
	loc := backupengine.RepositoryLocation{
		Kind:       backupengine.LocationLocal,
		Domain:     domain,
		Root:       filepath.Join(dir, "root"),
		Passphrase: secretref.Ref{File: passphrase},
	}
	if err := os.MkdirAll(loc.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	a := New()
	ctx := context.Background()

	if _, ok := a.LastConnected(loc); ok {
		t.Fatal("a repository nothing ever opened has a last connection")
	}
	if err := a.CreateRepository(ctx, loc); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	rep, err := a.OpenRepository(ctx, loc)
	if err != nil {
		t.Fatalf("OpenRepository: %v", err)
	}
	if err := rep.Close(ctx); err != nil {
		t.Fatal(err)
	}

	want, err := a.PlaceOf(loc)
	if err != nil {
		t.Fatalf("PlaceOf: %v", err)
	}
	got, ok := a.LastConnected(loc)
	if !ok || got != want {
		t.Fatalf("after an open the last connection is %+v (%v), want %+v", got, ok, want)
	}

	moved := loc
	moved.Root = filepath.Join(dir, "elsewhere")
	if err := os.MkdirAll(moved.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenRepository(ctx, moved); err == nil {
		t.Fatal("a location holding no repository opened")
	}
	elsewhere, err := a.PlaceOf(moved)
	if err != nil {
		t.Fatal(err)
	}
	if elsewhere == want {
		t.Fatal("two different roots are the same place")
	}
}

func TestLastConnectedReadsABucketConnection_1705(t *testing.T) {
	loc := s3TestLocation(t)
	a := New()
	want, err := a.PlaceOf(loc)
	if err != nil {
		t.Fatalf("PlaceOf: %v", err)
	}
	if want.Bucket != "backups" || want.Prefix != "repositories/production/" {
		t.Fatalf("PlaceOf = %+v", want)
	}

	conn, err := s3ConnectionFor(loc, "a-handle")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(repo.LocalConfig{Storage: &blob.ConnectionInfo{Type: s3StorageType, Config: &conn}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(loc.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loc.StateDir, "production.config"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	got, ok := a.LastConnected(loc)
	if !ok || got != want {
		t.Fatalf("LastConnected = %+v (%v), want %+v", got, ok, want)
	}

	other := loc
	other.S3.Bucket = "typo-backups"
	typo, err := a.PlaceOf(other)
	if err != nil {
		t.Fatal(err)
	}
	if typo == got {
		t.Fatal("a typed bucket reads as the one the repository was last opened in")
	}
}
