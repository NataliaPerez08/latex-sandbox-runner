package runner

import (
	"os"
	"path/filepath"
	"strings"
)

// Config is a job request before validation.
type Config struct {
	Input  string
	Output string
	Image  string
}

// Validate normalizes to absolute paths and enforces the destination
// contract: new and outside the input directory.
func (c *Config) Validate() error {
	src, err := filepath.Abs(c.Input)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(c.Output)
	if err != nil {
		return err
	}
	c.Input, c.Output = src, out
	if !outside(src, out) {
		return ErrOutputInsideInput
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		return ErrOutputExists
	}
	return nil
}

// outside reports whether dir is not inside base (and not base itself).
func outside(base, dir string) bool {
	rel, err := filepath.Rel(base, dir)
	if err != nil {
		return false
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
