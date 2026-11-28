// SPDX-License-Identifier: Elastic-2.0

//go:build unix && !linux

package sandbox

// KillsWholeTree reports whether killing a run kills every process it
// started: not here, where a child in a process group of its own is not
// found.
func KillsWholeTree() bool { return false }

// descendants is none where there is no /proc to read them from (macOS): a
// command's processes are then killed by their process group alone, and a
// child in a group of its own outlives the kill (killProcGroup).
func descendants(int) []int { return nil }
