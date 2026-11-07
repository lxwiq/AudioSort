package core

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// errorNotSameDevice is ERROR_NOT_SAME_DEVICE, what Windows reports instead of
// EXDEV when a rename or hard link crosses volumes.
const errorNotSameDevice = syscall.Errno(17)

// isCrossDevice reports whether err comes from a rename or link across
// filesystems, where the only way to move a file is copy + remove.
func isCrossDevice(err error) bool {
	if errors.Is(err, syscall.EXDEV) {
		return true
	}
	var errno syscall.Errno
	return runtime.GOOS == "windows" && errors.As(err, &errno) && errno == errorNotSameDevice
}

// copyAndHash copies the content of the file at src into dst. When withHash is
// set it also returns the SHA-256 of the bytes read from src.
func copyAndHash(dst io.Writer, src string, withHash bool) ([sha256.Size]byte, int64, error) {
	var sum [sha256.Size]byte

	in, err := os.Open(src)
	if err != nil {
		return sum, 0, err
	}
	defer in.Close()

	var r io.Reader = in
	var h hash.Hash
	if withHash {
		h = sha256.New()
		r = io.TeeReader(in, h)
	}

	n, err := io.Copy(dst, r)
	if err != nil {
		return sum, n, err
	}
	if h != nil {
		copy(sum[:], h.Sum(nil))
	}
	return sum, n, nil
}

// hashFile returns the SHA-256 of the file content.
func hashFile(path string) ([sha256.Size]byte, error) {
	sum, _, err := copyAndHash(io.Discard, path, true)
	return sum, err
}

// sameContent reports whether the files a and b hold exactly the same bytes.
// The sizes are passed in so that the common "different size" case reads
// nothing.
func sameContent(a, b string, sizeA, sizeB int64) (bool, error) {
	if sizeA != sizeB {
		return false, nil
	}

	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()

	const chunk = 64 * 1024
	bufA := make([]byte, chunk)
	bufB := make([]byte, chunk)
	for {
		na, errA := io.ReadFull(fa, bufA)
		nb, errB := io.ReadFull(fb, bufB)
		if !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false, nil
		}
		endA := errors.Is(errA, io.EOF) || errors.Is(errA, io.ErrUnexpectedEOF)
		endB := errors.Is(errB, io.EOF) || errors.Is(errB, io.ErrUnexpectedEOF)
		switch {
		case errA != nil && !endA:
			return false, errA
		case errB != nil && !endB:
			return false, errB
		case endA || endB:
			return endA && endB, nil
		}
	}
}

// mkdirAllTracked is os.MkdirAll that also returns the directories it had to
// create, shallowest first, so a failed operation can remove them again.
func mkdirAllTracked(dir string) ([]string, error) {
	var missing []string
	for d := filepath.Clean(dir); ; {
		if _, err := os.Lstat(d); err == nil || !errors.Is(err, fs.ErrNotExist) {
			break
		}
		missing = append(missing, d)
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}

	err := os.MkdirAll(dir, 0o755)

	created := make([]string, 0, len(missing))
	for i := len(missing) - 1; i >= 0; i-- {
		if info, statErr := os.Lstat(missing[i]); statErr == nil && info.IsDir() {
			created = append(created, missing[i])
		}
	}
	return created, err
}
