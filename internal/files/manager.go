package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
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

// SafeJoin resolves relPath inside rootDir and guarantees the resulting path
// does not escape rootDir via '..' traversal or symlinks.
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

func List(rootDir, relDir string) ([]Entry, error) {
	target, err := SafeJoin(rootDir, relDir)
	if err != nil {
		return nil, err
	}
	realRoot, _ := SafeJoin(rootDir, "")
	items, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(items))
	for _, it := range items {
		info, err := it.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(target, it.Name())
		rel, _ := filepath.Rel(realRoot, full)
		entries = append(entries, Entry{
			Name:      it.Name(),
			Path:      "/" + filepath.ToSlash(rel),
			IsDir:     it.IsDir(),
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
	target, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("path is a directory")
	}
	if info.Size() > MaxEditableBytes {
		return nil, ErrFileTooBig
	}
	return os.ReadFile(target)
}

func WriteFile(rootDir, relPath string, data []byte) error {
	target, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(target); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to replace a symlink")
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func stageExtract(destDir string, extract func(staging string) error) error {
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(parent, ".extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := extract(staging); err != nil {
		return err
	}
	return publishStaging(staging, destDir)
}

func publishStaging(staging, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	return filepath.Walk(staging, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(staging, p)
		if rerr != nil || rel == "." {
			return rerr
		}
		target := filepath.Join(dest, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to replace a symlink")
		}
		_ = os.Remove(target)
		return os.Rename(p, target)
	})
}

func SaveUpload(rootDir, relDir, filename string, r io.Reader) error {
	base := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	if base == "" || base == "." || base == ".." {
		return errors.New("invalid filename")
	}
	rel := strings.TrimRight(relDir, "/") + "/" + base
	target, err := SafeJoin(rootDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, r)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func OpenRead(rootDir, relPath string) (*os.File, os.FileInfo, error) {
	target, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, nil, errors.New("cannot download directory directly; compress it first")
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, nil, err
	}
	return f, info, nil
}

func Mkdir(rootDir, relPath string) error {
	target, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return err
	}
	return os.MkdirAll(target, 0o755)
}

func Rename(rootDir, fromRel, toRel string) error {
	src, err := SafeJoin(rootDir, fromRel)
	if err != nil {
		return err
	}
	dst, err := SafeJoin(rootDir, toRel)
	if err != nil {
		return err
	}
	root, _ := SafeJoin(rootDir, "")
	if src == root || dst == root {
		return ErrDeleteRoot
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func Delete(rootDir, relPath string) error {
	target, err := SafeJoin(rootDir, relPath)
	if err != nil {
		return err
	}
	root, _ := SafeJoin(rootDir, "")
	if target == root {
		return ErrDeleteRoot
	}
	return os.RemoveAll(target)
}

func Compress(rootDir string, relPaths []string, destRel string) error {
	if len(relPaths) == 0 {
		return errors.New("no files selected")
	}
	dest, err := SafeJoin(rootDir, destRel)
	if err != nil {
		return err
	}
	root, _ := SafeJoin(rootDir, "")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}

	if strings.HasSuffix(strings.ToLower(destRel), ".zip") {
		f, err := os.Create(dest)
		if err != nil {
			return err
		}
		zw := zip.NewWriter(f)
		for _, rp := range relPaths {
			src, err := SafeJoin(rootDir, rp)
			if err != nil {
				_ = zw.Close()
				_ = f.Close()
				return err
			}
			baseDir := filepath.Dir(src)
			if src == root {
				baseDir = root
			}
			err = filepath.Walk(src, func(p string, info os.FileInfo, werr error) error {
				if werr != nil || info.IsDir() || p == dest {
					return werr
				}
				if info.Mode()&os.ModeSymlink != 0 {
					return nil
				}
				rel, err := filepath.Rel(baseDir, p)
				if err != nil {
					return err
				}
				hdr, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				hdr.Name = filepath.ToSlash(rel)
				hdr.Method = zip.Deflate
				w, err := zw.CreateHeader(hdr)
				if err != nil {
					return err
				}
				rf, err := os.Open(p)
				if err != nil {
					return err
				}
				_, err = io.Copy(w, rf)
				_ = rf.Close()
				return err
			})
			if err != nil {
				_ = zw.Close()
				_ = f.Close()
				return err
			}
		}
		if err := zw.Close(); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}

	// Default: .tar.gz
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, rp := range relPaths {
		src, err := SafeJoin(rootDir, rp)
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			_ = f.Close()
			return err
		}
		baseDir := filepath.Dir(src)
		if src == root {
			baseDir = root
		}
		err = filepath.Walk(src, func(p string, info os.FileInfo, werr error) error {
			if werr != nil || p == dest {
				return werr
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(baseDir, p)
			if err != nil || rel == "." {
				return err
			}
			hdr, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			hdr.Name = filepath.ToSlash(rel)
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			rf, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, rf)
			_ = rf.Close()
			return err
		})
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			_ = f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		_ = f.Close()
		return err
	}
	if err := gw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func Extract(rootDir, archiveRel, destDirRel string) error {
	archivePath, err := SafeJoin(rootDir, archiveRel)
	if err != nil {
		return err
	}
	destDir, err := SafeJoin(rootDir, destDirRel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}

	low := strings.ToLower(archivePath)
	if strings.HasSuffix(low, ".zip") {
		return extractZipSafe(archivePath, destDir)
	}
	if strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz") {
		return extractTarGzSafe(archivePath, destDir)
	}
	return errors.New("unsupported archive format (use .zip, .tar.gz, or .tgz)")
}

func extractZipSafe(zipPath, destDir string) error {
	return stageExtract(destDir, func(staging string) error {
		return extractZipInto(zipPath, staging)
	})
}

func extractZipInto(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	var totalBytes int64
	fileCount := 0
	for _, f := range r.File {
		fileCount++
		if fileCount > MaxExtractFiles {
			return ErrArchiveTooLarge
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		target, err := SafeJoin(destDir, f.Name)
		if err != nil {
			return fmt.Errorf("unsafe zip entry %q: %w", f.Name, err)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o644)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remaining := MaxExtractBytes - totalBytes
		if remaining <= 0 {
			_ = out.Close()
			_ = rc.Close()
			return ErrArchiveTooLarge
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		_ = out.Close()
		_ = rc.Close()
		totalBytes += n
		if totalBytes > MaxExtractBytes {
			return ErrArchiveTooLarge
		}
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func extractTarGzSafe(tarPath, destDir string) error {
	return stageExtract(destDir, func(staging string) error {
		return extractTarGzInto(tarPath, staging)
	})
}

func extractTarGzInto(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gw, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gw.Close()
	tr := tar.NewReader(gw)
	var totalBytes int64
	fileCount := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		fileCount++
		if fileCount > MaxExtractFiles {
			return ErrArchiveTooLarge
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		target, err := SafeJoin(destDir, hdr.Name)
		if err != nil {
			return fmt.Errorf("unsafe tar entry %q: %w", hdr.Name, err)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag == tar.TypeReg {
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o644)
			if err != nil {
				return err
			}
			remaining := MaxExtractBytes - totalBytes
			if remaining <= 0 {
				_ = out.Close()
				return ErrArchiveTooLarge
			}
			n, copyErr := io.Copy(out, io.LimitReader(tr, remaining+1))
			_ = out.Close()
			totalBytes += n
			if totalBytes > MaxExtractBytes {
				return ErrArchiveTooLarge
			}
			if copyErr != nil {
				return copyErr
			}
		}
	}
	return nil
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
