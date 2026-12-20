package machines

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/tests/dockerlease"
)

func fakeDocker(t *testing.T, imagePresent bool) (logPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "calls.log")
	present := "0"
	if imagePresent {
		present = "1"
	}
	script := "#!/bin/sh\n" +
		"echo \"$@\" >> " + shellQuote(logPath) + "\n" +
		"case \"$1 $2\" in\n" +
		"  'network connect')\n" +
		"    if [ -n \"$FAKE_DOCKER_KNOWN\" ] && [ \"$4\" != \"$FAKE_DOCKER_KNOWN\" ]; then echo \"Error response from daemon: No such container: $4\" >&2; exit 1; fi ;;\n" +
		"  'image inspect')\n" +
		"    if [ " + present + " = 1 ] || [ -e " + shellQuote(filepath.Join(dir, "pulled")) + " ]; then exit 0; fi\n" +
		"    echo 'Error: No such image' >&2; exit 1 ;;\n" +
		"esac\n" +
		"case \"$1\" in\n" +
		"  pull) : > " + shellQuote(filepath.Join(dir, "pulled")) + " ;;\n" +
		"  create) echo \"Unable to find image 'x' locally\" >&2; echo deadbeefcafe ;;\n" +
		"  inspect) case \"$*\" in *NetworkMode*) echo \"${FAKE_DOCKER_NETMODE:-bridge}\" ;; *) echo 172.30.0.2 ;; esac ;;\n" +
		"  logs) echo 'the container output' ;;\n" +
		"esac\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing the fake docker: %v", err)
	}
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatalf("creating the call log: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func startShipperUnderAFakeDocker(t *testing.T, imagePresent bool, spec ShipperSpec) (calls [][]string, id string) {
	t.Helper()
	logPath := fakeDocker(t, imagePresent)
	t.Run("run", func(t *testing.T) {
		id = StartShipper(t, spec).id
	})
	return dockerInvocations(t, logPath), id
}

