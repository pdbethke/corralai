// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// KillsWholeTree reports whether killing a run kills every process it
// started, those in process groups of their own included: on Linux, where
// descendants reads them from /proc.
func KillsWholeTree() bool { return true }

// descendants is every process whose chain of parents reaches root, read
// from /proc: each /proc/<pid>/stat gives the process's parent as the second
// field after its parenthesised name (which may itself hold spaces or
// parentheses, so it is read from the last ')').
func descendants(root int) []int {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	children := map[int][]int{}
	for _, p := range stats {
		b, err := os.ReadFile(p) // #nosec G304 -- a /proc stat file
		if err != nil {
			continue
		}
		s := string(b)
		end := strings.LastIndexByte(s, ')')
		if end < 0 {
			continue
		}
		f := strings.Fields(s[end+1:])
		if len(f) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		children[ppid] = append(children[ppid], pid)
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
