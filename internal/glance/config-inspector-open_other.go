//go:build !linux

package glance

import "os"

func readConfigEditVariableFile(string, int) ([]byte, error) {
	return nil, errConfigEditInputs
}

// Without a rooted no-symlink open, the inspector cannot establish provenance.
func openInspectorRoot(string) *os.File { return nil }

func openInspectorSource(*os.File, string) *os.File { return nil }

func openConfigEditSource(*os.File, string, *os.File) (*os.File, os.FileInfo) {
	return nil, nil
}
