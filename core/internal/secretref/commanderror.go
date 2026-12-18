package secretref

import (
	"fmt"
	"strings"
)

type CommandError struct {
	Executable string
	Cause      error
	Stderr     string
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("secretref: command %s: %v (stderr: %s)", e.Executable, e.Cause, e.Stderr)
}

func (e *CommandError) Unwrap() error { return e.Cause }

func Brief(err error) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	changed := false
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if ce, ok := e.(*CommandError); ok {
			full := ce.Error()
			short := fmt.Sprintf("secretref: command %s: %v (its stderr is shown by retnd encryption provider test)", ce.Executable, ce.Cause)
			if strings.Contains(text, full) {
				text = strings.ReplaceAll(text, full, short)
				changed = true
			}
		}
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			for _, inner := range u.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		}
	}
	walk(err)
	if !changed {
		return err
	}
	return &briefError{err: err, text: text}
}

type briefError struct {
	err  error
	text string
}

func (b *briefError) Error() string { return b.text }

func (b *briefError) Unwrap() error { return b.err }
