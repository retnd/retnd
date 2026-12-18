package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/config"
	_ "github.com/retnd/retnd/core/internal/state"
)

const (
	twinSource = "production/postgres-primary"
	twinID     = "production/postgres-primary-incremental"
)

var uuidShape1704 = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func aDeploymentToTwin1704(t *testing.T) string {
	t.Helper()
	configPath := aDeploymentWithARepositoryDomain(t)

	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "backup.dump"), []byte("a dump the twin will read"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	raw := readFile(t, configPath)
	moved := regexp.MustCompile("(?m)^        remote_path: .*$").ReplaceAllString(raw, "        remote_path: "+tree)
	if moved == raw {
		t.Fatalf("the fixture did not change, so this helper is out of date:\n%s", raw)
	}
	if err := os.WriteFile(configPath, []byte(moved), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if got := run([]string{"run", "--config", configPath}); got != exitOK {
		t.Fatalf("run = %d, want %d: this test needs journal rows for the artifact set", got, exitOK)
	}

	extended := strings.Replace(moved, "        stale_after: 24h\n",
		"        stale_after: 24h\n"+
			"        poll_interval: 6h\n"+
			"        retention:\n"+
			"          selection: additional\n"+
			"          tiers:\n"+
			"            - {name: daily, granularity: day, keep: 7}\n"+
			"            - {name: weekly, granularity: week, keep: 5}\n"+
			"            - {name: monthly, granularity: month, keep: 12}\n"+
			"        workflow:\n"+
			"          before_dir: db-before\n"+
			"          after_dir: db-after\n"+
			"          script_timeout: 45s\n"+
			"        environment:\n"+
			"          - name: PGDATABASE\n"+
			"            value: orders\n", 1)
	extended += "workflows:\n  root: /workflows\n"
	if err := os.WriteFile(configPath, []byte(extended), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return configPath
}

func setEntryDigest1704(t *testing.T, configPath, id string) string {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			if src.Name+"/"+bs.Name != id {
				continue
			}
			raw, err := yaml.Marshal(bs)
			if err != nil {
				t.Fatalf("yaml.Marshal: %v", err)
			}
			sum := sha256.Sum256(raw)
			return hex.EncodeToString(sum[:])
		}
	}
	t.Fatalf("%s is not in %s", id, configPath)
	return ""
}

func loadSet1704(t *testing.T, configPath, id string) (config.BackupSet, bool) {
	t.Helper()
	cfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	for _, src := range cfg.Sources {
		for _, bs := range src.BackupSets {
			if src.Name+"/"+bs.Name == id {
				return bs, true
			}
		}
	}
	return config.BackupSet{}, false
}

func journalDigest1704(t *testing.T, journalPath string) string {
	t.Helper()
	db, err := sql.Open("sqlite", journalPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	h := sha256.New()
	for _, table := range []string{"artifacts", "state_transitions"} {
		rows, err := db.Query("SELECT * FROM " + table + " ORDER BY id")
		if err != nil {
			t.Fatalf("reading %s: %v", table, err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatalf("columns of %s: %v", table, err)
		}
		_, _ = fmt.Fprintf(h, "%s|%s\n", table, strings.Join(columns, ","))
		count := 0
		for rows.Next() {
			cells := make([]sql.RawBytes, len(columns))
			dest := make([]any, len(columns))
			for i := range cells {
				dest[i] = &cells[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatalf("scanning %s: %v", table, err)
			}
			for _, c := range cells {
				_, _ = fmt.Fprintf(h, "%q|", string(c))
			}
			_, _ = fmt.Fprintln(h)
			count++
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterating %s: %v", table, err)
		}
		rows.Close()
		if table == "artifacts" && count == 0 {
			t.Fatalf("the journal holds no artifact rows, so a byte comparison of it proves nothing")
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func twinArgs1704(configPath string, extra ...string) []string {
	return append([]string{"backup-set", "twin", "--config", configPath, twinSource, "--repository-domain", "production"}, extra...)
}

func runCapturing1704(t *testing.T, args []string) (code int, stdout, stderr string) {
	t.Helper()
	stderr = captureStderr(t, func() {
		stdout = captureStdout(t, func() { code = run(args) })
	})
	return code, stdout, stderr
}

func TestTwin1704_APlanIsTheDefaultAndWritesNothing(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	before := readFile(t, configPath)
	journalPath := journalNamedByTestConfig(t, configPath)
	journalBefore := journalDigest1704(t, journalPath)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath))
	if code != exitOK {
		t.Fatalf("backup-set twin exited %d, want %d\nstdout: %s\nstderr: %s", code, exitOK, stdout, stderr)
	}
	if after := readFile(t, configPath); after != before {
		t.Errorf("a plan changed config.yaml:\n%s", after)
	}
	if after := journalDigest1704(t, journalPath); after != journalBefore {
		t.Errorf("a plan changed the journal")
	}
	if _, ok := loadSet1704(t, configPath, twinID); ok {
		t.Errorf("a plan created %s", twinID)
	}
	if !strings.Contains(stdout, "--apply") {
		t.Errorf("a plan has to say how to create the twin, and %q was not in:\n%s", "--apply", stdout)
	}
}

func TestTwin1704_ThePlanSaysWhatCarriesWhatCannotAndWhatTheFirstRunCosts(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath))
	if code != exitOK {
		t.Fatalf("backup-set twin exited %d, want %d\nstderr: %s", code, exitOK, stderr)
	}
	for _, want := range []string{
		twinID,
		"carries over",
		"source",
		"schedule",
		"6h",
		"retention",
		"workflow",
		"cannot carry over",
		"include",
		"completion",
		"validation",
		"first run",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the plan does not mention %q:\n%s", want, stdout)
		}
	}
}

func TestTwin1704_APlanAsJSONIsTheContractsObject(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath, "--json"))
	if code != exitOK {
		t.Fatalf("backup-set twin --json exited %d, want %d\nstderr: %s", code, exitOK, stderr)
	}
	var plan map[string]any
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	for key, want := range map[string]any{
		"source_id":         twinSource,
		"twin_id":           twinID,
		"repository_domain": "production",
		"applied":           false,
	} {
		if plan[key] != want {
			t.Errorf("%s = %v, want %v", key, plan[key], want)
		}
	}
	for _, key := range []string{"carries", "cannot_carry", "first_run"} {
		if _, ok := plan[key]; !ok {
			t.Errorf("the plan has no %q: %s", key, stdout)
		}
	}
	if _, ok := plan["created"]; ok {
		t.Errorf("a plan carries a created set: %s", stdout)
	}
}

