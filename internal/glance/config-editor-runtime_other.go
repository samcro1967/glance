//go:build !linux

package glance

import "net/http"

func configEditorWritableFile(string, configEditSource) bool { return false }

func (*configEditor) initialize(*application) {}

func (*configEditor) commit(*application, *http.Request, *configEditCandidate, string, string) (int, configEditorStatus) {
	return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
}

func recoverConfigEditStartup(path string, _ *parsedYAMLConfig, _ *config) (*parsedYAMLConfig, *config, error, bool) {
	if present, err := configEditWitnessPresent(path); present || err != nil {
		return nil, nil, errConfigEditStartupRecovery, true
	}
	return nil, nil, nil, false
}

type unsupportedConfigEditorReloadGuard string

func (guard unsupportedConfigEditorReloadGuard) current() bool {
	present, err := configEditWitnessPresent(string(guard))
	return !present && err == nil
}

func (unsupportedConfigEditorReloadGuard) check(*config, *parsedYAMLConfig) error { return nil }
func (unsupportedConfigEditorReloadGuard) initialize(*application)                {}
func (unsupportedConfigEditorReloadGuard) close()                                 {}

func (editor *configEditor) guardReload(*application) (configEditorReloadGuard, error) {
	guard := unsupportedConfigEditorReloadGuard(editor.path)
	if !guard.current() {
		return nil, errConfigEditStartupRecovery
	}
	return guard, nil
}

func readConfigEditIncludeDependency(root, path string) (configEditSource, error) {
	return configEditSource{}, errConfigEditSource
}
