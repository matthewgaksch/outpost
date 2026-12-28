package backups

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

type archiveMode int

const (
	offlineArchive archiveMode = iota
	liveArchive
	liveVelocityArchive
)

// Bound cancellation latency to a single read or write plus compression of
// one chunk. A blocked filesystem call itself cannot be interrupted here.
type checkedReader struct {
	ctx context.Context
	src io.Reader
}

func (r checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p[:min(len(p), 32<<10)])
}

func copyStable(ctx context.Context, dst io.Writer, root *os.Root, rel string, info os.FileInfo) error {
	f, err := openRegularFile(root.Open, rel, openTimeout)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return fmt.Errorf("file changed before copy: %s", rel)
	}
	adviseStream(f)
	if _, err = io.CopyN(dst, checkedReader{ctx, f}, info.Size()); err != nil {
		return err
	}
	current, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || info.Size() != current.Size() || info.Mode() != current.Mode() || !info.ModTime().Equal(current.ModTime()) {
		return fmt.Errorf("file changed during copy: %s", rel)
	}
	return ctx.Err()
}

const memorySnapshotLimit = 256 << 10

// Live files can grow or shrink. Freeze their actual length before writing
// a tar header, reusing one small buffer per archive and spilling larger
// files to private scratch space. Only spilled files require a disk sync.
func snapshotLive(ctx context.Context, tw *tar.Writer, hdr *tar.Header, root *os.Root, rel string, info os.FileInfo, scratch string, remaining int64, buf *bytes.Buffer) error {
	in, err := openRegularFile(root.Open, rel, openTimeout)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return fmt.Errorf("file changed before snapshot: %s", rel)
	}
	adviseStream(in)
	src := io.LimitReader(checkedReader{ctx, in}, remaining+1)
	buf.Reset()
	n, err := io.CopyN(buf, src, memorySnapshotLimit+1)
	if err != nil && err != io.EOF {
		return err
	}
	var frozen io.Reader = buf
	if n > memorySnapshotLimit {
		tmp, err := os.OpenFile(scratch, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer os.Remove(scratch)
		defer tmp.Close()
		n, err = io.Copy(tmp, io.MultiReader(buf, src))
		if err != nil {
			return err
		}
		if err = tmp.Sync(); err != nil {
			return err
		}
		if _, err = tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		frozen = tmp
	}
	if n > remaining {
		return errors.New("backup exceeds restore payload limit")
	}
	hdr.Size = n
	if err = tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.CopyN(tw, checkedReader{ctx, frozen}, n)
	return err
}
