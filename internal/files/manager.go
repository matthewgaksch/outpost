package files

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	ErrPathEscape      = errors.New("path escapes server root")
	ErrFileTooBig      = errors.New("file too large to edit inline (max 2 MB)")
	ErrDeleteRoot      = errors.New("cannot delete server root directory")
	ErrArchiveTooLarge = errors.New("archive exceeds maximum allowed extracted size")
)

const (
	MaxEditableBytes = 2 * 1024 * 1024
	MaxExtractBytes  = int64(2) << 30 // 2 GiB
	MaxExtractFiles  = 20000
)

type Entry struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SafeJoin resolves relPath inside rootDir and checks that the resulting path
// does not escape rootDir via '..' traversal or symlinks at the time of the
// call. The check is not atomic with later use of the path: a symlink created
// afterwards by a game container is followed. Use the os.Root based helpers in
// this package (OpenRoot, ReadFileLimit, WriteStream, ...) for file I/O on
// container-writable directories.
func SafeJoin(rootDir, relPath string) (string, error) {
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		realRoot = absRoot
	}

	cleaned := filepath.Clean("/" + strings.ReplaceAll(relPath, "\\", "/"))
	trimmed := strings.TrimPrefix(cleaned, "/")
	if trimmed == "" || trimmed == "." {
		return realRoot, nil
	}

	candidate := filepath.Join(realRoot, filepath.FromSlash(trimmed))

	// Walk up to the deepest existing ancestor to check symlinks
	checkPath := candidate
	var missing []string
	for {
		_, lerr := os.Lstat(checkPath)
		if lerr == nil {
			resolved, err := filepath.EvalSymlinks(checkPath)
			if err != nil {
				return "", err
			}
			if !isInside(realRoot, resolved) {
				return "", ErrPathEscape
			}
			// Rejoin missing tail segments
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			if !isInside(realRoot, resolved) {
				return "", ErrPathEscape
			}
			return resolved, nil
		}
		if !os.IsNotExist(lerr) {
			return "", lerr
		}
		if checkPath == realRoot {
			break
		}
		missing = append(missing, filepath.Base(checkPath))
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			break
		}
		checkPath = parent
	}

	if !isInside(realRoot, candidate) {
		return "", ErrPathEscape
	}
	return candidate, nil
}

func isInside(root, target string) bool {
	if root == target {
		return true
	}
	sep := string(os.PathSeparator)
	if !strings.HasSuffix(root, sep) {
		root += sep
	}
	return strings.HasPrefix(target, root)
}

// CleanRel turns a user-supplied path into a slash-separated path relative to
// a server root. Leading "..", backslashes and absolute prefixes are clamped
// to the root, matching SafeJoin. The root itself is ".".
func CleanRel(relPath string) string {
	cleaned := path.Clean("/" + strings.ReplaceAll(relPath, "\\", "/"))
	trimmed := strings.TrimPrefix(cleaned, "/")
	if trimmed == "" {
		return "."
	}
	return trimmed
}

// OpenRoot creates rootDir if needed and opens it as an os.Root. Every access
// through the returned Root stays inside rootDir, even if a game container
// swaps path components for symlinks while the panel is working.
func OpenRoot(rootDir string) (*os.Root, error) {
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(rootDir)
}

// rootErr reports os.Root confinement failures as ErrPathEscape.
func rootErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "path escapes from parent") {
		return fmt.Errorf("%w: %v", ErrPathEscape, err)
	}
	return err
}