func TestTwin1704_ApplyCreatesAnIncrementalSetBesideTheArtifactOne(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)

	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath, "--apply"))
	if code != exitOK {
		t.Fatalf("backup-set twin --apply exited %d, want %d\nstdout: %s\nstderr: %s", code, exitOK, stdout, stderr)
	}

	twin, ok := loadSet1704(t, configPath, twinID)
	if !ok {
		t.Fatalf("%s was not written:\n%s", twinID, readFile(t, configPath))
	}
	old, _ := loadSet1704(t, configPath, twinSource)

	if twin.EngineConfig != "kopia" {
		t.Errorf("the twin's engine = %q, want kopia", twin.EngineConfig)
	}
	if !uuidShape1704.MatchString(twin.UUID) {
		t.Errorf("the twin's uuid = %q, want a freshly minted one", twin.UUID)
	}
	if twin.RepositoryDomainConfig != "production" {
		t.Errorf("the twin's repository domain = %q, want production", twin.RepositoryDomainConfig)
	}
	if twin.RemotePath != old.RemotePath || twin.Remote.Type != old.Remote.Type {
		t.Errorf("the twin reads %s %q, the artifact set %s %q", twin.Remote.Type, twin.RemotePath, old.Remote.Type, old.RemotePath)
	}
	if twin.PollInterval == nil || old.PollInterval == nil || twin.PollInterval.Duration() != old.PollInterval.Duration() {
		t.Errorf("the twin's schedule = %v, the artifact set's = %v", twin.PollInterval, old.PollInterval)
	}
	if twin.RetentionConfig == nil || old.RetentionConfig == nil {
		t.Fatalf("a retention override has to carry over: twin %v, artifact set %v", twin.RetentionConfig, old.RetentionConfig)
	}
	twinRetention, _ := yaml.Marshal(twin.RetentionConfig)
	oldRetention, _ := yaml.Marshal(old.RetentionConfig)
	if string(twinRetention) != string(oldRetention) {
		t.Errorf("the twin's retention override differs:\n%s\nvs\n%s", twinRetention, oldRetention)
	}
	if twin.Workflow == nil || twin.Workflow.BeforeDir != "db-before" || twin.Workflow.ScriptTimeout.Duration() != old.Workflow.ScriptTimeout.Duration() {
		t.Errorf("the workflow hooks did not carry over: %+v", twin.Workflow)
	}
	if len(twin.Environment) != 1 || twin.Environment[0].Name != "PGDATABASE" {
		t.Errorf("the environment did not carry over: %+v", twin.Environment)
	}
	if twin.LocalPath != "" || len(twin.Include) != 0 || twin.Completion.Strategy != "" || twin.Validation.Hash != "" {
		t.Errorf("the twin carries a key the incremental engine refuses: local_path %q include %v completion %q validation %q",
			twin.LocalPath, twin.Include, twin.Completion.Strategy, twin.Validation.Hash)
	}
	if twin.Disabled {
		t.Errorf("the twin was created disabled, so there is nothing to run beside the old set")
	}
	if !strings.Contains(stdout, twinID) {
		t.Errorf("the output does not name the set it created:\n%s", stdout)
	}
}