func firstCall(calls [][]string, prefix ...string) int {
	for i, args := range calls {
		if len(args) < len(prefix) {
			continue
		}
		match := true
		for j, want := range prefix {
			if args[j] != want {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func TestStartShipperDoesNotPullAnImageThatIsAlreadyOnTheDaemon_1659(t *testing.T) {
	calls, _ := startShipperUnderAFakeDocker(t, true, ShipperSpec{Image: "grafana/promtail:3.2.1"})
	if firstCall(calls, "image", "inspect", "grafana/promtail:3.2.1") < 0 {
		t.Errorf("the image was never looked for before create:\n%s", strings.Join(flatten(calls), "\n"))
	}
	if firstCall(calls, "pull") >= 0 {
		t.Errorf("an image that was already on the daemon was pulled:\n%s", strings.Join(flatten(calls), "\n"))
	}
}

func TestStartShipperPullsAMissingImageBeforeItCreatesTheContainer_1659(t *testing.T) {
	calls, _ := startShipperUnderAFakeDocker(t, false, ShipperSpec{Image: "grafana/alloy:v1.5.1"})
	pull, create := firstCall(calls, "pull", "grafana/alloy:v1.5.1"), firstCall(calls, "create")
	if pull < 0 || create < 0 || pull > create {
		t.Errorf("want the pull before the create, got pull at %d and create at %d:\n%s", pull, create, strings.Join(flatten(calls), "\n"))
	}
}

func TestStartShipperTakesTheContainerIDFromStdoutAlone_1659(t *testing.T) {
	calls, id := startShipperUnderAFakeDocker(t, true, ShipperSpec{
		Image:  "grafana/promtail:3.2.1",
		Copies: []ShipperCopy{{From: "/tmp/cfg", To: "/etc/promtail/"}},
	})
	if id != "deadbeefcafe" {
		t.Fatalf("the container id is %q, want deadbeefcafe: what docker create wrote to stderr must not be part of it", id)
	}
	if firstCall(calls, "cp", "/tmp/cfg", "deadbeefcafe:/etc/promtail/") < 0 || firstCall(calls, "start", "deadbeefcafe") < 0 {
		t.Errorf("cp and start did not name the container:\n%s", strings.Join(flatten(calls), "\n"))
	}
	if cp, start := firstCall(calls, "cp"), firstCall(calls, "start"); cp > start {
		t.Errorf("the files have to be copied in before the container starts, got cp at %d and start at %d", cp, start)
	}
}

func TestStartShipperLabelsTheContainerForTheSweepAndRemovesIt_1659(t *testing.T) {
	calls, _ := startShipperUnderAFakeDocker(t, true, ShipperSpec{Image: "grafana/promtail:3.2.1", Env: []string{"LOKI_URL=http://x"}})
	create := firstCall(calls, "create")
	if create < 0 {
		t.Fatalf("no create:\n%s", strings.Join(flatten(calls), "\n"))
	}
	joined := strings.Join(calls[create], " ")
	if !strings.Contains(joined, dockerlease.LabelFlag+" "+dockerlease.LabelSpec) {
		t.Errorf("the container is not labelled for the lease sweep: %s", joined)
	}
	if !strings.Contains(joined, "-e LOKI_URL=http://x") {
		t.Errorf("the environment did not reach create: %s", joined)
	}
	if !strings.Contains(joined, "--add-host=host.docker.internal:host-gateway") {
		t.Errorf("a container with no network has to reach the host through the gateway: %s", joined)
	}
	if firstCall(calls, "rm", "-f", "deadbeefcafe") < 0 {
		t.Errorf("the container was not removed when the test ended:\n%s", strings.Join(flatten(calls), "\n"))
	}
}

func TestStartShipperJoinsTheNetworkItIsGiven_1659(t *testing.T) {
	calls, _ := startShipperUnderAFakeDocker(t, true, ShipperSpec{Image: "grafana/promtail:3.2.1", Network: "o12-net"})
	create := firstCall(calls, "create")
	if create < 0 {
		t.Fatalf("no create:\n%s", strings.Join(flatten(calls), "\n"))
	}
	joined := strings.Join(calls[create], " ")
	if !strings.Contains(joined, "--network o12-net") || strings.Contains(joined, "--add-host") {
		t.Errorf("want the network and no host gateway: %s", joined)
	}
}

func TestReceiverURLReachesTheReceiverFromASiblingContainer_1659(t *testing.T) {
	logPath := fakeDocker(t, true)
	var url, network string
	t.Run("run", func(t *testing.T) {
		url, network = ReceiverURL(t, 4321)
	})
	calls := dockerInvocations(t, logPath)
	if _, err := os.Stat("/.dockerenv"); err != nil {
		if url != "http://host.docker.internal:4321" || network != "" {
			t.Errorf("on a plain host want the host gateway and no network, got %q and %q", url, network)
		}
		return
	}
	if network == "" || url != "http://172.30.0.2:4321" {
		t.Fatalf("inside a container want a fresh network and its address, got %q and %q", url, network)
	}
	create := firstCall(calls, "network", "create")
	if create < 0 || !strings.Contains(strings.Join(calls[create], " "), dockerlease.LabelFlag+" "+dockerlease.LabelSpec) {
		t.Errorf("the network is not labelled for the sweep:\n%s", strings.Join(flatten(calls), "\n"))
	}
	if firstCall(calls, "network", "rm", network) < 0 {
		t.Errorf("the network was not removed:\n%s", strings.Join(flatten(calls), "\n"))
	}
}

func TestReceiverURLJoinsTheContainerTheGateNamedNotItsHostname_1615(t *testing.T) {
	name := "ci-docker-4242-1797671008"
	logPath := fakeDocker(t, true)
	t.Setenv("RETND_CI_CONTAINER", name)
	t.Setenv("FAKE_DOCKER_KNOWN", name)
	var url, network string
	t.Run("run", func(t *testing.T) {
		url, network = ReceiverURL(t, 4321)
	})
	calls := dockerInvocations(t, logPath)
	if network == "" || url != "http://172.30.0.2:4321" {
		t.Fatalf("want a fresh network and the container's address on it, got %q and %q:\n%s", url, network, strings.Join(flatten(calls), "\n"))
	}
	connect := firstCall(calls, "network", "connect")
	if connect < 0 || calls[connect][len(calls[connect])-1] != name {
		t.Errorf("the network was joined by something other than the container's name %s:\n%s", name, strings.Join(flatten(calls), "\n"))
	}
	if firstCall(calls, "network", "disconnect", "--force", network, name) < 0 {
		t.Errorf("the container was not taken off the network by its name when the test ended:\n%s", strings.Join(flatten(calls), "\n"))
	}
}

func TestReceiverURLUsesTheHostGatewayWhenTheGateSharesTheHostNetwork_1615(t *testing.T) {
	name := "ci-docker-4242-1797671008"
	logPath := fakeDocker(t, true)
	t.Setenv("RETND_CI_CONTAINER", name)
	t.Setenv("FAKE_DOCKER_KNOWN", name)
	t.Setenv("FAKE_DOCKER_NETMODE", "host")
	var url, network string
	t.Run("run", func(t *testing.T) {
		url, network = ReceiverURL(t, 4321)
	})
	calls := dockerInvocations(t, logPath)
	if url != "http://host.docker.internal:4321" || network != "" {
		t.Errorf("a container on the host's network cannot join another, so want the host gateway and no network, got %q and %q:\n%s", url, network, strings.Join(flatten(calls), "\n"))
	}
	if firstCall(calls, "network", "connect") >= 0 {
		t.Errorf("a container on the host's network was asked to join a network:\n%s", strings.Join(flatten(calls), "\n"))
	}
	asked := false
	for _, args := range calls {
		if args[0] == "inspect" && strings.Contains(strings.Join(args, " "), "NetworkMode") && args[len(args)-1] == name {
			asked = true
		}
	}
	if !asked {
		t.Errorf("the daemon was never asked how %s is networked:\n%s", name, strings.Join(flatten(calls), "\n"))
	}
}
