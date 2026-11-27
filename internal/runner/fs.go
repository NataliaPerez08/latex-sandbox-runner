package runner

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	maxInput   = 32 << 20
	maxOutput  = 32 << 20
	maxEntries = 512
	maxStderr  = 1 << 20
)

// Aux artifacts carry latexmk's incremental state (fdb_latexmk checksums
// invalidate it when sources change). Fixed names: compile.sh runs latexmk
// with -jobname=output.
var Aux = []string{
	"output.aux", "output.fls", "output.fdb_latexmk", "output.toc", "output.lof",
	"output.lot", "output.out", "output.bbl", "output.blg", "output.bcf", "output.run.xml",
}

var Allowed = map[string]bool{"output.pdf": true, "output.log": true, "output.synctex.gz": true, "compile.log": true}

func init() {
	for _, n := range Aux {
		Allowed[n] = true
	}
}

// Local prototype: source must be a stable directory under the invoking user's control.
// rootFile is the project-relative entry point (default main.tex).
func snapshot(src, dst, rootFile string) error {
	root, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !root.IsDir() {
		return errors.New("source must be a real directory")
	}
	var total int64
	count := 0
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == src {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		count++
		if count > maxEntries {
			return ErrTooManyEntries
		}
		rel, e := filepath.Rel(src, p)
		if e != nil {
			return e
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %q", ErrNonRegularInput, rel)
		}
		if info.Size() > maxInput-total {
			return ErrInputTooLarge
		}
		in, e := os.Open(p)
		if e != nil {
			return e
		}
		defer in.Close()
		out, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		n, e := io.Copy(out, io.LimitReader(in, maxInput-total+1))
		ce := out.Close()
		total += n
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		if total > maxInput {
			return ErrInputTooLarge
		}
		return nil
	})
	if err != nil {
		return err
	}
	if rootFile == "" {
		rootFile = "main.tex"
	}
	st, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(rootFile)))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoMainTex, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: not regular", ErrNoMainTex)
	}
	return nil
}

// Never extract arbitrary paths or trust symlinks, hardlinks, device entries or duplicates.
func artifacts(data []byte) (map[string][]byte, error) {
	if len(data) > maxOutput {
		return nil, errors.New("archive too large")
	}
	r := tar.NewReader(bytes.NewReader(data))
	result := map[string][]byte{}
	var total int64
	for {
		h, e := r.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		if !Allowed[h.Name] || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxOutput-total {
			return nil, fmt.Errorf("invalid artifact: %q", h.Name)
		}
		if _, ok := result[h.Name]; ok {
			return nil, errors.New("duplicate artifact")
		}
		b, e := io.ReadAll(io.LimitReader(r, h.Size+1))
		if e != nil {
			return nil, e
		}
		if int64(len(b)) != h.Size {
			return nil, errors.New("truncated artifact")
		}
		total += h.Size
		result[h.Name] = b
	}
	if _, ok := result["compile.log"]; !ok {
		return nil, errors.New("missing compile.log")
	}
	return result, nil
}

// FSArtifactStore stores artifacts as files in the job output directory.
type FSArtifactStore struct{}

func (s *FSArtifactStore) Store(ctx context.Context, job *Job, archive []byte) (map[string][]byte, error) {
	files, err := artifacts(archive)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(job.Output, 0700); err != nil {
		return nil, err
	}
	for k, b := range files {
		if err := os.WriteFile(filepath.Join(job.Output, k), b, 0600); err != nil {
			return nil, err
		}
	}
	return files, nil
}
