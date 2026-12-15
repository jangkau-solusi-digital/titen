// Testify, table-driven. An internal test: the cgroup readers run against cgroup files written to a temp dir (the
// real implementation over a fake filesystem), and the metric registration against a generated cgroupStats mock.
package runtimemetrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/jangkau-solusi-digital/titen/internal/metrictest"
)

var (
	v2Limited = map[string]string{
		"memory.max":     "536870912\n",
		"memory.current": "209715200\n",
		"memory.stat":    "anon 150000000\nfile 59715200\ninactive_file 52428800\nactive_file 7286400\n",
		"cpu.max":        "150000 100000\n",
		"cpu.stat":       "usage_usec 9000000\nnr_periods 1200\nnr_throttled 300\nthrottled_usec 4500000\n",
	}
	v2Unlimited = map[string]string{"memory.current": "1024\n", "memory.max": "max\n", "cpu.max": "max 100000\n"}

	v1LimitedMemory = map[string]string{
		"memory.limit_in_bytes": "268435456\n",
		"memory.usage_in_bytes": "104857600\n",
		"memory.stat":           "cache 20000000\ntotal_inactive_file 10485760\n",
	}
	v1LimitedCPU = map[string]string{
		"cpu.cfs_quota_us":  "50000\n",
		"cpu.cfs_period_us": "100000\n",
		"cpu.stat":          "nr_periods 10\nnr_throttled 4\nthrottled_time 2000000000\n",
	}
	v1UnlimitedMemory = map[string]string{"memory.limit_in_bytes": "9223372036854771712\n", "memory.usage_in_bytes": "1\n"}
	v1UnlimitedCPU    = map[string]string{"cpu.cfs_quota_us": "-1\n", "cpu.cfs_period_us": "100000\n"}
)

type reading[V any] struct {
	value V
	ok    bool
}

func setupCgroupV2Test(t *testing.T, files map[string]string) cgroupV2 {
	t.Helper()

	root := t.TempDir()
	writeFiles(t, root, files)

	return cgroupV2{dir: root}
}

func setupCgroupV1Test(t *testing.T, memory, cpu map[string]string) cgroupV1 {
	t.Helper()

	root := t.TempDir()
	writeFiles(t, filepath.Join(root, "memory"), memory)
	writeFiles(t, filepath.Join(root, "cpu"), cpu)

	cg, _ := detectCgroup(writeFile(t, t.TempDir(), "cgroup", "3:memory:/\n2:cpu,cpuacct:/\n"), root).(cgroupV1)

	return cg
}

func TestDetectCgroup(t *testing.T) {
	t.Parallel()

	type args struct {
		procCgroup string
		layout     map[string]map[string]string
		noProcFile bool
	}
	tests := []struct {
		name string
		args args
		want any
	}{
		{
			name: "given a v2 cgroup namespace when detected then reads the mount root",
			args: args{procCgroup: "0::/\n", layout: map[string]map[string]string{".": v2Limited}},
			want: cgroupV2{},
		},
		{
			name: "given the host v2 namespace when detected then reads the sub-directory",
			args: args{procCgroup: "0::/kubepods/pod1/c1\n", layout: map[string]map[string]string{"kubepods/pod1/c1": v2Limited}},
			want: cgroupV2{},
		},
		{
			name: "given a v1 hierarchy when detected then reads the memory and cpu controllers",
			args: args{
				procCgroup: "12:memory:/docker/abc\n4:cpu,cpuacct:/docker/abc\n1:name=systemd:/docker/abc\n",
				layout:     map[string]map[string]string{"memory": v1LimitedMemory, "cpu": v1LimitedCPU},
			},
			want: cgroupV1{},
		},
		{
			name: "given no /proc/self/cgroup when detected then returns nil",
			args: args{noProcFile: true},
		},
		{
			name: "given nothing mounted when detected then returns nil",
			args: args{procCgroup: "0::/\n"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			for dir, files := range tt.args.layout {
				writeFiles(t, filepath.Join(root, dir), files)
			}
			proc := filepath.Join(t.TempDir(), "missing")
			if !tt.args.noProcFile {
				proc = writeFile(t, t.TempDir(), "cgroup", tt.args.procCgroup)
			}

			got := detectCgroup(proc, root)

			assert.IsType(t, tt.want, got)
		})
	}
}

func TestCgroupV2_memoryLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  reading[int64]
	}{
		{name: "given memory.max when read then returns the limit", files: v2Limited, want: reading[int64]{536870912, true}},
		{name: "given memory.max of max when read then reports no limit", files: v2Unlimited},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV2Test(t, tt.files).memoryLimit()

			assert.Equal(t, tt.want, reading[int64]{v, ok})
		})
	}
}

