package runtimemetrics

import "time"

// Default cgroup locations on Linux.
const (
	procCgroupFile = "/proc/self/cgroup"
	cgroupRoot     = "/sys/fs/cgroup"
)

// cgroupStats reads the container's limits and usage from one cgroup hierarchy (v1 or v2). Every reading
// reports false when the file is missing or the resource is unlimited.
type cgroupStats interface {
	memoryLimit() (int64, bool)
	memoryUsage() (int64, bool)
	memoryInactiveFile() (int64, bool)
	cpuLimit() (float64, bool)
	cpuThrottling() (throttling, bool)
}

// throttling is the CFS bandwidth counters of a cgroup: periods with runnable work, periods where the quota ran
// out, and the total time the cgroup was stopped.
type throttling struct {
	periods   int64
	throttled int64
	time      time.Duration
}