func TestTwin1704_TheArtifactSetsConfigAndJournalHashTheSameBeforeAndAfter(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	entryBefore := setEntryDigest1704(t, configPath, twinSource)
	journalPath := journalNamedByTestConfig(t, configPath)
	journalBefore := journalDigest1704(t, journalPath)

	if code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath, "--apply")); code != exitOK {
		t.Fatalf("backup-set twin --apply exited %d, want %d\nstdout: %s\nstderr: %s", code, exitOK, stdout, stderr)
	}

	if after := setEntryDigest1704(t, configPath, twinSource); after != entryBefore {
		t.Errorf("the artifact set's configuration entry changed: %s before, %s after", entryBefore, after)
	}
	if after := journalDigest1704(t, journalPath); after != journalBefore {
		t.Errorf("the journal's artifact rows changed: %s before, %s after", journalBefore, after)
	}
	if old, _ := loadSet1704(t, configPath, twinSource); old.EngineConfig != "" {
		t.Errorf("the artifact set's engine key is now %q", old.EngineConfig)
	}
}

func TestTwin1704_AnSFTPSetIsRefusedWithTheCapabilitySentenceAndTheAdvice(t *testing.T) {
	for _, extra := range [][]string{nil, {"--apply"}} {
		t.Run(strings.Join(extra, " "), func(t *testing.T) {
			configPath := writeSFTPTestConfig(t)
			before := readFile(t, configPath)

			args := append([]string{"backup-set", "twin", "--config", configPath, twinSource, "--repository-domain", "production"}, extra...)
			code, _, stderr := runCapturing1704(t, args)

			if code != exitFailure {
				t.Errorf("exit %d, want %d", code, exitFailure)
			}
			for _, want := range []string{"cannot list a directory in bounded memory", "sftp", "mount", "artifact engine"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("the refusal does not say %q:\n%s", want, stderr)
				}
			}
			if after := readFile(t, configPath); after != before {
				t.Errorf("a refused twin changed config.yaml")
			}
		})
	}
}

func TestTwin1704_AnSFTPSetIsRefusedTheSameOnBothRoutes(t *testing.T) {
	for _, extra := range [][]string{nil, {"--apply"}} {
		t.Run(strings.Join(extra, " "), func(t *testing.T) {
			args := func(configPath string) []string {
				return append([]string{"backup-set", "twin", "--config", configPath, twinSource, "--repository-domain", "production"}, extra...)
			}

			directConfig := writeSFTPTestConfig(t)
			directCode, _, directErr := runCapturing1704(t, args(directConfig))

			engineConfig := writeSFTPTestConfig(t)
			engine := startFakeEngine(t, engineConfig)
			engine.attach(t)
			engineCode, _, engineErr := runCapturing1704(t, args(engineConfig))

			if directCode != exitFailure || engineCode != exitFailure {
				t.Fatalf("exit %d directly and %d through the engine, want %d on both\ndirect: %s\nengine: %s", directCode, engineCode, exitFailure, directErr, engineErr)
			}
			reason := refusalReason(directErr)
			if reason == "" || !strings.Contains(engineErr, reason) {
				t.Errorf("the routes refused for different sentences.\ndirect: %s\nengine: %s", directErr, engineErr)
			}
			for _, stderr := range []string{directErr, engineErr} {
				if !strings.Contains(stderr, "cannot list a directory in bounded memory") {
					t.Errorf("a route refused for something other than the source it cannot walk:\n%s", stderr)
				}
			}
		})
	}
}

func TestTwin1704_RefusesWhatItCannotTwin(t *testing.T) {
	cases := []struct {
		name string
		args func(configPath string) []string
		code int
		want string
	}{
		{"a set this deployment does not have",
			func(c string) []string {
				return []string{"backup-set", "twin", "--config", c, "nosuch/set", "--repository-domain", "production"}
			}, exitFailure, "nosuch/set"},
		{"no repository domain",
			func(c string) []string { return []string{"backup-set", "twin", "--config", c, twinSource} },
			exitUsage, "--repository-domain"},
		{"a repository domain nobody declared",
			func(c string) []string {
				return []string{"backup-set", "twin", "--config", c, twinSource, "--repository-domain", "nowhere"}
			}, exitFailure, "nowhere"},
		{"a name that is already a set",
			func(c string) []string { return twinArgs1704(c, "--name", "postgres-primary") },
			exitFailure, "postgres-primary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := aDeploymentToTwin1704(t)
			before := readFile(t, configPath)

			code, _, stderr := runCapturing1704(t, tc.args(configPath))
			if code != tc.code {
				t.Errorf("exit %d, want %d\n%s", code, tc.code, stderr)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("the refusal does not mention %q:\n%s", tc.want, stderr)
			}
			if after := readFile(t, configPath); after != before {
				t.Errorf("a refused twin changed config.yaml")
			}
		})
	}
}

