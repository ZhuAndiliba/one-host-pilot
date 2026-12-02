package probe

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"one-host-pilot/backend/internal/protocol"
)

// MountEntry represents one parsed row from /proc/self/mountinfo.
type MountEntry struct {
	MountID    string
	ParentID   string
	MajorMinor string
	Root       string
	MountPoint string
	FSType     string
	Source     string
}

// StatfsInfo abstracts the subset of syscall.Statfs_t needed for disk metrics.
type StatfsInfo struct {
	Blocks uint64
	Bfree  uint64
	Bavail uint64
	Bsize  uint64
	Files  uint64
	Ffree  uint64
}

// StatfsFunc resolves filesystem stats for a mountpoint (injectable for tests).
type StatfsFunc func(path string) (StatfsInfo, error)

// DefaultStatfs invokes syscall.Statfs on Linux.
func DefaultStatfs(path string) (StatfsInfo, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return StatfsInfo{}, err
	}
	bsize := uint64(0)
	if st.Bsize > 0 {
		bsize = uint64(st.Bsize)
	}
	return StatfsInfo{
		Blocks: st.Blocks,
		Bfree:  st.Bfree,
		Bavail: st.Bavail,
		Bsize:  bsize,
		Files:  st.Files,
		Ffree:  st.Ffree,
	}, nil
}

// pseudoFSTypes lists virtual/pseudo filesystems excluded from real disk reporting.
var pseudoFSTypes = map[string]struct{}{
	"tmpfs":       {},
	"devtmpfs":    {},
	"proc":        {},
	"sysfs":       {},
	"cgroup":      {},
	"cgroup2":     {},
	"overlay":     {},
	"squashfs":    {},
	"nsfs":        {},
	"autofs":      {},
	"mqueue":      {},
	"hugetlbfs":   {},
	"debugfs":     {},
	"tracefs":     {},
	"fusectl":     {},
	"pstore":      {},
	"securityfs":  {},
	"efivarfs":    {},
	"ramfs":       {},
	"rpc_pipefs":  {},
	"devpts":      {},
	"configfs":    {},
	"binfmt_misc": {},
	"bpf":         {},
	"fuse.lxcfs":  {},
	"iso9660":     {},
}

// IsPseudoFSType reports whether fstype should be filtered out of real disks.
func IsPseudoFSType(fstype string) bool {
	fs := strings.ToLower(strings.TrimSpace(fstype))
	if fs == "" {
		return true
	}
	if _, ok := pseudoFSTypes[fs]; ok {
		return true
	}
	if strings.HasPrefix(fs, "cgroup") {
		return true
	}
	return false
}

