//go:build !unix

package safefile

import "os"

const noFollowFlags = 0

func isLinkRefusal(error) bool { return false }

func CheckLink(string) error { return nil }

func ownedByUs(os.FileInfo) bool { return true }

func writeOwnLinkedAsRoot(path string, data []byte, perm os.FileMode) error {
	return writeInPlace(path, data, perm)
}