func TestTwin1704_AnIncrementalSetHasNoTwin(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	if code, _, stderr := runCapturing1704(t, twinArgs1704(configPath, "--apply")); code != exitOK {
		t.Fatalf("setting up the twin: exit %d\n%s", code, stderr)
	}
	before := readFile(t, configPath)

	code, _, stderr := runCapturing1704(t, []string{"backup-set", "twin", "--config", configPath, twinID, "--repository-domain", "production"})
	if code != exitFailure {
		t.Errorf("exit %d, want %d", code, exitFailure)
	}
	if !strings.Contains(stderr, "already") {
		t.Errorf("the refusal does not say the set is already incremental:\n%s", stderr)
	}
	if after := readFile(t, configPath); after != before {
		t.Errorf("a refused twin changed config.yaml")
	}
}

func TestTwin1704_TheEngineIsRefusedWhileTheGateIsOff(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	off := strings.Replace(readFile(t, configPath), "incremental_engine:\n  enabled: true\n", "incremental_engine:\n  enabled: false\n", 1)
	if err := os.WriteFile(configPath, []byte(off), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	for _, extra := range [][]string{nil, {"--apply"}} {
		code, _, stderr := runCapturing1704(t, twinArgs1704(configPath, extra...))
		if code != exitFailure {
			t.Errorf("%v: exit %d, want %d", extra, code, exitFailure)
		}
		if !strings.Contains(stderr, "incremental_engine") {
			t.Errorf("%v: the refusal does not name the setting:\n%s", extra, stderr)
		}
	}
}

func TestTwin1704_BackupSetPatchStillHasNoEngineFlag(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	before := readFile(t, configPath)

	code, _, stderr := runCapturing1704(t, []string{"backup-set", "patch", "--config", configPath, twinSource, "--engine", "kopia", "--stale-after", "48h"})
	if code != exitUsage {
		t.Errorf("exit %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "--engine is not a patch flag") {
		t.Errorf("the refusal does not say --engine is not a patch flag:\n%s", stderr)
	}
	if after := readFile(t, configPath); after != before {
		t.Errorf("a refused patch changed config.yaml")
	}
}

func twinPlanJSON1704(t *testing.T, configPath string) (carries, cannot map[string]string) {
	t.Helper()
	code, stdout, stderr := runCapturing1704(t, twinArgs1704(configPath, "--json"))
	if code != exitOK {
		t.Fatalf("backup-set twin --json exited %d, want %d\nstderr: %s", code, exitOK, stderr)
	}
	var plan struct {
		Carries     []struct{ Key, Detail string } `json:"carries"`
		CannotCarry []struct{ Key, Detail string } `json:"cannot_carry"`
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	carries, cannot = map[string]string{}, map[string]string{}
	for _, item := range plan.Carries {
		carries[item.Key] = item.Detail
	}
	for _, item := range plan.CannotCarry {
		cannot[item.Key] = item.Detail
	}
	return carries, cannot
}

func TestTwin1704_ThePlanSaysTheOldSetKeepsDeletingFromTheSourceTheTwinReads(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	if old, _ := loadSet1704(t, configPath, twinSource); old.ReadOnly {
		t.Fatalf("this test needs an artifact set that deletes from its source")
	}

	carries, cannot := twinPlanJSON1704(t, configPath)

	deleting, ok := cannot["delete_from_source"]
	if !ok {
		t.Fatalf("the plan for a set that deletes from its source does not say so: cannot_carry %v", cannot)
	}
	for _, want := range []string{"never deletes", "not removed yet", "backup-set read-only " + twinSource + " on"} {
		if !strings.Contains(deleting, want) {
			t.Errorf("delete_from_source does not say %q: %s", want, deleting)
		}
	}
	if !strings.Contains(carries["workflow"], "twice") {
		t.Errorf("the workflow line does not say the hooks run for both sets: %q", carries["workflow"])
	}
}

func TestTwin1704_AReadOnlySetsPlanHasNoDeleteLine(t *testing.T) {
	configPath := aDeploymentToTwin1704(t)
	if code, _, stderr := runCapturing1704(t, []string{"backup-set", "read-only", "--config", configPath, twinSource, "on"}); code != exitOK {
		t.Fatalf("backup-set read-only on exited %d\n%s", code, stderr)
	}

	carries, cannot := twinPlanJSON1704(t, configPath)

	if detail, ok := cannot["delete_from_source"]; ok {
		t.Errorf("a read-only set's plan warns about deleting: %s", detail)
	}
	if _, ok := carries["read_only"]; !ok {
		t.Errorf("a read-only set's plan does not say the twin is declared read-only: %v", carries)
	}
}