func withRoot(rootDir string, fn func(root *os.Root) error) error {
	root, err := OpenRoot(rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return rootErr(fn(root))
}

func randomName(prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

func refuseSymlink(root *os.Root, rel string) error {
	fi, err := root.Lstat(rel)
	if err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to replace a symlink")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// writeStreamInRoot writes r to a temporary file next to rel and renames it
// into place. verify, when set, runs after the data is synced and before the
// rename.
func writeStreamInRoot(root *os.Root, rel string, r io.Reader, maxBytes int64, verify func() error) (int64, error) {
	if rel == "." {
		return 0, errors.New("invalid destination path")
	}
	parent := path.Dir(rel)
	if parent != "." {
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return 0, err
		}
	}
	if err := refuseSymlink(root, rel); err != nil {
		return 0, err
	}
	name, err := randomName(".write-")
	if err != nil {
		return 0, err
	}
	tmpRel := path.Join(parent, name)
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	src := r
	if maxBytes > 0 {
		src = io.LimitReader(r, maxBytes+1)
	}
	n, copyErr := io.Copy(f, src)
	syncErr := f.Sync()
	closeErr := f.Close()
	fail := func(err error) (int64, error) {
		_ = root.Remove(tmpRel)
		return n, err
	}
	if maxBytes > 0 && n > maxBytes {
		return fail(ErrFileTooBig)
	}
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		return fail(err)
	}
	if verify != nil {
		if err := verify(); err != nil {
			return fail(err)
		}
	}
	if err := refuseSymlink(root, rel); err != nil {
		return fail(err)
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		return fail(err)
	}
	return n, nil
}

// WriteStream atomically writes r to relPath inside rootDir, refusing to write
// more than maxBytes (when positive) or to replace a symlink.
func WriteStream(rootDir, relPath string, r io.Reader, maxBytes int64, verify func() error) (int64, error) {
	var n int64
	err := withRoot(rootDir, func(root *os.Root) error {
		var werr error
		n, werr = writeStreamInRoot(root, CleanRel(relPath), r, maxBytes, verify)
		return werr
	})
	return n, err
}

// ReadFileLimit reads a regular file inside rootDir, refusing files larger
// than maxBytes.
func ReadFileLimit(rootDir, relPath string, maxBytes int64) ([]byte, error) {
	var out []byte
	err := withRoot(rootDir, func(root *os.Root) error {
		f, err := root.Open(CleanRel(relPath))
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("path is not a regular file")
		}
		if maxBytes > 0 && info.Size() > maxBytes {
			return ErrFileTooBig
		}
		b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return err
		}
		if maxBytes > 0 && int64(len(b)) > maxBytes {
			return ErrFileTooBig
		}
		out = b
		return nil
	})
	return out, err
}

// Stat returns information about relPath inside rootDir.
func Stat(rootDir, relPath string) (os.FileInfo, error) {
	var info os.FileInfo
	err := withRoot(rootDir, func(root *os.Root) error {
		var serr error
		info, serr = root.Stat(CleanRel(relPath))
		return serr
	})
	return info, err
}

// Remove deletes one file or empty directory inside rootDir.
func Remove(rootDir, relPath string) error {
	rel := CleanRel(relPath)
	if rel == "." {
		return ErrDeleteRoot
	}
	return withRoot(rootDir, func(root *os.Root) error { return root.Remove(rel) })
}

// ReadDir lists relDir inside rootDir without following entry symlinks.
func ReadDir(rootDir, relDir string) ([]os.FileInfo, error) {
	var out []os.FileInfo
	err := withRoot(rootDir, func(root *os.Root) error {
		rel := CleanRel(relDir)
		d, err := root.Open(rel)
		if err != nil {
			return err
		}
		names, err := d.Readdirnames(-1)
		_ = d.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			info, err := root.Lstat(path.Join(rel, name))
			if err != nil {
				continue
			}
			out = append(out, info)
		}
		return nil
	})
	return out, err
}

