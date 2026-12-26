package miniointegration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/transport"
	"github.com/retnd/retnd/core/internal/transport/rclone"
	"github.com/retnd/retnd/core/tests/machines"
)

type retentionWorld1707 struct {
	t        *testing.T
	bin      string
	dir      string
	cfgPath  string
	bucket   transport.Medium
	fixtureC string
	endpoint string
	region   string
}

func (w *retentionWorld1707) writeConfig(monthlyKeep int) {
	w.t.Helper()
	cfg := "poll_interval: 15m\n" +
		"state:\n  database: " + filepath.Join(w.dir, "state.db") + "\n" +
		"sources:\n" +
		"  - id: production\n" +
		"    backup_sets:\n" +
		"      - id: postgres-primary\n" +
		"        remote:\n          type: local\n" +
		"        remote_path: " + filepath.Join(w.dir, "remote") + "\n" +
		"        local_path: " + filepath.Join(w.dir, "local") + "\n" +
		"        include:\n          - \"*.dump\"\n" +
		"        completion:\n          strategy: rename\n" +
		"        stale_after: 24h\n" +
		"storage_mediums:\n" +
		"  - id: offsite\n" +
		"    type: s3\n" +
		"    region: " + w.region + "\n" +
		"    endpoint: " + w.endpoint + "\n" +
		"    bucket: " + w.bucket.Bucket + "\n" +
		"    credentials:\n      file: " + w.fixtureC + "\n" +
		"retained_copy_encryption:\n  mode: required\n  key_provider:\n    managed: true\n" +
		"retention:\n  timezone: UTC\n  week_starts_on: monday\n  tiers:\n" +
		"    - name: daily\n      granularity: day\n      keep: 2\n" +
		"    - name: monthly\n      granularity: month\n      keep: " + itoa1707(monthlyKeep) + "\n      medium: offsite\n"
	if err := os.WriteFile(w.cfgPath, []byte(cfg), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func itoa1707(n int) string {
	return strconv.Itoa(n)
}

func (w *retentionWorld1707) run(args ...string) runResult {
	w.t.Helper()
	full := append([]string{args[0], "--config", w.cfgPath}, args[1:]...)
	res := runRetnd(w.t, w.bin, full...)
	w.t.Logf("retnd %s -> exit %d\n%s%s", strings.Join(args, " "), res.Exit, trimLog1707(res.Stdout), trimLog1707(res.Stderr))
	return res
}

func trimLog1707(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "{") || strings.TrimSpace(l) == "" {
			continue
		}
		keep = append(keep, l)
	}
	return strings.Join(keep, "\n") + "\n"
}

func (w *retentionWorld1707) states() map[string]string {
	w.t.Helper()
	res := runRetnd(w.t, w.bin, "artifacts", "--config", w.cfgPath)
	out := map[string]string{}
	for _, l := range strings.Split(res.Stdout, "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && strings.HasPrefix(f[0], "production/postgres-primary/") {
			out[strings.TrimPrefix(f[0], "production/postgres-primary/")] = f[1]
		}
	}
	w.t.Logf("artifacts: %v", out)
	return out
}

