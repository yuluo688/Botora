package host

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeCgroupFixture(t *testing.T, dir string, values map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range values {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResourcesRespectCgroupAncestorLimits(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "slice")
	leaf := filepath.Join(parent, "botora")
	writeCgroupFixture(t, parent, map[string]string{
		"memory.max": "1073741824", "memory.current": "966367642",
		"memory.stat": "inactive_file 33554432\n", "cpu.max": "50000 100000",
	})
	writeCgroupFixture(t, leaf, map[string]string{
		"memory.max": "max", "memory.high": "0", "memory.current": "100663296", "cpu.max": "max 100000",
	})
	mounts := fmt.Sprintf("1 0 0:9 /service %s rw - cgroup2 cgroup rw\n", root)
	group := parseResourceGroups("0::/service/slice/botora\n", mounts)
	if !reflect.DeepEqual(group.memoryDirs, []string{leaf, parent, root}) || !group.memoryV2 ||
		!reflect.DeepEqual(group.cpuDirs, group.memoryDirs) || !group.cpuV2 {
		t.Fatalf("incorrect cgroup mounts: %+v", group)
	}
	memory := group.memory()
	if memory.TotalBytes <= 1 || memory.TotalBytes > 1073741824 || memory.AvailableBytes > 140928614 {
		t.Fatalf("pressure from siblings was ignored: %+v", memory)
	}
	if capacity := group.cpuQuota(parent); capacity != 0.5 {
		t.Fatalf("CPU quota = %g", capacity)
	}
}

func TestResourcesFindCgroupV1AndNamespacedMounts(t *testing.T) {
	membership := "4:memory:/svc/child\n3:cpu,cpuacct:/svc/child\n0::/\n"
	mounts := "1 0 0:8 /svc /memory\\040group rw - cgroup cgroup rw,memory\n" +
		"2 0 0:9 /svc /cpu rw - cgroup cgroup rw,cpu,cpuacct\n" +
		"3 0 0:10 /ns /unified rw - cgroup2 cgroup rw\n"
	g := parseResourceGroups(membership, mounts)
	if g.memoryV2 || g.cpuV2 || !reflect.DeepEqual(g.memoryDirs, []string{"/memory group/child", "/memory group"}) ||
		!reflect.DeepEqual(g.cpuDirs, []string{"/cpu/child", "/cpu"}) {
		t.Fatalf("incorrect cgroup v1 mounts: %+v", g)
	}
	g = parseResourceGroups("0::/\n", mounts)
	if !g.memoryV2 || !reflect.DeepEqual(g.memoryDirs, []string{"/unified"}) {
		t.Fatalf("incorrect namespaced mount: %+v", g)
	}
}
