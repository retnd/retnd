package miniointegration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/service"
	"github.com/retnd/retnd/core/tests/machines"
)

const (
	bucketDomainFiles    = 200
	bucketDomainFileSize = 64 << 10
	bucketDomainTree     = int64(bucketDomainFiles * bucketDomainFileSize)
	bucketDomainSet      = "offsite-src/offsite-tree"
	bucketDomainPass     = "bucket-domain-passphrase-1705-not-a-secret"
)

type cuttableLink struct {
	t        *testing.T
	listener net.Listener
	target   string
	endpoint string

	mu       sync.Mutex
	conns    map[net.Conn]struct{}
	cut      atomic.Bool
	budget   atomic.Int64
	upstream atomic.Int64
}

func startCuttableLink(t *testing.T, endpoint string) *cuttableLink {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatalf("parsing the medium endpoint %q: %v", endpoint, err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	link := &cuttableLink{t: t, listener: l, target: u.Host, endpoint: "http://" + l.Addr().String(), conns: map[net.Conn]struct{}{}}
	link.budget.Store(-1)
	go link.accept()
	t.Cleanup(func() {
		_ = l.Close()
		link.dropAll()
	})
	return link
}

func (l *cuttableLink) accept() {
	for {
		client, err := l.listener.Accept()
		if err != nil {
			return
		}
		if l.cut.Load() {
			_ = client.Close()
			continue
		}
		server, err := net.DialTimeout("tcp", l.target, 5*time.Second)
		if err != nil {
			_ = client.Close()
			continue
		}
		l.track(client, server)
		go l.pipe(server, client, true)
		go l.pipe(client, server, false)
	}
}

func (l *cuttableLink) track(conns ...net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range conns {
		l.conns[c] = struct{}{}
	}
}

func (l *cuttableLink) pipe(dst, src net.Conn, upstream bool) {
	defer func() {
		_ = dst.Close()
		_ = src.Close()
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if l.cut.Load() {
				return
			}
			if upstream {
				sent := l.upstream.Add(int64(n))
				if b := l.budget.Load(); b >= 0 && sent >= b {
					l.cutNow()
					return
				}
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (l *cuttableLink) cutAfter(bytes int64) {
	l.upstream.Store(0)
	l.budget.Store(bytes)
}

func (l *cuttableLink) cutNow() {
	l.cut.Store(true)
	l.dropAll()
}

func (l *cuttableLink) restore() {
	l.budget.Store(-1)
	l.cut.Store(false)
}

func (l *cuttableLink) dropAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for c := range l.conns {
		_ = c.Close()
		delete(l.conns, c)
	}
}

func writeBucketDomainTree(t *testing.T, dir string) {
	t.Helper()
	for i := range bucketDomainFiles {
		rewriteBucketDomainFile(t, dir, i)
	}
}

func bucketDomainRel(i int) string {
	return filepath.Join(fmt.Sprintf("d%02d", i%8), fmt.Sprintf("f%03d.bin", i))
}

func rewriteBucketDomainFile(t *testing.T, dir string, i int) {
	t.Helper()
	path := filepath.Join(dir, bucketDomainRel(i))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, bucketDomainFileSize)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeBucketDomainConfig(t *testing.T, dir, endpoint, region, bucket, credentials, tree string) string {
	t.Helper()
	passphrase := filepath.Join(dir, "repo.passphrase")
	if err := os.WriteFile(passphrase, []byte(bucketDomainPass), 0o600); err != nil {
		t.Fatal(err)
	}
	content := "poll_interval: 15m\n" +
		"state:\n  database: " + filepath.Join(dir, "state.db") + "\n" +
		"capacity:\n  backup_root: " + filepath.Join(dir, "backups") + "\n" +
		"incremental_engine:\n  enabled: true\n" +
		"storage_mediums:\n" +
		"  - id: offsite_s3\n" +
		"    type: s3\n" +
		"    region: " + region + "\n" +
		"    endpoint: " + endpoint + "\n" +
		"    bucket: " + bucket + "\n" +
		"    prefix: retnd\n" +
		"    credentials:\n      file: " + credentials + "\n" +
		"repository_domains:\n" +
		"  - id: offsite\n" +
		"    description: Off-site snapshots\n" +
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
		"        remote_path: " + tree + "\n" +
		"        stale_after: 24h\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func awaitOperation(t *testing.T, svc *service.BackupService, id string, limit time.Duration) service.Operation {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		op, err := svc.GetOperation(context.Background(), id)
		if err != nil {
			t.Fatalf("GetOperation(%s): %v", id, err)
		}
		if op.Status == "completed" || op.Status == "failed" {
			return op
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation %s is still %s after %s", id, op.Status, limit)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func runBucketDomainCycle(t *testing.T, svc *service.BackupService, key string) service.Snapshot {
	t.Helper()
	ctx := context.Background()
	before := map[string]bool{}
	existing, err := svc.ListSnapshots(ctx, bucketDomainSet)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	for _, s := range existing {
		before[s.RunID] = true
	}
	op, err := svc.SubmitRunCycle(ctx, service.RunCycleRequest{IdempotencyKey: key, Actor: "miniointegration", ConfigRevision: svc.ConfigRevision()})
	if err != nil {
		t.Fatalf("SubmitRunCycle: %v", err)
	}
	awaitOperation(t, svc, op.ID, 10*time.Minute)
	after, err := svc.ListSnapshots(ctx, bucketDomainSet)
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	for _, s := range after {
		if !before[s.RunID] {
			return s
		}
	}
	t.Fatalf("cycle %s recorded no snapshot run for %s", key, bucketDomainSet)
	return service.Snapshot{}
}

func bucketDomainHealth(t *testing.T, svc *service.BackupService) service.RepositoryHealth {
	t.Helper()
	report, err := svc.ListRepositories(context.Background())
	if err != nil {
		t.Fatalf("ListRepositories: %v", err)
	}
	for _, r := range report.Repositories {
		if r.Domain == "offsite" {
			return r
		}
	}
	t.Fatalf("ListRepositories does not report offsite: %+v", report.Repositories)
	return service.RepositoryHealth{}
}

func bucketRunWritten(s service.Snapshot) int64 {
	if s.RepositoryBytesWritten == nil {
		return -1
	}
	return *s.RepositoryBytesWritten
}

func TestABucketBackedRepositoryDomain_1705(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	ctx := context.Background()
	medium := fixture.NewBucket(t)
	link := startCuttableLink(t, fixture.Endpoint)

	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	writeBucketDomainTree(t, tree)
	configPath := writeBucketDomainConfig(t, dir, link.endpoint, fixture.Region, medium.Bucket, fixture.CredentialsFile, tree)

	var log bytes.Buffer
	svc, closeSvc, err := service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: &log})
	if err != nil {
		t.Fatalf("opening a deployment whose domain names an s3 medium: %v", err)
	}
	t.Cleanup(func() { _ = closeSvc() })
	var said []string
	keep := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		said = append(said, string(raw))
	}

	first := runBucketDomainCycle(t, svc, "bucket-1705-a")
	keep(first)
	if !first.Succeeded {
		t.Fatalf("the first run into the bucket-backed domain ended %s", first.Phase)
	}
	objects, err := rclone.New().ListObjects(ctx, medium, "")
	if err != nil {
		t.Fatalf("listing the bucket: %v", err)
	}
	if len(objects) == 0 {
		t.Fatal("the first run succeeded and the bucket is empty, so the repository is somewhere else")
	}
	var bytesAfterFirst int64
	for _, o := range objects {
		if !strings.HasPrefix(o.Key, "retnd/.retnd/repositories/offsite/") {
			t.Errorf("the repository wrote %q, outside retnd/.retnd/repositories/offsite/", o.Key)
		}
		bytesAfterFirst += o.Size
	}
	if bytesAfterFirst < bucketDomainTree {
		t.Errorf("the bucket holds %d bytes after a first run over a %d byte incompressible tree", bytesAfterFirst, bucketDomainTree)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", ".retnd", "repositories", "offsite")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a bucket-backed domain also has a repository under the backup root: %v", err)
	}

	changed := int64(0)
	for i := 0; i < bucketDomainFiles/100; i++ {
		rewriteBucketDomainFile(t, tree, i*37%bucketDomainFiles)
		changed += bucketDomainFileSize
	}
	second := runBucketDomainCycle(t, svc, "bucket-1705-b")
	keep(second)
	if !second.Succeeded {
		t.Fatalf("the second run ended %s", second.Phase)
	}
	_, bytesAfterSecond := bucketContents(t, medium)
	growth := bytesAfterSecond - bytesAfterFirst
	low, high := changed/2, 3*bucketDomainTree/100
	if growth < low || growth > high {
		t.Errorf("one per cent of the tree changed (%d bytes) and the bucket grew by %d; want between %d and %d", changed, growth, low, high)
	}
	if w := bucketRunWritten(second); w < low || w > high {
		t.Errorf("the catalog records the second run as writing %d bytes; want between %d and %d", w, low, high)
	}
	t.Logf("bucket domain: tree %d bytes, first run left %d in the bucket, second run changed %d, bucket grew %d, catalog says %d", bucketDomainTree, bytesAfterFirst, changed, growth, bucketRunWritten(second))

	for i := 0; i < bucketDomainFiles/10; i++ {
		rewriteBucketDomainFile(t, tree, (i*11+5)%bucketDomainFiles)
	}
	link.cutAfter(256 << 10)
	cut := runBucketDomainCycle(t, svc, "bucket-1705-c")
	keep(cut)
	if cut.Succeeded || cut.Phase == "SUCCESS" {
		t.Fatalf("a run whose network was cut mid-upload ended %s", cut.Phase)
	}
	during := bucketDomainHealth(t, svc)
	keep(during)
	if during.Reachable || during.State != "FAILING" {
		t.Errorf("with the network cut the bucket reads reachable=%v %s, want unreachable and FAILING: %q", during.Reachable, during.State, during.Detail)
	}
	if strings.Contains(during.Detail, "holds no repository") {
		t.Errorf("a cut network reads as an empty repository: %q", during.Detail)
	}

	link.restore()
	next := runBucketDomainCycle(t, svc, "bucket-1705-d")
	keep(next)
	if !next.Succeeded {
		t.Fatalf("the run after the network came back ended %s", next.Phase)
	}
	runs, err := svc.ListSnapshots(ctx, bucketDomainSet)
	if err != nil {
		t.Fatal(err)
	}
	keep(runs)
	for _, r := range runs {
		switch r.Phase {
		case "SUCCESS", "FAILED":
		default:
			t.Errorf("after the next run, run %s is still %s; reconciliation should have settled it", r.RunID, r.Phase)
		}
		if r.RunID == cut.RunID && r.Phase != "FAILED" {
			t.Errorf("the cut run reads %s after reconciliation, want FAILED", r.Phase)
		}
	}
	after := bucketDomainHealth(t, svc)
	keep(after)
	if !after.Reachable || !after.Writable {
		t.Errorf("once the network is back the bucket reads %+v", after)
	}

	target := filepath.Join(t.TempDir(), "restored")
	op, err := svc.SubmitSnapshotRestore(ctx, service.SnapshotRestoreRequest{
		Actor:          "miniointegration",
		IdempotencyKey: "bucket-1705-restore",
		ConfigRevision: svc.ConfigRevision(),
		BackupSetID:    bucketDomainSet,
		TargetPath:     target,
	})
	if err != nil {
		t.Fatalf("SubmitSnapshotRestore: %v", err)
	}
	done := awaitOperation(t, svc, op.ID, 10*time.Minute)
	keep(done)
	if done.Status != "completed" {
		t.Fatalf("the restore out of the bucket ended %s: %s", done.Status, done.Error)
	}
	want, got := hashTree(t, tree), hashTree(t, target)
	if len(got) != len(want) {
		t.Errorf("the restore brought back %d files; the source holds %d", len(got), len(want))
	}
	for rel, sum := range want {
		if got[rel] != sum {
			t.Errorf("%s restored out of the bucket differs from the source", rel)
		}
	}

	m, err := svc.RepositoryMaintenanceState(ctx, "offsite")
	if err != nil {
		t.Fatalf("RepositoryMaintenanceState: %v", err)
	}
	keep(service.RepositoryMaintenanceWire(m))
	report, err := svc.ListRepositories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keep(service.RepositoriesWire(report))
	ops, err := svc.ListOperations(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	keep(ops)

	surfaces := map[string][]byte{"the structured log": log.Bytes(), "what the service answered with": []byte(strings.Join(said, "\n"))}
	for name, raw := range surfaces {
		for _, secret := range []string{fixture.AccessKeyID, fixture.SecretAccessKey, bucketDomainPass} {
			if secret == "" {
				t.Fatal("a secret this scan looks for is empty, so the scan proves nothing")
			}
			if bytes.Contains(raw, []byte(secret)) {
				t.Errorf("a bucket credential or the repository passphrase reached %s", name)
			}
		}
	}
}

func TestABucketBackedDomainIsNeverCreatedWhereItsHistoryIsNot_1705(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	ctx := context.Background()
	medium := fixture.NewBucket(t)
	other := fixture.NewBucket(t)

	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	writeBucketDomainTree(t, tree)
	configPath := writeBucketDomainConfig(t, dir, fixture.Endpoint, fixture.Region, medium.Bucket, fixture.CredentialsFile, tree)
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	svc, closeSvc, err := service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: &log})
	if err != nil {
		t.Fatalf("opening a deployment whose domain names an s3 medium: %v", err)
	}
	first := runBucketDomainCycle(t, svc, "bucket-1745-first")
	if !first.Succeeded {
		t.Fatalf("the first run into the bucket-backed domain ended %s", first.Phase)
	}
	if err := closeSvc(); err != nil {
		t.Fatal(err)
	}
	objectsBefore, bytesBefore := bucketContents(t, medium)

	refused := filepath.Join(dir, "refused.creds")
	if err := os.WriteFile(refused, []byte("[default]\naws_access_key_id = "+fixture.AccessKeyID+"\naws_secret_access_key = refused-1745-not-the-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var said []string
	cases := []struct {
		name, from, to string
		notEmpty       bool
	}{
		{"a credential the bucket refuses", "file: " + fixture.CredentialsFile, "file: " + refused, true},
		{"a bucket that does not exist", "bucket: " + medium.Bucket + "\n", "bucket: " + medium.Bucket + "-gone\n", false},
		{"a prefix typo the bucket lists nothing under", "prefix: retnd\n", "prefix: retdn\n", false},
		{"a hand edit that moved the domain to an empty bucket", "bucket: " + medium.Bucket + "\n", "bucket: " + other.Bucket + "\n", false},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			edited := strings.Replace(string(original), c.from, c.to, 1)
			if edited == string(original) {
				t.Fatal("the edit this case relies on changed nothing")
			}
			if err := os.WriteFile(configPath, []byte(edited), 0o600); err != nil {
				t.Fatal(err)
			}
			svc, closeSvc, err := service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: &log})
			if err != nil {
				t.Fatalf("opening the edited deployment: %v", err)
			}
			defer func() { _ = closeSvc() }()

			op, err := svc.SubmitRunCycle(ctx, service.RunCycleRequest{IdempotencyKey: fmt.Sprintf("bucket-1745-case-%d", i), Actor: "miniointegration", ConfigRevision: svc.ConfigRevision()})
			if err != nil {
				t.Fatalf("SubmitRunCycle: %v", err)
			}
			said = append(said, fmt.Sprintf("%+v", awaitOperation(t, svc, op.ID, 10*time.Minute)))
			runs, err := svc.ListSnapshots(ctx, bucketDomainSet)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range runs {
				said = append(said, fmt.Sprintf("%+v", r))
				if r.Succeeded && r.RunID != first.RunID {
					t.Errorf("run %s produced a restore point somewhere the domain's history is not", r.RunID)
				}
			}
			h := bucketDomainHealth(t, svc)
			said = append(said, fmt.Sprintf("%+v", h))
			t.Logf("%s: %s reachable=%v %q", c.name, h.State, h.Reachable, h.Detail)
			if h.State != "FAILING" {
				t.Errorf("%s reads %s, want FAILING: %q", c.name, h.State, h.Detail)
			}
			if c.notEmpty && (h.Reachable || strings.Contains(h.Detail, "holds no repository")) {
				t.Errorf("%s reads as a bucket that answered and holds no repository: %q", c.name, h.Detail)
			}
			if n, _ := bucketContents(t, other); n != 0 {
				t.Errorf("%s left %d objects in a bucket the domain never lived in", c.name, n)
			}
			if n, size := bucketContents(t, medium); n != objectsBefore || size != bytesBefore {
				t.Errorf("%s changed the bucket the history is in: %d objects, %d bytes before, %d and %d after", c.name, objectsBefore, bytesBefore, n, size)
			}
		})
	}

	if err := os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	svc, closeSvc, err = service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: &log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeSvc() })
	back := runBucketDomainCycle(t, svc, "bucket-1745-back")
	if !back.Succeeded {
		t.Fatalf("with the configuration put back, the next run ended %s", back.Phase)
	}
	if n, _ := bucketContents(t, medium); n < objectsBefore {
		t.Errorf("the bucket holds %d objects after the configuration was put back, %d before", n, objectsBefore)
	}

	exposition, err := svc.HealthExposition(ctx, "test", "test")
	if err != nil {
		t.Fatalf("HealthExposition: %v", err)
	}
	activity, _, err := svc.ListActivity(ctx, 500, "")
	if err != nil {
		t.Fatalf("ListActivity: %v", err)
	}
	surfaces := map[string][]byte{
		"the structured log":             log.Bytes(),
		"what the service answered with": []byte(strings.Join(said, "\n")),
		"the metrics exposition":         []byte(exposition),
		"the activity feed":              []byte(fmt.Sprintf("%+v", activity)),
	}
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || path == refused || path == filepath.Join(dir, "repo.passphrase") || strings.HasPrefix(path, tree) {
			return walkErr
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		surfaces[path] = raw
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, raw := range surfaces {
		for _, secret := range []string{fixture.AccessKeyID, fixture.SecretAccessKey, bucketDomainPass, "refused-1745-not-the-secret"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Errorf("a bucket credential or the repository passphrase reached %s", name)
			}
		}
	}
	t.Logf("canary scan: %d surfaces", len(surfaces))
}

