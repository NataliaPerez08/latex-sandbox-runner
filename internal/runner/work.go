package runner

import (
	"os"
	"path/filepath"
)

// SweepWorkDir removes staging and output directories left by a previous
// process (crash, kill, restart). It only touches entries inside dir, which
// must belong to this service. A missing dir is not an error.
func SweepWorkDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
