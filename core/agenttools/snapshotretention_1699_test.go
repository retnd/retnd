package agenttools

import "testing"

func TestSnapshotRetentionApplyIsDeniedToEveryTokenAndAStatedRefusal_1699(t *testing.T) {
	const apply = "/backup-sets/{source}/{set}/snapshot-retention/apply"

	for _, p := range []string{
		"/backup-sets/production/uploads-tree/snapshot-retention/apply",
		"/backup-sets/a/b/snapshot-retention/apply/",
		"/backup-sets/a/b/x/../snapshot-retention/apply",
	} {
		if !Denied("POST", p) {
			t.Errorf("Denied(POST, %s) is false, want a token refused", p)
		}
	}

	listed := false
	for _, entry := range DeniedRoutes() {
		if entry == "POST "+apply {
			listed = true
		}
	}
	if !listed {
		t.Errorf("DeniedRoutes does not hold POST %s", apply)
	}

	stated := false
	for _, r := range Rows() {
		if r.Method == "POST" && r.Route == apply {
			stated = r.Tool == ""
		}
		if r.Tool != "" && r.Route == apply {
			t.Errorf("tool %s sits over the snapshot retention apply", r.Tool)
		}
	}
	if !stated {
		t.Errorf("no refusal row states why POST %s is refused", apply)
	}
}

func TestSnapshotRetentionPreviewStaysReadableToAToken_1699(t *testing.T) {
	if Denied("GET", "/backup-sets/production/uploads-tree/snapshot-retention") {
		t.Error("the snapshot retention preview is denied; an agent may preview and never delete")
	}
}