func TestCgroupV2_memoryUsage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  reading[int64]
	}{
		{name: "given memory.current when read then returns the usage", files: v2Limited, want: reading[int64]{209715200, true}},
		{name: "given an unlimited cgroup when read then still returns the usage", files: v2Unlimited, want: reading[int64]{1024, true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV2Test(t, tt.files).memoryUsage()

			assert.Equal(t, tt.want, reading[int64]{v, ok})
		})
	}
}

func TestCgroupV2_memoryInactiveFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  reading[int64]
	}{
		{name: "given memory.stat when read then returns inactive_file", files: v2Limited, want: reading[int64]{52428800, true}},
		{name: "given no memory.stat when read then reports nothing", files: v2Unlimited},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV2Test(t, tt.files).memoryInactiveFile()

			assert.Equal(t, tt.want, reading[int64]{v, ok})
		})
	}
}

func TestCgroupV2_cpuLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  reading[float64]
	}{
		{name: "given a quota of 1.5 periods when read then returns 1.5 cores", files: v2Limited, want: reading[float64]{1.5, true}},
		{name: "given cpu.max of max when read then reports no limit", files: v2Unlimited},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV2Test(t, tt.files).cpuLimit()

			assert.Equal(t, tt.want, reading[float64]{v, ok})
		})
	}
}

func TestCgroupV2_cpuThrottling(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		want  reading[throttling]
	}{
		{
			name:  "given cpu.stat when read then returns periods, throttled periods and time",
			files: v2Limited,
			want:  reading[throttling]{throttling{periods: 1200, throttled: 300, time: 4500 * time.Millisecond}, true},
		},
		{name: "given no cpu.stat when read then reports nothing", files: v2Unlimited},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV2Test(t, tt.files).cpuThrottling()

			assert.Equal(t, tt.want, reading[throttling]{v, ok})
		})
	}
}

func TestCgroupV1_memoryLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		memory map[string]string
		want   reading[int64]
	}{
		{name: "given memory.limit_in_bytes when read then returns the limit", memory: v1LimitedMemory, want: reading[int64]{268435456, true}},
		{name: "given the near-max sentinel when read then reports no limit", memory: v1UnlimitedMemory},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV1Test(t, tt.memory, v1LimitedCPU).memoryLimit()

			assert.Equal(t, tt.want, reading[int64]{v, ok})
		})
	}
}

func TestCgroupV1_memoryUsage(t *testing.T) {
	t.Parallel()

	v, ok := setupCgroupV1Test(t, v1LimitedMemory, v1LimitedCPU).memoryUsage()

	assert.Equal(t, reading[int64]{104857600, true}, reading[int64]{v, ok})
}

func TestCgroupV1_memoryInactiveFile(t *testing.T) {
	t.Parallel()

	v, ok := setupCgroupV1Test(t, v1LimitedMemory, v1LimitedCPU).memoryInactiveFile()

	assert.Equal(t, reading[int64]{10485760, true}, reading[int64]{v, ok})
}

func TestCgroupV1_cpuLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cpu  map[string]string
		want reading[float64]
	}{
		{name: "given a quota of half a period when read then returns 0.5 cores", cpu: v1LimitedCPU, want: reading[float64]{0.5, true}},
		{name: "given a quota of -1 when read then reports no limit", cpu: v1UnlimitedCPU},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			v, ok := setupCgroupV1Test(t, v1UnlimitedMemory, tt.cpu).cpuLimit()

			assert.Equal(t, tt.want, reading[float64]{v, ok})
		})
	}
}

func TestCgroupV1_cpuThrottling(t *testing.T) {
	t.Parallel()

	v, ok := setupCgroupV1Test(t, v1LimitedMemory, v1LimitedCPU).cpuThrottling()

	assert.Equal(t, reading[throttling]{throttling{periods: 10, throttled: 4, time: 2 * time.Second}, true}, reading[throttling]{v, ok})
}

