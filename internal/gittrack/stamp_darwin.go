package gittrack

import "syscall"

func inodeOf(st *syscall.Stat_t) (ino uint64, changed int64) {
	return st.Ino, st.Ctimespec.Nano()
}
