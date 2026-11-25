//go:build !linux

package glance

import "os"

// Without a rooted no-symlink open, the inspector cannot establish provenance.
func openInspectorRoot(string) *os.File { return nil }

func openInspectorSource(*os.File, string) *os.File { return nil }
