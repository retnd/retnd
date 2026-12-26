//go:build !unix

package safefile

const noFollowFlags = 0

func isLinkRefusal(error) bool { return false }

func CheckLink(string) error { return nil }
