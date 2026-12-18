package cliecho

import (
	"strings"
	"testing"
)

func TestTheMoveAsideAcknowledgementIsEchoed_1639(t *testing.T) {
	params := map[string]string{"source": "media", "set": "weekly-archive", "name": "media-week34.tar"}
	moved := Echo(Action{Method: "POST", Route: "/backups/{source}/{set}/{name}/retry", Params: params,
		Body: []byte(`{"move_copy_aside":true,"note":"moved"}`)}).Shell()
	if !strings.HasPrefix(moved, "retnd retry media/weekly-archive/media-week34.tar") || !strings.Contains(moved, "--move-copy-aside") || !strings.Contains(moved, "--note") {
		t.Errorf("the retry echoes %q, want retnd retry with --move-copy-aside and --note", moved)
	}
	plain := Echo(Action{Method: "POST", Route: "/backups/{source}/{set}/{name}/retry", Params: params, Body: []byte(`{}`)}).Shell()
	if strings.Contains(plain, "--move-copy-aside") {
		t.Errorf("a retry without the acknowledgement echoes it anyway: %q", plain)
	}
}

func TestTheAsideVerbsAreEchoed_1639(t *testing.T) {
	set := map[string]string{"source": "media", "set": "weekly-archive"}
	if got, want := Echo(Action{Method: "GET", Route: "/backup-sets/{source}/{set}/aside", Params: set}).Shell(),
		"retnd backups aside list --set media/weekly-archive"; got != want {
		t.Errorf("the list echoes %q, want %q", got, want)
	}
	one := map[string]string{"source": "media", "set": "weekly-archive", "name": "media-week34.tar.20261218T093000Z"}
	if got, want := Echo(Action{Method: "DELETE", Route: "/backup-sets/{source}/{set}/aside/{name}", Params: one}).Shell(),
		"retnd backups aside remove media/weekly-archive/media-week34.tar.20261218T093000Z --acknowledge"; got != want {
		t.Errorf("the removal echoes %q, want %q", got, want)
	}
}
