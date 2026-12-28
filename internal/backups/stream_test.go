package backups

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamRoundTripAndScratchUse(t *testing.T) {
	for _, mode := range []archiveMode{offlineArchive, liveArchive} {
		for _, size := range []int{0, memorySnapshotLimit, memorySnapshotLimit + 1, 2 << 20} {
			t.Run(fmt.Sprintf("mode%d/size%d", mode, size), func(t *testing.T) {
				src, out := t.TempDir(), t.TempDir()
				dest := filepath.Join(t.TempDir(), "archive")
				content := bytes.Repeat([]byte("a"), size)
				if err := os.WriteFile(filepath.Join(src, "region"), content, 0600); err != nil {
					t.Fatal(err)
				}
				scratch := dest + ".snap"
				spill := mode == liveArchive && size > memorySnapshotLimit
				// Occupy the scratch path to prove the other cases perform no disk staging.
				if !spill {
					if err := os.Mkdir(scratch, 0700); err != nil {
						t.Fatal(err)
					}
				}
				_, sum, _, err := archiveServerDir(t.Context(), src, dest, mode, maxRestoreBytes)
				if err != nil {
					t.Fatal(err)
				}
				if got, err := hashFile(dest); err != nil || got != sum {
					t.Fatalf("archive hash mismatch: %v", err)
				}
				if spill {
					if _, err = os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("left scratch file")
					}
				}
				releaseArchive(dest)
				if err = extractBackupArchive(dest, out, maxRestoreBytes); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(out, "region"))
				if err != nil || !bytes.Equal(content, got) {
					t.Fatalf("restore mismatch: %v", err)
				}
			})
		}
	}
}

type afterChunk func()

func (f afterChunk) Write(p []byte) (int, error) { f(); return len(p), nil }

func TestStableCopyRejectsMutationAndCancellation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, cancelMidway := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if err = root.WriteFile("file", make([]byte, 128<<10), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := root.Stat("file")
		if err != nil {
			t.Fatal(err)
		}
		chunks := 0
		dst := afterChunk(func() {
			chunks++
			if chunks != 1 {
				return
			}
			if cancelMidway {
				cancel()
				return
			}
			if err := root.Rename("file", "moved"); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile("file", []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
		})
		err = copyStable(ctx, dst, root, "file", info)
		cancel()
		if err == nil {
			t.Fatal("accepted changed or canceled input")
		}
		if cancelMidway && (!errors.Is(err, context.Canceled) || chunks != 1) {
			t.Fatalf("read %d chunks, error %v", chunks, err)
		}
	}
}

func BenchmarkArchive(b *testing.B) {
	for _, mode := range []archiveMode{offlineArchive, liveArchive} {
		b.Run(fmt.Sprintf("mode%d", mode), func(b *testing.B) {
			src := b.TempDir()
			dst := filepath.Join(b.TempDir(), "backup")
			for i := range 128 {
				if err := os.WriteFile(filepath.Join(src, fmt.Sprint(i)), bytes.Repeat([]byte("world123"), 4096), 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.SetBytes(128 * 32768)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, _, err := archiveServerDir(b.Context(), src, dst, mode, maxRestoreBytes); err != nil {
					b.Fatal(err)
				}
				if err := os.Remove(dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