func TestBlackBox_RetentionDeletedMediumCopyIsNotLostWithAnEncryptedCopyBesideIt_1707(t *testing.T) {
	fixture := machines.Start(t).Medium(t)
	bin := builtRetnd(t)
	bucket := fixture.NewBucket(t)
	w := &retentionWorld1707{t: t, bin: bin, dir: t.TempDir(), bucket: bucket, fixtureC: fixture.CredentialsFile, endpoint: fixture.Endpoint, region: fixture.Region}
	w.cfgPath = filepath.Join(w.dir, "config.yaml")
	for _, d := range []string{"remote", "local"} {
		if err := os.MkdirAll(filepath.Join(w.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, days := range map[string]int{"today.dump": 0, "month.dump": 40, "ancient.dump": 800} {
		p := filepath.Join(w.dir, "remote", name)
		if err := os.WriteFile(p, []byte("the bytes of "+name+strings.Repeat(" padding", 200)), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().AddDate(0, 0, -days)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	w.writeConfig(36)

	created := w.run("encryption", "key", "create", "--json")
	var key struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(created.Stdout)), &key); err != nil || key.ID == "" {
		t.Fatalf("encryption key create printed %q (%v)", created.Stdout, err)
	}
	bundle := filepath.Join(t.TempDir(), "bundle.json")
	exported := w.run("encryption", "key", "export", key.ID, "--out", bundle, "--json")
	var receipt struct {
		Digest string `json:"digest"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(exported.Stdout)), &receipt)
	w.run("encryption", "key", "confirm", key.ID, "--digest", receipt.Digest)

	w.run("run")
	w.run("run")
	set := "production/postgres-primary"
	applied := w.run("retention", "apply", set, "--acknowledge")
	if applied.Exit != 0 {
		t.Fatalf("the first apply (moves offsite) exited %d", applied.Exit)
	}
	w.run("run")
	before := w.states()
	for _, name := range []string{"ancient.dump", "month.dump", "today.dump"} {
		if before[name] != "COMPLETE" {
			t.Fatalf("before the deleting apply %s is %q, want COMPLETE: %v", name, before[name], before)
		}
	}

	w.writeConfig(12)
	preview := w.run("retention", set)
	if !strings.Contains(preview.Stdout, "DELETE") || !strings.Contains(preview.Stdout, "ancient.dump") {
		t.Fatalf("the preview does not plan to delete ancient.dump from the bucket:\n%s", preview.Stdout)
	}
	deleting := w.run("retention", "apply", set, "--acknowledge")
	if deleting.Exit != 0 {
		t.Fatalf("the deleting apply exited %d", deleting.Exit)
	}

	cycle := w.run("run")
	scrub := w.run("scrub", set)
	validateAncient := w.run("validate", set+"/ancient.dump")
	validateMonth := w.run("validate", set+"/month.dump")
	again := w.run("retention", set)
	after := w.states()

	for name, want := range map[string]string{"ancient.dump": "COMPLETE", "month.dump": "COMPLETE", "today.dump": "COMPLETE"} {
		if after[name] != want {
			t.Errorf("after the delete, a cycle and a scrub %s is %q, want %s: %v", name, after[name], want, after)
		}
	}
	if scrub.Exit != 0 || cycle.Exit != 0 {
		t.Errorf("cycle exit %d, scrub exit %d, want 0 and 0", cycle.Exit, scrub.Exit)
	}
	if validateAncient.Exit != 0 || validateMonth.Exit != 0 {
		t.Errorf("validate exits: ancient %d, month %d, want 0 and 0", validateAncient.Exit, validateMonth.Exit)
	}
	if strings.Contains(again.Stdout, "ancient.dump") {
		t.Errorf("the next preview still names ancient.dump:\n%s", again.Stdout)
	}

	recovered := w.run("recover", set+"/month.dump", "--to", "restored/month.dump", "--acknowledge-cost")
	if recovered.Exit == 0 || !strings.Contains(recovered.Stderr, "is encrypted") || !strings.Contains(recovered.Stderr, key.ID) {
		t.Errorf("recover of the encrypted-only copy: exit %d, stderr %q, want a refusal that names the key", recovered.Exit, recovered.Stderr)
	}

	monthKey, err := transport.MediumKey(bucket.Prefix, model.ArtifactID{Set: model.BackupSetID{Source: "production", Set: "postgres-primary"}, Name: "month.dump"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rclone.New().DeleteObject(context.Background(), bucket, monthKey); err != nil {
		t.Fatalf("removing month.dump from the bucket behind the product's back: %v", err)
	}
	lost := w.run("validate", set+"/month.dump")
	got := w.states()
	if got["month.dump"] != "QUARANTINED_LOST" || lost.Exit == 0 {
		t.Errorf("an object removed by hand: state %q, validate exit %d, want QUARANTINED_LOST and a non-zero exit", got["month.dump"], lost.Exit)
	}
	if got["ancient.dump"] != "COMPLETE" {
		t.Errorf("ancient.dump is %q after the control, want COMPLETE", got["ancient.dump"])
	}
}
