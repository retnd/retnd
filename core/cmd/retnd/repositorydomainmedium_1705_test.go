package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const bucketDomainSetUUID = "7c1f0a52-3e4b-4d6a-9b8c-1d2e3f405162"

func aBucketDomainDeployment(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tree := filepath.Join(dir, "tree")
	if err := os.MkdirAll(tree, 0o750); err != nil {
		t.Fatal(err)
	}
	passphrase := filepath.Join(dir, "repo.passphrase")
	creds := filepath.Join(dir, "bucket.creds")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(creds, []byte("[default]\naws_access_key_id = AKIA1705CLI\naws_secret_access_key = cli-1705-not-a-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	_ = l.Close()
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
		"    credentials:\n      file: " + creds + "\n" +
		"repository_domains:\n" +
		"  - id: offsite\n" +
		"    isolation: isolated\n" +
		"    medium: offsite_s3\n" +
		"    passphrase:\n      file: " + passphrase + "\n" +
		"  - id: production\n" +
		"    isolation: shared\n" +
		"    passphrase:\n      file: " + passphrase + "\n" +
		"sources:\n" +
		"  - id: offsite-src\n" +
		"    backup_sets:\n" +
		"      - id: offsite-tree\n" +
		"        engine: kopia\n" +
		"        uuid: " + bucketDomainSetUUID + "\n" +
		"        repository_domain: offsite\n" +
		"        source_consistency: live_best_effort\n" +
		"        verification_level: structural\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: " + tree + "\n" +
		"        stale_after: 24h\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n"
	configPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath
}

func seedBucketDomainSnapshot(t *testing.T, configPath string) {
	t.Helper()
	j, err := state.Open(t.Context(), filepath.Join(filepath.Dir(configPath), "state.db"))
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	defer func() { _ = j.Close() }()
	set, err := model.NewBackupSetID("offsite-src", "offsite-tree")
	if err != nil {
		t.Fatal(err)
	}
	runID := "run_bucket_1705"
	if _, err := j.BeginSnapshotRun(t.Context(), state.SnapshotRunRequest{
		RunID:             runID,
		IdempotencyKey:    "seed:" + runID,
		Set:               set,
		SetUUID:           bucketDomainSetUUID,
		Engine:            string(model.EngineKopia),
		Domain:            "offsite",
		SourceIdentity:    "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		ConsistencyMode:   "live_best_effort",
		VerificationLevel: "structural",
		StartedAt:         time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BeginSnapshotRun: %v", err)
	}
	snapshotID := "k1705climanifest"
	for _, phase := range []state.SnapshotPhase{state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted} {
		upd := state.SnapshotRunUpdate{At: time.Now().UTC()}
		if phase == state.PhaseManifestCommitted {
			upd.SnapshotID = &snapshotID
		}
		if err := j.AdvanceSnapshotRun(t.Context(), runID, phase, upd); err != nil {
			t.Fatalf("AdvanceSnapshotRun(%s): %v", phase, err)
		}
	}
}

func domainMediumIn(t *testing.T, configPath, domain string) string {
	t.Helper()
	var doc struct {
		Domains []struct {
			ID     string `yaml:"id"`
			Medium string `yaml:"medium"`
		} `yaml:"repository_domains"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, configPath)), &doc); err != nil {
		t.Fatalf("decoding %s: %v", configPath, err)
	}
	for _, d := range doc.Domains {
		if d.ID == domain {
			return d.Medium
		}
	}
	t.Fatalf("%s declares no domain %s", configPath, domain)
	return ""
}

type bucketRoute struct {
	name       string
	configPath string
	written    string
}

func bothBucketRoutes(t *testing.T, prepare func(t *testing.T, configPath string)) []bucketRoute {
	t.Helper()
	direct := aBucketDomainDeployment(t)
	if prepare != nil {
		prepare(t, direct)
	}
	cli := aBucketDomainDeployment(t)
	if prepare != nil {
		prepare(t, cli)
	}
	engineConfig := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(engineConfig, []byte(readFile(t, cli)), 0o600); err != nil {
		t.Fatal(err)
	}
	return []bucketRoute{
		{name: "direct", configPath: direct, written: direct},
		{name: "engine", configPath: cli, written: engineConfig},
	}
}

func onRoute(t *testing.T, r bucketRoute, args func(configPath string) []string) (int, string, string) {
	t.Helper()
	if r.name == "engine" {
		engine := startFakeEngine(t, r.written)
		engine.attach(t)
	}
	return runCaptured(t, args(r.configPath)...)
}

func TestRepositoryCreate_PutsADomainOnADeclaredMedium_1705(t *testing.T) {
	for _, r := range bothBucketRoutes(t, nil) {
		t.Run(r.name, func(t *testing.T) {
			passphrase := filepath.Join(filepath.Dir(r.configPath), "repo.passphrase")
			code, stdout, stderr := onRoute(t, r, func(configPath string) []string {
				return []string{"repository", "--config", configPath, "create", "vault", "--isolation", "isolated", "--passphrase-file", passphrase, "--medium", "offsite_s3"}
			})
			if code != exitOK {
				t.Fatalf("repository create --medium = %d\n%s%s", code, stdout, stderr)
			}
			if got := domainMediumIn(t, r.written, "vault"); got != "offsite_s3" {
				t.Errorf("the declared domain names medium %q, want offsite_s3", got)
			}
			if !strings.Contains(stdout, "offsite_s3") {
				t.Errorf("the create does not say which medium the repository will live on:\n%s", stdout)
			}
		})
	}
}

func TestRepositoryCreate_RefusesAMediumNobodyDeclared_1705(t *testing.T) {
	refusals := map[string]string{}
	for _, r := range bothBucketRoutes(t, nil) {
		t.Run(r.name, func(t *testing.T) {
			before := readFile(t, r.written)
			passphrase := filepath.Join(filepath.Dir(r.configPath), "repo.passphrase")
			code, _, stderr := onRoute(t, r, func(configPath string) []string {
				return []string{"repository", "--config", configPath, "create", "vault", "--isolation", "isolated", "--passphrase-file", passphrase, "--medium", "gone_s3"}
			})
			if code != exitFailure {
				t.Fatalf("repository create --medium gone_s3 = %d, want %d\n%s", code, exitFailure, stderr)
			}
			if !strings.Contains(stderr, "gone_s3") || !strings.Contains(stderr, "not declared") {
				t.Errorf("the refusal does not name the medium nobody declared:\n%s", stderr)
			}
			if readFile(t, r.written) != before {
				t.Error("a refused create rewrote config.yaml")
			}
			refusals[r.name] = stderr
		})
	}
	reason := strings.TrimPrefix(refusalReason(refusals["direct"]), "service: ")
	if reason == "" || !strings.Contains(refusals["engine"], reason) {
		t.Errorf("the routes refused for different reasons\ndirect: %s\nengine: %s", refusals["direct"], refusals["engine"])
	}
}

func TestBucketDomainRefusalsAreTheSameOnBothRoutes_1705(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(configPath string) []string
		want string
	}{
		{
			name: "remove the medium a domain names",
			args: func(configPath string) []string {
				return []string{"medium", "remove", "--config", configPath, "offsite_s3"}
			},
			want: "repository domain offsite",
		},
		{
			name: "move the bucket of a domain that holds a snapshot",
			args: func(configPath string) []string {
				return []string{"medium", "edit", "--config", configPath, "offsite_s3", "--bucket", "moved-bucket", "--no-verify"}
			},
			want: "second history",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refusals := map[string]string{}
			for _, r := range bothBucketRoutes(t, seedBucketDomainSnapshot) {
				before := readFile(t, r.written)
				code, stdout, stderr := onRoute(t, r, tc.args)
				if code != exitFailure {
					t.Fatalf("%s on the %s route = %d, want %d\n%s%s", tc.name, r.name, code, exitFailure, stdout, stderr)
				}
				if !strings.Contains(stderr, tc.want) {
					t.Errorf("the %s route's refusal does not say %q:\n%s", r.name, tc.want, stderr)
				}
				if readFile(t, r.written) != before {
					t.Errorf("the %s route rewrote config.yaml on a refusal", r.name)
				}
				refusals[r.name] = stderr
			}
			reason := strings.TrimPrefix(refusalReason(refusals["direct"]), "service: ")
			if reason == "" || !strings.Contains(refusals["engine"], reason) {
				t.Errorf("the routes refused for different reasons\ndirect: %s\nengine: %s", refusals["direct"], refusals["engine"])
			}
		})
	}
}

func TestRepositoryMaintenance_SaysWhatAFullPassCostsOnABucket_1705(t *testing.T) {
	configPath := aBucketDomainDeployment(t)
	code, stdout, stderr := runCaptured(t, "repository", "--config", configPath, "maintenance", "offsite")
	if code != exitOK {
		t.Fatalf("repository maintenance offsite = %d\n%s%s", code, stdout, stderr)
	}
	for _, want := range []string{"offsite_s3", "full pass lists", "billed per request", "quick pass"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the maintenance read of a bucket-backed domain does not say %q:\n%s", want, stdout)
		}
	}
	code, stdout, stderr = runCaptured(t, "repository", "--config", configPath, "maintenance", "production")
	if code != exitOK {
		t.Fatalf("repository maintenance production = %d\n%s%s", code, stdout, stderr)
	}
	if strings.Contains(stdout, "billed per request") {
		t.Errorf("a domain under the backup root is told about bucket requests:\n%s", stdout)
	}
}