// ParseMountinfo parses /proc/self/mountinfo lines.
// Format per proc(5):
//
//	mountID parentID major:minor root mountPoint mountOptions [optionalFields...] - fsType mountSource superOptions
func ParseMountinfo(r io.Reader) ([]MountEntry, error) {
	var entries []MountEntry
	scanner := bufio.NewScanner(r)
	// Docker overlay mountinfo lines can exceed 64KB if lowerdir is huge.
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		sepIdx := strings.Index(line, " - ")
		if sepIdx < 0 {
			continue
		}
		left := strings.Fields(line[:sepIdx])
		right := strings.Fields(line[sepIdx+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		entries = append(entries, MountEntry{
			MountID:    left[0],
			ParentID:   left[1],
			MajorMinor: left[2],
			Root:       unescapeMountPath(left[3]),
			MountPoint: unescapeMountPath(left[4]),
			FSType:     right[0],
			Source:     unescapeMountPath(right[1]),
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

// unescapeMountPath decodes octal escapes (e.g. \040 for space) used in mountinfo.
func unescapeMountPath(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if val, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(val))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// isContainerInternalMount reports whether mountPoint is a container runtime
// internal bind path that should never be selected as a primary host mount.
func isContainerInternalMount(mountPoint string) bool {
	prefixes := []string{
		"/var/lib/docker/overlay2/",
		"/var/lib/docker/containers/",
		"/var/lib/docker/plugins/",
		"/var/lib/containerd/",
		"/run/docker/",
		"/run/containerd/",
		"/var/lib/kubelet/pods/",
		"/snap/",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(mountPoint, p) {
			return true
		}
	}
	return false
}

// normalizeDevice normalizes a mount source device path (resolving symlinks when
// present on disk, e.g. /dev/mapper/... -> /dev/dm-0, otherwise cleaning path).
func normalizeDevice(src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if strings.HasPrefix(src, "/dev/") {
		if resolved, err := filepath.EvalSymlinks(src); err == nil && resolved != "" {
			return resolved
		}
	}
	return filepath.Clean(src)
}

// DeduplicateMounts filters out pseudo-filesystems and container-internal bind
// mounts, then deduplicates multiple mounts sharing the same major:minor device
// (or normalized device path) by keeping the primary mountpoint.
func DeduplicateMounts(entries []MountEntry) []MountEntry {
	byDevice := make(map[string]MountEntry)

	for _, e := range entries {
		if IsPseudoFSType(e.FSType) {
			continue
		}
		if e.MountPoint == "" || isContainerInternalMount(e.MountPoint) {
			continue
		}
		key := mountDedupKey(e)
		if existing, exists := byDevice[key]; !exists || isBetterPrimaryMount(e, existing) {
			byDevice[key] = e
		}
	}

	// Secondary pass: deduplicate by normalized device path (handles cases where
	// major:minor differs or is synthetic across identical block devices).
	bySource := make(map[string]MountEntry, len(byDevice))
	for _, e := range byDevice {
		normSrc := normalizeDevice(e.Source)
		key := normSrc
		if key == "" || !strings.HasPrefix(key, "/") {
			key = mountDedupKey(e)
		}
		if existing, exists := bySource[key]; !exists || isBetterPrimaryMount(e, existing) {
			bySource[key] = e
		}
	}

	result := make([]MountEntry, 0, len(bySource))
	for _, e := range bySource {
		result = append(result, e)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].MountPoint == "/" {
			return true
		}
		if result[j].MountPoint == "/" {
			return false
		}
		return result[i].MountPoint < result[j].MountPoint
	})
	return result
}

func mountDedupKey(e MountEntry) string {
	// Real block devices have non-zero major numbers in major:minor.
	if e.MajorMinor != "" && !strings.HasPrefix(e.MajorMinor, "0:") {
		return "mm:" + e.MajorMinor
	}
	if norm := normalizeDevice(e.Source); norm != "" && strings.HasPrefix(norm, "/") {
		return "dev:" + norm
	}
	if e.MajorMinor != "" {
		return "mm:" + e.MajorMinor
	}
	return "mp:" + e.MountPoint
}

// isBetterPrimaryMount returns true if candidate should win over current for the
// same backing device.
func isBetterPrimaryMount(candidate, current MountEntry) bool {
	// 1. Prefer root mount "/" within the filesystem (bind mounts of subdirs have root != "/").
	candRootSlash := candidate.Root == "/"
	currRootSlash := current.Root == "/"
	if candRootSlash != currRootSlash {
		return candRootSlash
	}

	// 2. Prefer host root mountpoint "/".
	if candidate.MountPoint == "/" && current.MountPoint != "/" {
		return true
	}
	if current.MountPoint == "/" && candidate.MountPoint != "/" {
		return false
	}

	// 3. Prefer shallower mountpoint path depth.
	candDepth := pathDepth(candidate.MountPoint)
	currDepth := pathDepth(current.MountPoint)
	if candDepth != currDepth {
		return candDepth < currDepth
	}

	// 4. Prefer shallower filesystem root depth.
	candRootDepth := pathDepth(candidate.Root)
	currRootDepth := pathDepth(current.Root)
	if candRootDepth != currRootDepth {
		return candRootDepth < currRootDepth
	}

	// 5. Prefer shorter mountpoint string, then lexicographical for determinism.
	if len(candidate.MountPoint) != len(current.MountPoint) {
		return len(candidate.MountPoint) < len(current.MountPoint)
	}
	return candidate.MountPoint < current.MountPoint
}

func pathDepth(p string) int {
	clean := filepath.Clean(p)
	if clean == "/" || clean == "." {
		return 0
	}
	return strings.Count(strings.Trim(clean, "/"), "/") + 1
}

// CollectDisksFromReader parses mountinfo, deduplicates real mounts, calls
// statfs on each, and returns deduplicated ProbeDisk records + disk_max_pct.
// If statfs fails for a mountpoint (e.g. permission denied on /boot/efi), its
// metric pointers remain nil (never 0) and it is excluded from disk_max_pct.
func CollectDisksFromReader(r io.Reader, statfs StatfsFunc) ([]protocol.ProbeDisk, *float64, error) {
	if statfs == nil {
		statfs = DefaultStatfs
	}
	entries, err := ParseMountinfo(r)
	if err != nil {
		return nil, nil, err
	}
	realMounts := DeduplicateMounts(entries)
	disks := make([]protocol.ProbeDisk, 0, len(realMounts))

	var maxPct *float64
	const bytesPerGB = 1024.0 * 1024.0 * 1024.0

	for _, m := range realMounts {
		d := protocol.ProbeDisk{
			MountPoint: m.MountPoint,
			Device:     m.Source,
			FSType:     m.FSType,
		}
		st, err := statfs(m.MountPoint)
		if err != nil {
			d.Note = "statfs unavailable: " + err.Error()
			disks = append(disks, d)
			continue
		}
		if st.Blocks > 0 && st.Bsize > 0 {
			totalBytes := float64(st.Blocks) * float64(st.Bsize)
			var usedBlocks uint64
			if st.Blocks >= st.Bfree {
				usedBlocks = st.Blocks - st.Bfree
			}
			usedBytes := float64(usedBlocks) * float64(st.Bsize)

			totalGB := round2(totalBytes / bytesPerGB)
			usedGB := round2(usedBytes / bytesPerGB)
			usedPct := round1((usedBytes / totalBytes) * 100.0)
			if usedPct < 0 {
				usedPct = 0
			}
			if usedPct > 100 {
				usedPct = 100
			}

			d.TotalGB = protocol.Float64Ptr(totalGB)
			d.UsedGB = protocol.Float64Ptr(usedGB)
			d.UsedPct = protocol.Float64Ptr(usedPct)

			if maxPct == nil || usedPct > *maxPct {
				v := usedPct
				maxPct = &v
			}
		}
		if st.Files > 0 {
			var usedInodes uint64
			if st.Files >= st.Ffree {
				usedInodes = st.Files - st.Ffree
			}
			inodePct := round1((float64(usedInodes) / float64(st.Files)) * 100.0)
			if inodePct < 0 {
				inodePct = 0
			}
			if inodePct > 100 {
				inodePct = 100
			}
			d.InodePct = protocol.Float64Ptr(inodePct)
		}
		disks = append(disks, d)
	}
	return disks, maxPct, nil
}

// CollectDisks reads /proc/self/mountinfo and collects deduplicated real disks.
func CollectDisks(mountinfoPath string, statfs StatfsFunc) ([]protocol.ProbeDisk, *float64, error) {
	f, err := os.Open(mountinfoPath)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	return CollectDisksFromReader(f, statfs)
}
