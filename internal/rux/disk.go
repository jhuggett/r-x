package rux

import (
	"os"
	"syscall"
)

// diskSpace is the size and free space of the volume holding path: for an authority, its home,
// where the guests' disk images and the data folder live. A full one stops guests starting
// and turns their disks read-only.
func diskSpace(path string) (total, free uint64) {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, 0
	}
	return st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize)
}

func homeDisk() (total, free uint64) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	return diskSpace(home)
}

// diskTone is how worrying a volume's free space is: under 10 GB or 5% is a warning, under
// 3 GB an error.
func diskTone(total, free uint64) string {
	switch {
	case total == 0:
		return ""
	case free < 3<<30:
		return "error"
	case free < 10<<30 || free*20 < total:
		return "warn"
	}
	return "green"
}