func List(rootDir, relDir string) ([]Entry, error) {
	infos, err := ReadDir(rootDir, relDir)
	if err != nil {
		return nil, err
	}
	rel := CleanRel(relDir)
	entries := make([]Entry, 0, len(infos))
	for _, info := range infos {
		entries = append(entries, Entry{
			Name:      info.Name(),
			Path:      "/" + path.Join(rel, info.Name()),
			IsDir:     info.IsDir(),
			Size:      info.Size(),
			Mode:      info.Mode().String(),
			UpdatedAt: info.ModTime().UTC(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

func ReadFile(rootDir, relPath string) ([]byte, error) {
	info, err := Stat(rootDir, relPath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("path is a directory")
	}
	return ReadFileLimit(rootDir, relPath, MaxEditableBytes)
}

func WriteFile(rootDir, relPath string, data []byte) error {
	_, err := WriteStream(rootDir, relPath, bytes.NewReader(data), 0, nil)
	return err
}

func SaveUpload(rootDir, relDir, filename string, r io.Reader) error {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if base == "" || base == "." || base == ".." || base == "/" {
		return errors.New("invalid filename")
	}
	_, err := WriteStream(rootDir, path.Join(CleanRel(relDir), base), r, 0, nil)
	return err
}

// OpenRead opens a regular file inside rootDir for reading.
func OpenRead(rootDir, relPath string) (*os.File, os.FileInfo, error) {
	root, err := OpenRoot(rootDir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	f, err := root.Open(CleanRel(relPath))
	if err != nil {
		return nil, nil, rootErr(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, nil, errors.New("cannot download directory directly; compress it first")
	}
	return f, info, nil
}

func Mkdir(rootDir, relPath string) error {
	rel := CleanRel(relPath)
	if rel == "." {
		return nil
	}
	return withRoot(rootDir, func(root *os.Root) error { return root.MkdirAll(rel, 0o755) })
}

func Rename(rootDir, fromRel, toRel string) error {
	from, to := CleanRel(fromRel), CleanRel(toRel)
	if from == "." || to == "." {
		return ErrDeleteRoot
	}
	return withRoot(rootDir, func(root *os.Root) error {
		if parent := path.Dir(to); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		return root.Rename(from, to)
	})
}

func Delete(rootDir, relPath string) error {
	rel := CleanRel(relPath)
	if rel == "." {
		return ErrDeleteRoot
	}
	return withRoot(rootDir, func(root *os.Root) error { return root.RemoveAll(rel) })
}

// walkArchiveSources calls fn for every directory and regular file under each
// source path. Symlinks are skipped; name is the path stored in the archive.
func walkArchiveSources(root *os.Root, relPaths []string, skip string, fn func(p, name string, info fs.FileInfo) error) error {
	fsys := root.FS()
	for _, rp := range relPaths {
		src := CleanRel(rp)
		baseDir := path.Dir(src)
		if src == "." {
			baseDir = "."
		}
		err := fs.WalkDir(fsys, src, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if p == skip || d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return nil
			}
			name := p
			if baseDir != "." {
				name = strings.TrimPrefix(p, baseDir+"/")
			}
			if name == "." {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			return fn(p, name, info)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFromRoot(root *os.Root, p string, w io.Writer) error {
	rf, err := root.Open(p)
	if err != nil {
		return err
	}
	defer rf.Close()
	_, err = io.Copy(w, rf)
	return err
}

func Compress(rootDir string, relPaths []string, destRel string) error {
	if len(relPaths) == 0 {
		return errors.New("no files selected")
	}
	dest := CleanRel(destRel)
	if dest == "." {
		return errors.New("invalid archive destination")
	}
	return withRoot(rootDir, func(root *os.Root) error {
		parent := path.Dir(dest)
		if parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		if err := refuseSymlink(root, dest); err != nil {
			return err
		}
		name, err := randomName(".compress-")
		if err != nil {
			return err
		}
		tmpRel := path.Join(parent, name)
		f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		fail := func(err error) error {
			_ = f.Close()
			_ = root.Remove(tmpRel)
			return err
		}

		if strings.HasSuffix(strings.ToLower(dest), ".zip") {
			zw := zip.NewWriter(f)
			err := walkArchiveSources(root, relPaths, tmpRel, func(p, name string, info fs.FileInfo) error {
				if info.IsDir() {
					return nil
				}
				hdr, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				hdr.Name = name
				hdr.Method = zip.Deflate
				w, err := zw.CreateHeader(hdr)
				if err != nil {
					return err
				}
				return copyFromRoot(root, p, w)
			})
			if err == nil {
				err = zw.Close()
			}
			if err != nil {
				return fail(err)
			}
		} else {
			gw := gzip.NewWriter(f)
			tw := tar.NewWriter(gw)
			err := walkArchiveSources(root, relPaths, tmpRel, func(p, name string, info fs.FileInfo) error {
				hdr, err := tar.FileInfoHeader(info, "")
				if err != nil {
					return err
				}
				hdr.Name = name
				if err := tw.WriteHeader(hdr); err != nil {
					return err
				}
				if info.IsDir() {
					return nil
				}
				return copyFromRoot(root, p, tw)
			})
			if err == nil {
				err = tw.Close()
			}
			if err == nil {
				err = gw.Close()
			}
			if err != nil {
				return fail(err)
			}
		}
		if err := f.Sync(); err != nil {
			return fail(err)
		}
		if err := f.Close(); err != nil {
			_ = root.Remove(tmpRel)
			return err
		}
		if err := refuseSymlink(root, dest); err != nil {
			_ = root.Remove(tmpRel)
			return err
		}
		if err := root.Rename(tmpRel, dest); err != nil {
			_ = root.Remove(tmpRel)
			return err
		}
		return nil
	})
}

// Extract unpacks an archive inside rootDir. Entries are written to a private
// staging directory first and then moved into place, all through os.Root, so
// symlinks in the destination cannot redirect writes outside the server.
func Extract(rootDir, archiveRel, destDirRel string) error {
	archive, dest := CleanRel(archiveRel), CleanRel(destDirRel)
	low := strings.ToLower(archive)
	isZip := strings.HasSuffix(low, ".zip")
	if !isZip && !strings.HasSuffix(low, ".tar.gz") && !strings.HasSuffix(low, ".tgz") {
		return errors.New("unsupported archive format (use .zip, .tar.gz, or .tgz)")
	}
	return withRoot(rootDir, func(root *os.Root) error {
		af, err := root.Open(archive)
		if err != nil {
			return err
		}
		defer af.Close()
		info, err := af.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("archive is not a regular file")
		}
		if dest != "." {
			if err := root.MkdirAll(dest, 0o755); err != nil {
				return err
			}
		}
		stagingRel, err := randomName(".outpost-extract-")
		if err != nil {
			return err
		}
		if err := root.Mkdir(stagingRel, 0o700); err != nil {
			return err
		}
		defer root.RemoveAll(stagingRel)
		staging, err := root.OpenRoot(stagingRel)
		if err != nil {
			return err
		}
		defer staging.Close()
		if isZip {
			err = extractZipInto(af, info.Size(), staging)
		} else {
			err = extractTarGzInto(af, staging)
		}
		if err != nil {
			return err
		}
		return publishStaging(root, staging, stagingRel, dest)
	})
}

func publishStaging(root, staging *os.Root, stagingRel, dest string) error {
	return fs.WalkDir(staging.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		target := path.Join(dest, p)
		if d.IsDir() {
			return root.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if parent := path.Dir(target); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		if fi, lerr := root.Lstat(target); lerr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return errors.New("refusing to replace a symlink")
			}
			if fi.IsDir() {
				return fmt.Errorf("cannot replace directory %s with a file", target)
			}
		} else if !os.IsNotExist(lerr) {
			return lerr
		}
		return root.Rename(path.Join(stagingRel, p), target)
	})
}

type extractBudget struct {
	files int
	bytes int64
}

func (b *extractBudget) nextFile() error {
	b.files++
	if b.files > MaxExtractFiles {
		return ErrArchiveTooLarge
	}
	return nil
}

func (b *extractBudget) writeFile(dst *os.Root, rel string, r io.Reader) error {
	if parent := path.Dir(rel); parent != "." {
		if err := dst.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	out, err := dst.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	remaining := MaxExtractBytes - b.bytes
	if remaining <= 0 {
		_ = out.Close()
		return ErrArchiveTooLarge
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, remaining+1))
	closeErr := out.Close()
	b.bytes += n
	if b.bytes > MaxExtractBytes {
		return ErrArchiveTooLarge
	}
	return errors.Join(copyErr, closeErr)
}

func extractZipInto(r io.ReaderAt, size int64, dst *os.Root) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	var budget extractBudget
	for _, f := range zr.File {
		if err := budget.nextFile(); err != nil {
			return err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel := CleanRel(f.Name)
		if rel == "." {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := dst.MkdirAll(rel, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = budget.writeFile(dst, rel, rc)
		_ = rc.Close()
		if err != nil {
			return fmt.Errorf("zip entry %q: %w", f.Name, err)
		}
	}
	return nil
}

func extractTarGzInto(r io.Reader, dst *os.Root) error {
	gr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	var budget extractBudget
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := budget.nextFile(); err != nil {
			return err
		}
		rel := CleanRel(hdr.Name)
		if rel == "." {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := dst.MkdirAll(rel, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := budget.writeFile(dst, rel, tr); err != nil {
				return fmt.Errorf("tar entry %q: %w", hdr.Name, err)
			}
		}
	}
}

func DirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}
