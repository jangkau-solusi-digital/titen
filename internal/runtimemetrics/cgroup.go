package runtimemetrics

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// cgroupUnlimitedV1 is the smallest value cgroup v1 uses to mean "no memory limit" (the page-aligned max int64).
const cgroupUnlimitedV1 = int64(1) << 62

// cgroupV2 reads the unified hierarchy (memory.max, cpu.max, ...) in one directory.
type cgroupV2 struct {
	dir string
}

// cgroupV1 reads the legacy hierarchy, where memory and cpu are separate controllers.
type cgroupV1 struct {
	memory string
	cpu    string
}

// detectCgroup finds this process's cgroup from procFile (/proc/self/cgroup) under root (/sys/fs/cgroup). It
// returns nil when there is none to read, e.g. on macOS or with cgroups unmounted.
func detectCgroup(procFile, root string) cgroupStats {
	b, err := os.ReadFile(procFile)
	if err != nil {
		return nil
	}

	paths := parseProcCgroup(b)

	if p, ok := paths[""]; ok {
		if dir := cgroupDir(root, p, "memory.current"); dir != "" {
			return cgroupV2{dir: dir}
		}
	}

	v1 := cgroupV1{
		memory: cgroupDir(filepath.Join(root, "memory"), paths["memory"], "memory.usage_in_bytes"),
		cpu:    cgroupDir(filepath.Join(root, "cpu"), paths["cpu"], "cpu.cfs_quota_us"),
	}
	if v1.memory == "" && v1.cpu == "" {
		return nil
	}

	return v1
}

// memoryLimit reads memory.max ("max" means no limit).
func (c cgroupV2) memoryLimit() (int64, bool) { return readLimit(filepath.Join(c.dir, "memory.max")) }

// memoryUsage reads memory.current: everything charged to the cgroup, page cache included.
func (c cgroupV2) memoryUsage() (int64, bool) { return readInt(filepath.Join(c.dir, "memory.current")) }

// memoryInactiveFile reads inactive_file from memory.stat: page cache the kernel reclaims before an OOM kill.
func (c cgroupV2) memoryInactiveFile() (int64, bool) {
	return readStat(filepath.Join(c.dir, "memory.stat"), "inactive_file")
}

// cpuLimit reads cpu.max ("$QUOTA $PERIOD", or "max $PERIOD" for no limit) as a number of cores.
func (c cgroupV2) cpuLimit() (float64, bool) {
	b, err := os.ReadFile(filepath.Join(c.dir, "cpu.max"))
	if err != nil {
		return 0, false
	}

	fields := strings.Fields(string(b))
	if len(fields) != 2 {
		return 0, false
	}

	return quotaCores(fields[0], fields[1])
}

// cpuThrottling reads nr_periods, nr_throttled and throttled_usec from cpu.stat.
func (c cgroupV2) cpuThrottling() (throttling, bool) {
	stat, ok := readStats(filepath.Join(c.dir, "cpu.stat"))
	if !ok {
		return throttling{}, false
	}

	return throttling{
		periods:   stat["nr_periods"],
		throttled: stat["nr_throttled"],
		time:      time.Duration(stat["throttled_usec"]) * time.Microsecond,
	}, true
}

// memoryLimit reads memory.limit_in_bytes (a huge value means no limit).
func (c cgroupV1) memoryLimit() (int64, bool) {
	v, ok := readInt(filepath.Join(c.memory, "memory.limit_in_bytes"))
	if !ok || v >= cgroupUnlimitedV1 {
		return 0, false
	}

	return v, true
}

// memoryUsage reads memory.usage_in_bytes.
func (c cgroupV1) memoryUsage() (int64, bool) {
	return readInt(filepath.Join(c.memory, "memory.usage_in_bytes"))
}

// memoryInactiveFile reads total_inactive_file from memory.stat.
func (c cgroupV1) memoryInactiveFile() (int64, bool) {
	return readStat(filepath.Join(c.memory, "memory.stat"), "total_inactive_file")
}

// cpuLimit reads cpu.cfs_quota_us (-1 means no limit) and cpu.cfs_period_us as a number of cores.
func (c cgroupV1) cpuLimit() (float64, bool) {
	quota, err := os.ReadFile(filepath.Join(c.cpu, "cpu.cfs_quota_us"))
	if err != nil {
		return 0, false
	}

	period, err := os.ReadFile(filepath.Join(c.cpu, "cpu.cfs_period_us"))
	if err != nil {
		return 0, false
	}

	return quotaCores(strings.TrimSpace(string(quota)), strings.TrimSpace(string(period)))
}

// cpuThrottling reads nr_periods, nr_throttled and throttled_time (nanoseconds) from cpu.stat.
func (c cgroupV1) cpuThrottling() (throttling, bool) {
	stat, ok := readStats(filepath.Join(c.cpu, "cpu.stat"))
	if !ok {
		return throttling{}, false
	}

	return throttling{
		periods:   stat["nr_periods"],
		throttled: stat["nr_throttled"],
		time:      time.Duration(stat["throttled_time"]),
	}, true
}

// parseProcCgroup maps each controller in /proc/self/cgroup ("ID:controllers:path") to its path. The cgroup v2
// entry has no controllers, so it is stored under "".
func parseProcCgroup(b []byte) map[string]string {
	paths := map[string]string{}

	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), ":", 3)
		if len(parts) != 3 {
			continue
		}

		if parts[1] == "" {
			paths[""] = parts[2]
			continue
		}

		for _, controller := range strings.Split(parts[1], ",") {
			paths[controller] = parts[2]
		}
	}

	return paths
}

// cgroupDir returns the directory holding probe: the process's own cgroup under mount, or the mount itself (a
// container with its own cgroup namespace sees its cgroup at the mount root). "" when neither has it.
func cgroupDir(mount, path, probe string) string {
	for _, dir := range []string{filepath.Join(mount, path), mount} {
		if _, err := os.Stat(filepath.Join(dir, probe)); err == nil {
			return dir
		}
	}

	return ""
}

// quotaCores turns a CFS quota and period (microseconds) into cores; "max" or a negative quota means no limit.
func quotaCores(quota, period string) (float64, bool) {
	q, err := strconv.ParseFloat(quota, 64)
	if err != nil || q <= 0 {
		return 0, false
	}

	p, err := strconv.ParseFloat(period, 64)
	if err != nil || p <= 0 {
		return 0, false
	}

	return q / p, true
}

// readInt reads a file holding one integer.
func readInt(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}

	v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0, false
	}

	return v, true
}

// readLimit reads a cgroup v2 limit file: an integer, or "max" for no limit.
func readLimit(path string) (int64, bool) {
	v, ok := readInt(path)
	if !ok || v <= 0 {
		return 0, false
	}

	return v, true
}

// readStat reads one key from a flat-keyed file such as memory.stat.
func readStat(path, key string) (int64, bool) {
	stat, ok := readStats(path)
	if !ok {
		return 0, false
	}

	v, ok := stat[key]

	return v, ok
}

// readStats parses a flat-keyed file ("key value" per line).
func readStats(path string) (map[string]int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}

	stat := map[string]int64{}

	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}

		if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
			stat[fields[0]] = v
		}
	}

	return stat, true
}
