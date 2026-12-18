package cliapi_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func deploymentWithADomain(t *testing.T, gate string) string {
	t.Helper()
	dir := t.TempDir()
	passphrase := filepath.Join(dir, "repo.passphrase")
	if err := os.WriteFile(passphrase, []byte("a-passphrase-long-enough-to-be-a-passphrase"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	remote := filepath.Join(dir, "remote")
	if err := os.MkdirAll(remote, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	configPath := filepath.Join(dir, "config.yaml")
	body := "poll_interval: 1h\n" +
		"state:\n" +
		"  database: " + filepath.Join(dir, "state.db") + "\n" +
		gate +
		"repository_domains:\n" +
		"  - id: production\n" +
		"    description: Snapshots for this deployment\n" +
		"    isolation: shared\n" +
		"    passphrase:\n" +
		"      file: " + passphrase + "\n" +
		"sources:\n" +
		"  - id: production\n" +
		"    backup_sets:\n" +
		"      - id: pg\n" +
		"        remote:\n" +
		"          type: local\n" +
		"        remote_path: " + remote + "\n" +
		"        local_path: " + filepath.Join(dir, "local") + "\n" +
		"        include:\n" +
		"          - \"*.dump\"\n" +
		"        completion:\n" +
		"          strategy: rename\n" +
		"        stale_after: 24h\n" +
		"retention:\n" +
		"  timezone: UTC\n" +
		"  week_starts_on: monday\n"
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return configPath
}

func storedSet(t *testing.T, configPath, source, name string) map[string]any {
	t.Helper()
	var doc struct {
		Sources []struct {
			ID         string           `yaml:"id"`
			BackupSets []map[string]any `yaml:"backup_sets"`
		} `yaml:"sources"`
	}
	written := readFile(t, configPath)
	if err := yaml.Unmarshal([]byte(written), &doc); err != nil {
		t.Fatalf("parsing %s: %v", configPath, err)
	}
	for _, src := range doc.Sources {
		if src.ID != source {
			continue
		}
		for _, bs := range src.BackupSets {
			if bs["id"] == name {
				return bs
			}
		}
	}
	t.Fatalf("%s holds no backup set %s/%s:\n%s", configPath, source, name, written)
	return nil
}

func comparableSet(set map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range set {
		if list, ok := v.([]any); ok && len(list) == 0 {
			continue
		}
		out[k] = v
	}
	delete(out, "uuid")
	if remote, ok := out["remote"].(map[string]any); ok {
		trimmed := map[string]any{}
		for k, v := range remote {
			trimmed[k] = v
		}
		for _, k := range []string{"key", "key_file", "known_hosts"} {
			delete(trimmed, k)
		}
		out["remote"] = trimmed
	}
	return out
}

func asYAML(t *testing.T, v any) string {
	t.Helper()
	raw, err := yaml.Marshal(v)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	return string(raw)
}

func TestTheCLIAndTheWizardStoreTheSameSetFromTheSameAnswers_1702(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary and engine")
	}
	t.Setenv("RETND_INCREMENTAL_ENGINE", "")
	bin := buildCLI(t, repoRoot(t))
	enabled := "incremental_engine:\n  enabled: true\n"

	cliConfig := deploymentWithADomain(t, enabled)
	byCLI := runCLI(t, bin, nil,
		"backup-set", "--config", cliConfig, "create", "api/uploads",
		"--host", "source.example.internal",
		"--port", "2222",
		"--user", "backupuser",
		"--ssh-key-file", writePrivateKey(t),
		"--known-hosts-line", aKnownHostsLine,
		"--remote-path", "/srv/uploads",
		"--engine", "kopia",
		"--repository-domain", "production",
		"--no-verify")
	if byCLI.code != 0 {
		t.Fatalf("the CLI refused an incremental create:\n%s", byCLI)
	}

	wizardConfig := deploymentWithADomain(t, enabled)
	live := startStack(t, wizardConfig)
	view := signIn(t, live.engineURL)
	code, body := view.post("/api/v1/backup-sets", map[string]any{
		"source_name":                     "api",
		"name":                            "uploads",
		"host":                            "source.example.internal",
		"port":                            2222,
		"user":                            "backupuser",
		"ssh_key_id":                      view.importSSHKey(writePrivateKey(t)),
		"known_hosts_line":                aKnownHostsLine,
		"remote_path":                     "/srv/uploads",
		"include":                         []string{},
		"disabled":                        false,
		"read_only":                       false,
		"run_immediately":                 false,
		"engine":                          "kopia",
		"repository_domain":               "production",
		"source_consistency":              "live_best_effort",
		"verification_level":              "content_sample",
		"verification_sample_percent":     5,
		"verification_full_every_seconds": 7 * 24 * 3600,
		"verification_restore_drill_every_seconds": 30 * 24 * 3600,
		"skip_connection_check":                    true,
	})
	if code != http.StatusCreated {
		t.Fatalf("the engine refused the wizard's create with %d: %s", code, body)
	}

	cli := comparableSet(storedSet(t, cliConfig, "api", "uploads"))
	wizard := comparableSet(storedSet(t, wizardConfig, "api", "uploads"))
	if !reflect.DeepEqual(cli, wizard) {
		t.Errorf("the same answers stored two different sets, so a set's verification budget depends on which screen made it\nCLI:\n%s\nwizard:\n%s",
			asYAML(t, cli), asYAML(t, wizard))
	}
}

func TestACreateWithoutAnEngineGetsTheEngineItsSourceCanUse_1702(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the real binary")
	}
	bin := buildCLI(t, repoRoot(t))
	configPath := deploymentWithADomain(t, "")

	local := runCLI(t, bin, nil,
		"backup-set", "--config", configPath, "create", "files/photos",
		"--remote-type", "local",
		"--remote-path", t.TempDir(),
		"--repository-domain", "production")
	if local.code != 0 {
		t.Fatalf("a create on a local source with no --engine was refused:\n%s", local)
	}
	for _, want := range []string{"engine: kopia", "bounded memory"} {
		if !strings.Contains(local.stdout, want) {
			t.Errorf("a create on a local source did not say %q, so the operator is not told which engine was chosen or why:\n%s", want, local)
		}
	}
	photos := storedSet(t, configPath, "files", "photos")
	if photos["engine"] != "kopia" {
		t.Errorf("a set on a local source was stored with engine %v, want kopia:\n%s", photos["engine"], asYAML(t, photos))
	}
	if remote, _ := photos["remote"].(map[string]any); remote["type"] != "local" {
		t.Errorf("a set created on a local source was stored with remote %v:\n%s", photos["remote"], asYAML(t, photos))
	}

	sftp := runCLI(t, bin, nil, createArgs(configPath, writePrivateKey(t), "api/dumps")...)
	if sftp.code != 0 {
		t.Fatalf("a create on an sftp source with no --engine was refused:\n%s", sftp)
	}
	for _, want := range []string{"engine: artifact", "cannot be walked in bounded memory"} {
		if !strings.Contains(sftp.stdout, want) {
			t.Errorf("a create on an sftp source did not say %q:\n%s", want, sftp)
		}
	}
	if dumps := storedSet(t, configPath, "api", "dumps"); dumps["engine"] != "artifact" {
		t.Errorf("a set on an sftp source was stored with engine %v, want artifact written out:\n%s", dumps["engine"], asYAML(t, dumps))
	}
}

func TestTheDefaultsRouteAnswersForEverySourceTypeACreateTakes_1702(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real engine")
	}
	t.Setenv("RETND_INCREMENTAL_ENGINE", "")
	for _, tc := range []struct {
		name  string
		gate  string
		local string
	}{
		{"no gate in the file", "", "kopia"},
		{"the gate turned off", "incremental_engine:\n  enabled: false\n", "artifact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := startStack(t, deploymentWithADomain(t, tc.gate))
			view := signIn(t, live.engineURL)
			var answer struct {
				Defaults []map[string]any `json:"defaults"`
			}
			view.get("/api/v1/backup-sets/defaults", &answer)

			byType := map[string]map[string]any{}
			for _, d := range answer.Defaults {
				byType[fmt.Sprint(d["remote_type"])] = d
			}
			budget := map[string]any{
				"source_consistency":                       "live_best_effort",
				"verification_level":                       "content_sample",
				"verification_sample_percent":              5.0,
				"verification_full_every_seconds":          604800.0,
				"verification_restore_drill_every_seconds": 2592000.0,
			}
			for remoteType, engine := range map[string]string{"local": tc.local, "sftp": "artifact"} {
				got, ok := byType[remoteType]
				if !ok {
					t.Errorf("the defaults route says nothing about a %s source: %+v", remoteType, answer.Defaults)
					continue
				}
				if got["engine"] != engine {
					t.Errorf("a new set on a %s source defaults to engine %v, want %s", remoteType, got["engine"], engine)
				}
				if reason, _ := got["engine_reason"].(string); reason == "" {
					t.Errorf("the defaults route gives no reason for the %s engine choice: %+v", remoteType, got)
				}
				for key, want := range budget {
					if got[key] != want {
						t.Errorf("a new set on a %s source defaults %s to %v, want %v", remoteType, key, got[key], want)
					}
				}
			}
		})
	}
}