func TestRegisterContainerMetrics(t *testing.T) {
	t.Parallel()

	limited := func(cg *mockCgroupStats) {
		cg.EXPECT().memoryLimit().Return(536870912, true).Maybe()
		cg.EXPECT().cpuLimit().Return(1.5, true).Maybe()
		cg.EXPECT().cpuThrottling().Return(throttling{periods: 1200, throttled: 300, time: 4500 * time.Millisecond}, true).Maybe()
		cg.EXPECT().memoryUsage().Return(209715200, true).Maybe()
		cg.EXPECT().memoryInactiveFile().Return(52428800, true).Maybe()
	}
	unlimited := func(cg *mockCgroupStats) {
		cg.EXPECT().memoryLimit().Return(0, false).Maybe()
		cg.EXPECT().cpuLimit().Return(0, false).Maybe()
		cg.EXPECT().cpuThrottling().Return(throttling{}, false).Maybe()
		cg.EXPECT().memoryUsage().Return(1024, true).Maybe()
		cg.EXPECT().memoryInactiveFile().Return(0, false).Maybe()
	}

	tests := []struct {
		name         string
		mockFunc     func(cg *mockCgroupStats)
		wantInts     map[string]int64
		wantFloats   map[string]float64
		wantGauge    float64
		wantAbsent   []string
		wantNoSeries bool
	}{
		{
			name:     "given a limited cgroup when collected then reports limits, usage, working set and throttling",
			mockFunc: limited,
			wantInts: map[string]int64{
				"titen.container.memory.limit":          536870912,
				"titen.container.memory.usage":          209715200,
				"titen.container.memory.working_set":    209715200 - 52428800,
				"titen.container.cpu.periods":           1200,
				"titen.container.cpu.throttled.periods": 300,
			},
			wantFloats: map[string]float64{"titen.container.cpu.throttled.time": 4.5},
			wantGauge:  1.5,
		},
		{
			name:       "given an unlimited cgroup when collected then reports usage without limit series",
			mockFunc:   unlimited,
			wantInts:   map[string]int64{"titen.container.memory.usage": 1024},
			wantAbsent: []string{"titen.container.memory.limit", "titen.container.cpu.limit"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cg := newMockCgroupStats(t)
			tt.mockFunc(cg)
			reader := sdkmetric.NewManualReader()

			err := registerContainerMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), cg)

			got := metrictest.Collect(t, reader)
			gauge, _ := got["titen.container.cpu.limit"].Data.(metricdata.Gauge[float64])
			assert.NoError(t, err)
			assert.Equal(t, tt.wantInts, pick(t, got, tt.wantInts, metrictest.SumPoints[int64]))
			assert.Equal(t, tt.wantFloats, pick(t, got, tt.wantFloats, metrictest.SumPoints[float64]))
			assert.InDelta(t, tt.wantGauge, gaugeValue(gauge), 1e-9)
			for _, name := range tt.wantAbsent {
				assert.NotContains(t, got, name)
			}
		})
	}

	t.Run("given no cgroup when registered then reports nothing", func(t *testing.T) {
		t.Parallel()

		reader := sdkmetric.NewManualReader()

		err := registerContainerMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), nil)

		assert.NoError(t, err)
		assert.Empty(t, metrictest.Collect(t, reader))
	})
}

func TestWorkingSet(t *testing.T) {
	t.Parallel()

	type args struct {
		usage int64
	}
	tests := []struct {
		name     string
		args     args
		mockFunc func(cg *mockCgroupStats)
		want     int64
	}{
		{
			name:     "given inactive file pages when computed then subtracts them from usage",
			args:     args{usage: 1000},
			mockFunc: func(cg *mockCgroupStats) { cg.EXPECT().memoryInactiveFile().Return(500, true) },
			want:     500,
		},
		{
			name:     "given more inactive pages than usage when computed then never goes below zero",
			args:     args{usage: 400},
			mockFunc: func(cg *mockCgroupStats) { cg.EXPECT().memoryInactiveFile().Return(500, true) },
		},
		{
			name:     "given no memory.stat when computed then returns usage as is",
			args:     args{usage: 1000},
			mockFunc: func(cg *mockCgroupStats) { cg.EXPECT().memoryInactiveFile().Return(0, false) },
			want:     1000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cg := newMockCgroupStats(t)
			tt.mockFunc(cg)

			got := workingSet(tt.args.usage, cg)

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDetectCgroup_ThisContainer(t *testing.T) {
	t.Parallel()

	cg := detectCgroup(procCgroupFile, cgroupRoot)
	if cg == nil {
		t.Skip("no cgroup to read here")
	}

	reader := sdkmetric.NewManualReader()
	assert.NoError(t, registerContainerMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), cg))

	usage := metrictest.SumPoints[int64](t, metrictest.Collect(t, reader)["titen.container.memory.usage"], "")
	assert.Positive(t, usage[""])
}

func pick[N int64 | float64](t *testing.T, got map[string]metricdata.Metrics, want map[string]N,
	points func(*testing.T, metricdata.Metrics, string) map[string]N,
) map[string]N {
	t.Helper()

	if want == nil {
		return nil
	}

	out := make(map[string]N, len(want))
	for name := range want {
		out[name] = points(t, got[name], "")[""]
	}

	return out
}

func gaugeValue(g metricdata.Gauge[float64]) float64 {
	if len(g.DataPoints) == 0 {
		return 0
	}

	return g.DataPoints[0].Value
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	assert.NoError(t, os.MkdirAll(dir, 0o755))

	for name, content := range files {
		writeFile(t, dir, name, content)
	}
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	assert.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}
