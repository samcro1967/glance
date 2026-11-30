package glance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const configEditWitnessPrefix = ".glance-edit-witness-"

func configEditWitnessPath(configPath string) string {
	scope := sha256.Sum256([]byte(filepath.Base(configPath)))
	return filepath.Join(filepath.Dir(configPath), configEditWitnessPrefix+hex.EncodeToString(scope[:]))
}

func configEditWitnessPresent(path string) (bool, error) {
	_, err := os.Lstat(configEditWitnessPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func configEditInternalName(name string) bool {
	return strings.HasPrefix(name, configEditWitnessPrefix)
}

func configEditInternalFile(path string) bool {
	if configEditInternalName(filepath.Base(path)) {
		return true
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		return err == nil && configEditInternalName(filepath.Base(resolved))
	}
	return false
}

// The witness is process state even when the configured assets directory
// includes the configuration directory. Exclude it from opens and listings.
type configEditAssetDirectory string

func (dir configEditAssetDirectory) Open(name string) (http.File, error) {
	if configEditInternalFile(filepath.Join(string(dir), filepath.FromSlash(name))) {
		return nil, os.ErrNotExist
	}
	file, err := http.Dir(dir).Open(name)
	if err != nil {
		return nil, err
	}
	return configEditAssetFile{file}, nil
}

type configEditAssetFile struct{ http.File }

func (file configEditAssetFile) Readdir(count int) ([]os.FileInfo, error) {
	entries, err := file.File.Readdir(count)
	return slices.DeleteFunc(entries, func(info os.FileInfo) bool { return configEditInternalName(info.Name()) }), err
}
