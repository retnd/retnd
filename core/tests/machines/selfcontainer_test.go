package machines

import "testing"

func TestTheOwnContainerIsFoundByItsIdWhateverHostnameTheRunnerGaveIt(t *testing.T) {
	const id = "3f2a9c1d8b7e6f5a4c3b2a1908172635443322110ffeeddccbbaa99887766554"
	mountinfo := "22 28 0:21 / /proc rw,nosuid - proc proc rw\n" +
		"470 460 8:1 /var/lib/docker/containers/" + id + "/resolv.conf /etc/resolv.conf rw,relatime - ext4 /dev/sda1 rw\n" +
		"471 460 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw,relatime - ext4 /dev/sda1 rw\n"
	if got := containerIDFromMountinfo(mountinfo); got != id {
		t.Fatalf("containerIDFromMountinfo = %q, want %q", got, id)
	}
}

func TestTheOwnContainerIsFoundWhenTheDockerRootIsItsOwnMount(t *testing.T) {
	const id = "3f2a9c1d8b7e6f5a4c3b2a1908172635443322110ffeeddccbbaa99887766554"
	mountinfo := "651 600 0:50 / / rw,relatime - overlay overlay rw\n" +
		"662 651 8:48 /containers/" + id + "/hostname /etc/hostname rw,relatime - ext4 /dev/sdd rw,stripe=2048\n"
	if got := containerIDFromMountinfo(mountinfo); got != id {
		t.Fatalf("containerIDFromMountinfo = %q, want %q", got, id)
	}
}

func TestAMountTableWithoutADockerContainerNamesNoContainer(t *testing.T) {
	mountinfo := "22 28 0:21 / /proc rw,nosuid - proc proc rw\n" +
		"470 460 8:1 /home/runner/containers/notanid/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n"
	if got := containerIDFromMountinfo(mountinfo); got != "" {
		t.Fatalf("containerIDFromMountinfo = %q, want none", got)
	}
}