func TestABucketPutBackAfterARestartOverAHandEditIsAccepted_1705(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	ctx := context.Background()
	medium := fixture.NewBucket(t)

	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	writeBucketDomainTree(t, tree)
	configPath := writeBucketDomainConfig(t, dir, fixture.Endpoint, fixture.Region, medium.Bucket, fixture.CredentialsFile, tree)

	svc, closeSvc, err := service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: io.Discard})
	if err != nil {
		t.Fatalf("opening the deployment: %v", err)
	}
	if first := runBucketDomainCycle(t, svc, "putback-1705-a"); !first.Succeeded {
		t.Fatalf("the first run into the bucket ended %s", first.Phase)
	}
	if err := closeSvc(); err != nil {
		t.Fatalf("closing the first process: %v", err)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), "    bucket: "+medium.Bucket+"\n", "    bucket: typo-"+medium.Bucket+"\n", 1)
	if edited == string(raw) {
		t.Fatal("the hand edit this test relies on changed nothing")
	}
	if err := os.WriteFile(configPath, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}

	restarted, closeRestarted, err := service.OpenWith(ctx, configPath, service.OpenOptions{LogTo: io.Discard})
	if err != nil {
		t.Fatalf("restarting over the hand edit: %v", err)
	}
	t.Cleanup(func() { _ = closeRestarted() })

	op, err := restarted.SubmitRunCycle(ctx, service.RunCycleRequest{IdempotencyKey: "putback-1705-b", Actor: "miniointegration", ConfigRevision: restarted.ConfigRevision()})
	if err != nil {
		t.Fatalf("SubmitRunCycle: %v", err)
	}
	awaitOperation(t, restarted, op.ID, 10*time.Minute)
	runs, err := restarted.ListSnapshots(ctx, bucketDomainSet)
	if err != nil {
		t.Fatal(err)
	}
	succeeded := 0
	for _, r := range runs {
		if r.Succeeded {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("after a run into the typed bucket the set has %d restore points, want the first run's one", succeeded)
	}

	if _, err := restarted.UpdateStorageMedium(ctx, service.StorageMediumSpec{
		ID:                  "offsite_s3",
		Type:                "s3",
		Region:              fixture.Region,
		Endpoint:            fixture.Endpoint,
		Bucket:              medium.Bucket,
		Prefix:              "retnd",
		Credentials:         service.StorageMediumCredentials{File: fixture.CredentialsFile},
		SkipConnectionCheck: true,
	}); err != nil {
		t.Fatalf("putting the bucket back where the snapshots are, after a restart over a hand edit, = %v, want it accepted", err)
	}
	if again := runBucketDomainCycle(t, restarted, "putback-1705-c"); !again.Succeeded {
		t.Errorf("the run after the bucket was put back ended %s", again.Phase)
	}
}
