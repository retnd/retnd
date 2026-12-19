package service

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const bucketSetID = "offsite-src/offsite-tree"

const bucketSetUUID = "7c1f0a52-3e4b-4d6a-9b8c-1d2e3f405162"

type bucketDeployment struct {
	configPath string
	passphrase string
	creds      string
}

func writeBucketDomainDeployment(t *testing.T, endpoint string) bucketDeployment {
	t.Helper()
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	if err := os.MkdirAll(tree, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "a.txt"), []byte("a file bound for a bucket"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := bucketDeployment{
		configPath: filepath.Join(dir, "config.yaml"),
		passphrase: filepath.Join(dir, "repo.passphrase"),
		creds:      filepath.Join(dir, "bucket.creds"),
	}
	if err := os.WriteFile(d.passphrase, []byte("bucket-domain-passphrase-1705-not-a-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.creds, []byte("[default]\naws_access_key_id = AKIA1705CANARYKEYID\naws_secret_access_key = canary-1705-secret-access-key-not-real\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	content := "poll_interval: 15m\n" +
		"state:\n  database: " + filepath.Join(dir, "state.db") + "\n" +
		"capacity:\n  backup_root: " + filepath.Join(dir, "backups") + "\n" +
		"incremental_engine:\n  enabled: true\n" +
		"storage_mediums:\n" +
		"  - id: offsite_s3\n" +
		"    type: s3\n" +
		"    region: us-east-1\n" +
		"    endpoint: " + endpoint + "\n" +
		"    bucket: nas-backups\n" +
		"    prefix: retnd\n" +
		"    credentials:\n      file: " + d.creds + "\n" +
		"  - id: second_s3\n" +
		"    type: s3\n" +
		"    region: us-east-1\n" +
		"    endpoint: " + endpoint + "\n" +
		"    bucket: second-bucket\n" +
		"    credentials:\n      file: " + d.creds + "\n" +
		"repository_domains:\n" +
		"  - id: offsite\n" +
		"    description: Off-site snapshots\n" +
		"    isolation: isolated\n" +
		"    medium: offsite_s3\n" +
		"    passphrase:\n      file: " + d.passphrase + "\n" +
		"sources:\n" +
		"  - id: offsite-src\n" +
		"    backup_sets:\n" +
		"      - id: offsite-tree\n" +
		"        engine: kopia\n" +
		"        uuid: " + bucketSetUUID + "\n" +
		"        repository_domain: offsite\n" +
		"        source_consistency: live_best_effort\n" +
		"        verification_level: structural\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: " + tree + "\n" +
		"        stale_after: 24h\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	if err := os.WriteFile(d.configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func closedEndpoint(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

func seedCommittedSnapshot(t *testing.T, svc *BackupService, domain string) {
	t.Helper()
	ctx := context.Background()
	set, err := model.ParseBackupSetID(bucketSetID)
	if err != nil {
		t.Fatal(err)
	}
	runID := "run_seeded_1705"
	if _, err := svc.journal.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID:             runID,
		IdempotencyKey:    "seed:" + runID,
		Set:               set,
		SetUUID:           bucketSetUUID,
		Engine:            string(model.EngineKopia),
		Domain:            domain,
		SourceIdentity:    "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		ConsistencyMode:   "live_best_effort",
		VerificationLevel: "structural",
		StartedAt:         time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BeginSnapshotRun: %v", err)
	}
	snapshotID := "k1705seededmanifest"
	for _, phase := range []state.SnapshotPhase{state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted} {
		upd := state.SnapshotRunUpdate{At: time.Now().UTC()}
		if phase == state.PhaseManifestCommitted {
			upd.SnapshotID = &snapshotID
		}
		if err := svc.journal.AdvanceSnapshotRun(ctx, runID, phase, upd); err != nil {
			t.Fatalf("AdvanceSnapshotRun(%s): %v", phase, err)
		}
	}
	held, err := svc.journal.DomainHasSnapshot(ctx, domain)
	if err != nil || !held {
		t.Fatalf("the seeded snapshot does not count as one the domain holds: %v %v", held, err)
	}
}

func runBucketCycle(t *testing.T, svc *BackupService) error {
	t.Helper()
	report := svc.state.Load().inner.RunCycle(context.Background())
	for _, set := range report.Sets {
		if set.Set.String() != bucketSetID {
			continue
		}
		if set.Err != nil {
			return set.Err
		}
		if set.Snapshot == nil {
			return errors.New("the bucket domain's set ran no snapshot pass")
		}
		if set.Snapshot.Err != nil {
			return set.Snapshot.Err
		}
		if !set.Snapshot.Succeeded() {
			return errors.New("the bucket domain's set produced no restore point")
		}
		return nil
	}
	t.Fatalf("the cycle did not run %s", bucketSetID)
	return nil
}

func movedBucketSpec(d bucketDeployment, endpoint string) StorageMediumSpec {
	return StorageMediumSpec{
		ID:                  "offsite_s3",
		Type:                "s3",
		Region:              "us-east-1",
		Endpoint:            endpoint,
		Bucket:              "moved-bucket",
		Prefix:              "retnd",
		Credentials:         StorageMediumCredentials{File: d.creds},
		SkipConnectionCheck: true,
	}
}

func TestBucketDomain_AnUnreachableBucketIsFailingAndNothingIsCreated_1705(t *testing.T) {
	endpoint := closedEndpoint(t)
	d := writeBucketDomainDeployment(t, endpoint)
	var log bytes.Buffer
	svc := reopenLogging(t, d.configPath, &log)

	err := runBucketCycle(t, svc)
	if err == nil {
		t.Fatal("a run into a bucket that does not answer produced a restore point")
	}
	if strings.Contains(err.Error(), "creating repository") {
		t.Errorf("the run read a bucket that never answered as an empty one and tried to create a repository in it: %v", err)
	}
	held, herr := svc.journal.DomainHasSnapshot(context.Background(), "offsite")
	if herr != nil || held {
		t.Errorf("after a run into an unreachable bucket the catalog says the domain holds a snapshot: %v %v", held, herr)
	}

	got := repositoryNamed(t, svc, "offsite")
	if got.Reachable {
		t.Errorf("a bucket nothing answers for reads as reachable: %+v", got)
	}
	if got.State != "FAILING" {
		t.Errorf("a bucket nothing answers for reads %s, want FAILING: %q", got.State, got.Detail)
	}
	if strings.Contains(got.Detail, "holds no repository") {
		t.Errorf("an unreachable bucket is reported as an empty one: %q", got.Detail)
	}
	for _, secret := range []string{"AKIA1705CANARYKEYID", "canary-1705-secret-access-key-not-real", "bucket-domain-passphrase-1705-not-a-secret"} {
		if strings.Contains(log.String(), secret) || strings.Contains(err.Error(), secret) || strings.Contains(got.Detail, secret) {
			t.Errorf("a credential reached a log line, a run error or a health detail: %q", secret)
		}
	}
}

func TestBucketDomain_TheLocationIsFixedOnceTheDomainHoldsASnapshot_1705(t *testing.T) {
	endpoint := closedEndpoint(t)
	d := writeBucketDomainDeployment(t, endpoint)
	svc := reopen(t, d.configPath)
	seedCommittedSnapshot(t, svc, "offsite")
	ctx := context.Background()
	before := readFileForTest(t, d.configPath)

	_, err := svc.UpdateStorageMedium(ctx, movedBucketSpec(d, endpoint))
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("moving the bucket of a domain that holds a snapshot = %v, want ErrInvalidRequest", err)
	}
	for _, want := range []string{"offsite", "holds snapshots", "second history", "no record of where it last opened"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "Keep it in") {
		t.Errorf("with no record of where the repository was last opened, the refusal still tells the operator where to keep it: %v", err)
	}
	if readFileForTest(t, d.configPath) != before {
		t.Error("a refused move rewrote config.yaml")
	}

	edited := strings.Replace(before, "    medium: offsite_s3\n", "    medium: second_s3\n", 1)
	if edited == before {
		t.Fatal("the hand edit this test relies on changed nothing")
	}
	if err := os.WriteFile(d.configPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateRepositoryDomain(ctx, CreateRepositoryDomainRequest{
		ID:         "spare",
		Isolation:  "isolated",
		Passphrase: RepositoryPassphraseRef{File: d.passphrase},
	})
	if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "offsite") {
		t.Fatalf("a write over a hand edit that moved a domain holding snapshots = %v, want ErrInvalidRequest naming offsite", err)
	}
	if readFileForTest(t, d.configPath) != edited {
		t.Error("the refused write persisted a configuration")
	}
}

func TestBucketDomain_ADomainWithNoSnapshotYetCanStillMove_1705(t *testing.T) {
	endpoint := closedEndpoint(t)
	d := writeBucketDomainDeployment(t, endpoint)
	svc := reopen(t, d.configPath)
	if _, err := svc.UpdateStorageMedium(context.Background(), movedBucketSpec(d, endpoint)); err != nil {
		t.Fatalf("moving the bucket of a domain that holds nothing yet = %v, want it accepted", err)
	}
	if !strings.Contains(readFileForTest(t, d.configPath), "bucket: moved-bucket") {
		t.Error("the accepted move did not reach config.yaml")
	}
}

func TestBucketDomain_RemovingAMediumADomainNamesIsRefused_1705(t *testing.T) {
	for _, withSnapshot := range []bool{false, true} {
		name := "before any snapshot"
		if withSnapshot {
			name = "with a snapshot"
		}
		t.Run(name, func(t *testing.T) {
			d := writeBucketDomainDeployment(t, closedEndpoint(t))
			svc := reopen(t, d.configPath)
			if withSnapshot {
				seedCommittedSnapshot(t, svc, "offsite")
			}
			before := readFileForTest(t, d.configPath)
			err := svc.RemoveStorageMedium(context.Background(), "offsite_s3")
			if !errors.Is(err, ErrStorageMediumInUse) {
				t.Fatalf("removing the medium a domain names = %v, want ErrStorageMediumInUse", err)
			}
			if !strings.Contains(err.Error(), "repository domain offsite") {
				t.Errorf("the refusal does not name the domain stored there: %v", err)
			}
			if readFileForTest(t, d.configPath) != before {
				t.Error("a refused removal rewrote config.yaml")
			}
			if err := svc.RemoveStorageMedium(context.Background(), "second_s3"); err != nil {
				t.Errorf("removing a medium no domain names = %v, want it accepted", err)
			}
		})
	}
}

func TestBucketDomain_NoConfigWriteAdoptsAHandEditThatMovedADomainHoldingSnapshots_1705(t *testing.T) {
	interval := 20 * time.Minute
	writes := []struct {
		name  string
		write func(*BackupService) error
	}{
		{"a settings write", func(svc *BackupService) error {
			_, err := svc.UpdateSettings(context.Background(), UpdateSettingsRequest{Service: &ServiceUpdate{PollInterval: &interval}})
			return err
		}},
		{"a backup set enable write", func(svc *BackupService) error {
			_, err := svc.SetBackupSetEnabled(context.Background(), bucketSetID, false)
			return err
		}},
	}
	for _, w := range writes {
		t.Run(w.name, func(t *testing.T) {
			d := writeBucketDomainDeployment(t, closedEndpoint(t))
			svc := reopen(t, d.configPath)
			seedCommittedSnapshot(t, svc, "offsite")
			before := readFileForTest(t, d.configPath)
			edited := strings.Replace(before, "    medium: offsite_s3\n", "    medium: second_s3\n", 1)
			if edited == before {
				t.Fatal("the hand edit this test relies on changed nothing")
			}
			if err := os.WriteFile(d.configPath, []byte(edited), 0o600); err != nil {
				t.Fatal(err)
			}
			err := w.write(svc)
			if !errors.Is(err, ErrInvalidRequest) || !strings.Contains(err.Error(), "offsite") {
				t.Errorf("%s over a hand edit that moved a domain holding snapshots = %v, want ErrInvalidRequest naming offsite", w.name, err)
			}
			if got := svc.state.Load().inner.Config.RepositoryDomains[0].Medium; got != "offsite_s3" {
				t.Errorf("%s made the running service adopt medium %q for a domain whose snapshots are in offsite_s3", w.name, got)
			}
			if readFileForTest(t, d.configPath) != edited {
				t.Errorf("%s persisted a configuration over the hand edit", w.name)
			}
		})
	}
}

func writeLastConnectedBucket(t *testing.T, d bucketDeployment, endpoint, bucket string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(d.configPath), "backups", ".retnd", "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"storage":{"type":"retnd-s3","config":{"bucket":"` + bucket + `","prefix":"retnd/.retnd/repositories/offsite/","endpoint":"` + strings.TrimPrefix(endpoint, "http://") + `","doNotUseTLS":true,"region":"us-east-1","credentialsHandle":""}}}`
	if err := os.WriteFile(filepath.Join(dir, "offsite.config"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBucketDomain_ABucketPutBackAfterARestartOverAHandEditIsAccepted_1705(t *testing.T) {
	endpoint := closedEndpoint(t)
	d := writeBucketDomainDeployment(t, endpoint)
	seedCommittedSnapshot(t, reopen(t, d.configPath), "offsite")
	writeLastConnectedBucket(t, d, endpoint, "nas-backups")
	ctx := context.Background()

	before := readFileForTest(t, d.configPath)
	edited := strings.Replace(before, "    bucket: nas-backups\n", "    bucket: typo-bucket\n", 1)
	if edited == before {
		t.Fatal("the hand edit this test relies on changed nothing")
	}
	if err := os.WriteFile(d.configPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	restarted := reopen(t, d.configPath)

	_, err := restarted.UpdateStorageMedium(ctx, movedBucketSpec(d, endpoint))
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("moving a domain that holds snapshots to a third bucket = %v, want ErrInvalidRequest", err)
	}
	if !strings.Contains(err.Error(), "last opened its repository in bucket nas-backups") {
		t.Errorf("the refusal does not name the bucket this deployment last opened the repository in: %v", err)
	}
	if strings.Contains(err.Error(), "snapshots in bucket typo-bucket") {
		t.Errorf("the refusal says the snapshots are in the bucket a hand edit typed: %v", err)
	}

	back := movedBucketSpec(d, endpoint)
	back.Bucket = "nas-backups"
	if _, err := restarted.UpdateStorageMedium(ctx, back); err != nil {
		t.Fatalf("putting the bucket back where this deployment last opened the repository, after a restart over a hand edit, = %v, want it accepted", err)
	}
	if !strings.Contains(readFileForTest(t, d.configPath), "    bucket: nas-backups\n") {
		t.Error("the accepted write did not put the bucket back in config.yaml")
	}
}
