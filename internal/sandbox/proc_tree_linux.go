// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package sandbox

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// KillsWholeTree reports whether killing a run kills every process it
// started, those in process groups of their own included: on Linux, where
// descendants reads them from /proc.
func KillsWholeTree() bool { return true }

// descendants is every process whose chain of parents reaches root, read
// from /proc: each /proc/<pid>/stat gives the process's parent as the second
// field after its parenthesised name (which may itself hold spaces or
// parentheses, so it is read from the last ')').
//
// Every process on the host is read, because this kernel's
// /proc/<pid>/task/<tid>/children (CONFIG_PROC_CHILDREN) is not always built
// (Ubuntu 26.04's 7.0 kernel has none), and a kill walks the tree at least
// twice. So the walk lists /proc once and reads each stat into one reused
// buffer: through filepath.Glob (which stats every match) and os.ReadFile a
// round took 75 ms on a desktop with 1,500 processes, and this takes 8-10 ms.
// Only the start of a stat line is needed, and every field after the name is
// a number or a state letter, so a read cut short at the buffer's end still
// holds the name's last ')' and the parent.
func descendants(root int) []int {
	d, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	names, _ := d.Readdirnames(-1)
	_ = d.Close()
	buf := make([]byte, 1024)
	children := map[int][]int{}
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		if ppid, ok := parentOf(name, buf); ok {
			children[ppid] = append(children[ppid], pid)
		}
	}
	var out []int
	queue := []int{root}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, c := range children[next] {
			out = append(out, c)
			queue = append(queue, c)
		}
	}
	return out
}

// parentOf reads the parent pid from /proc/<pid>/stat into buf.
func parentOf(pid string, buf []byte) (int, bool) {
	fd, err := syscall.Open("/proc/"+pid+"/stat", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, false
	}
	n, err := syscall.Read(fd, buf)
	_ = syscall.Close(fd)
	if err != nil || n <= 0 {
		return 0, false
	}
	s := buf[:n]
	end := bytes.LastIndexByte(s, ')')
	if end < 0 {
		return 0, false
	}
	f := strings.Fields(string(s[end+1:]))
	if len(f) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(f[1])
	return ppid, err == nil
}
