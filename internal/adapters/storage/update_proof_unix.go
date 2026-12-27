//go:build linux || darwin

package storage

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"

	"golang.org/x/sys/unix"
)

// An unordered directory read may change order, which safely causes a miss.
// Use single-component, no-follow stats relative to the verified open directory.
func updateProof(root *os.Root) string {
	info, err := root.Lstat(updateDir)
	if err != nil || !info.IsDir() {
		return ""
	}
	dir, err := root.Open(updateDir)
	if err != nil {
		return ""
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return ""
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return ""
	}
	h := sha256.New()
	fd := int(dir.Fd())
	var st unix.Stat_t
	var buf [64]byte
	for _, name := range names {
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ctim.Sec == 0 {
			return ""
		}
		for i, v := range [...]uint64{uint64(st.Dev), uint64(st.Ino), uint64(st.Size), uint64(st.Mtim.Sec), uint64(st.Mtim.Nsec), uint64(st.Ctim.Sec), uint64(st.Ctim.Nsec), uint64(len(name))} {
			binary.LittleEndian.PutUint64(buf[i*8:], v)
		}
		h.Write(buf[:])
		h.Write([]byte(name))
	}
	after, err := root.Lstat(updateDir)
	if err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
