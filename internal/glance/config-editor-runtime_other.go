//go:build !linux

package glance

import "net/http"

func configEditorWritableFile(string, configEditSource) bool { return false }

func (*configEditor) initialize(*application) {}

func (*configEditor) commit(*application, *http.Request, *configEditCandidate, string, string) (int, configEditorStatus) {
	return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
}
