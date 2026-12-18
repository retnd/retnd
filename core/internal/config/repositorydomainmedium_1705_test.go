package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func bucketDomainYAML(t *testing.T, mediums, domain string) string {
	t.Helper()
	dir := t.TempDir()
	creds := filepath.Join(dir, "bucket.creds")
	passphrase := filepath.Join(dir, "repo.passphrase")
	for _, p := range []string{creds, passphrase} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mediums = strings.ReplaceAll(mediums, "CREDS", creds)
	domain = strings.ReplaceAll(domain, "PASSPHRASE", passphrase)
	return "poll_interval: 15m\n" +
		"state:\n  database: " + filepath.Join(dir, "state.db") + "\n" +
		"capacity:\n  backup_root: " + filepath.Join(dir, "backups") + "\n" +
		"incremental_engine:\n  enabled: true\n" +
		mediums +
		"repository_domains:\n" + domain +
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
}

const offsiteS3Medium = "storage_mediums:\n" +
	"  - id: offsite_s3\n" +
	"    type: s3\n" +
	"    region: us-east-1\n" +
	"    endpoint: http://minio.lan:9000\n" +
	"    bucket: nas-backups\n" +
	"    prefix: retnd\n" +
	"    credentials:\n      file: CREDS\n"

const offsiteDomainOn = "  - id: offsite\n" +
	"    isolation: isolated\n" +
	"    medium: %s\n" +
	"    passphrase:\n      file: PASSPHRASE\n"

func loadValidated(t *testing.T, content string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		return nil, err
	}
	return cfg, cfg.Validate()
}

func TestRepositoryDomainMedium_NamesADeclaredBucketAndSurvivesARoundTrip_1705(t *testing.T) {
	cfg, err := loadValidated(t, bucketDomainYAML(t, offsiteS3Medium, strings.ReplaceAll(offsiteDomainOn, "%s", "offsite_s3")))
	if err != nil {
		t.Fatalf("a domain naming a declared s3 medium is refused: %v", err)
	}
	encoded, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), "medium: offsite_s3") {
		t.Errorf("the medium a domain names does not survive a re-marshal, so the next settings save would move the repository back under the backup root:\n%s", encoded)
	}
}

func TestRepositoryDomainMedium_LeavingItOutWritesNoKey_1705(t *testing.T) {
	domain := "  - id: offsite\n    isolation: isolated\n    passphrase:\n      file: PASSPHRASE\n"
	cfg, err := loadValidated(t, bucketDomainYAML(t, offsiteS3Medium, domain))
	if err != nil {
		t.Fatalf("a domain under the backup root is refused: %v", err)
	}
	encoded, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "    medium:") {
		t.Errorf("a domain that names no medium writes a medium key, which 0.8.1 refuses as unknown:\n%s", encoded)
	}
}

func TestRepositoryDomainMedium_AMediumThatIsNotDeclaredIsRefused_1705(t *testing.T) {
	_, err := loadValidated(t, bucketDomainYAML(t, offsiteS3Medium, strings.ReplaceAll(offsiteDomainOn, "%s", "gone_s3")))
	if err == nil {
		t.Fatal("a domain naming a medium nobody declared validates")
	}
	for _, want := range []string{"repository_domains[0]", "gone_s3", "not declared in storage_mediums"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}

func TestRepositoryDomainMedium_OnlyAnS3MediumCanHoldARepository_1705(t *testing.T) {
	mediums := "storage_mediums:\n" +
		"  - id: second_disk\n" +
		"    type: local_volume\n" +
		"    path: /mnt/second-disk\n"
	_, err := loadValidated(t, bucketDomainYAML(t, mediums, strings.ReplaceAll(offsiteDomainOn, "%s", "second_disk")))
	if err == nil {
		t.Fatal("a domain naming a local_volume medium validates, and nothing in this build can put a repository there")
	}
	for _, want := range []string{"repository_domains[0]", "second_disk", "s3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}

func TestRepositoryDomainMedium_TheLocalDriveIsNotAMediumADomainNames_1705(t *testing.T) {
	_, err := loadValidated(t, bucketDomainYAML(t, offsiteS3Medium, strings.ReplaceAll(offsiteDomainOn, "%s", "local")))
	if err == nil {
		t.Fatal("a domain naming the local medium validates; a domain under the backup root names no medium")
	}
	if !strings.Contains(err.Error(), "leave medium out") {
		t.Errorf("the refusal does not say how to keep the repository under the backup root: %v", err)
	}
}
