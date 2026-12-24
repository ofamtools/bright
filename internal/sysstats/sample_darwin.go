//go:build darwin

package sysstats

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

// Mach host statistics called in pure Go through libSystem trampolines
// (sample_darwin.s): zero cgo and zero subprocesses for host CPU/RAM/disk.

//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics host_statistics "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_page_size host_page_size "/usr/lib/libSystem.B.dylib"

var (
	libc_mach_host_self_trampoline_addr    uintptr
	libc_host_statistics_trampoline_addr   uintptr
	libc_host_statistics64_trampoline_addr uintptr
	libc_host_page_size_trampoline_addr    uintptr
)

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

const (
	hostCPULoadInfo = 3 // HOST_CPU_LOAD_INFO
	hostVMInfo64    = 4 // HOST_VM_INFO64
	cpuStateUser    = 0
	cpuStateSystem  = 1
	cpuStateIdle    = 2
	cpuStateNice    = 3
	cpuStateMax     = 4
)

type hostCPULoad struct {
	ticks [cpuStateMax]uint32
}

func (h hostCPULoad) toTicks() CPUTicks {
	busy := uint64(h.ticks[cpuStateUser]) + uint64(h.ticks[cpuStateSystem])
	return CPUTicks{
		Busy:  busy,
		Total: busy + uint64(h.ticks[cpuStateIdle]) + uint64(h.ticks[cpuStateNice]),
	}
}

// vmStatistics64 mirrors vm_statistics64_data_t from <mach/vm_statistics.h>.
type vmStatistics64 struct {
	freeCount                          uint32
	activeCount                        uint32
	inactiveCount                      uint32
	wireCount                          uint32
	zeroFillCount                      uint64
	reactivations                      uint64
	pageins                            uint64
	pageouts                           uint64
	faults                             uint64
	cowFaults                          uint64
	lookups                            uint64
	hits                               uint64
	purges                             uint64
	purgeableCount                     uint32
	speculativeCount                   uint32
	decompressions                     uint64
	compressions                       uint64
	swapins                            uint64
	swapouts                           uint64
	compressorPageCount                uint32
	throttledCount                     uint32
	externalPageCount                  uint32
	internalPageCount                  uint32
	totalUncompressedPagesInCompressor uint64
	swappedCount                       uint64
}

// usedPages computes macOS Activity Monitor's "Memory Used":
// (Anonymous/Internal - Purgeable) + Wired + Compressed.
func (vm vmStatistics64) usedPages() uint64 {
	app := uint64(vm.internalPageCount) - min(uint64(vm.purgeableCount), uint64(vm.internalPageCount))
	return app + uint64(vm.wireCount) + uint64(vm.compressorPageCount)
}

var hostPort = sync.OnceValue(func() uintptr {
	port, _, _ := syscall_syscall(libc_mach_host_self_trampoline_addr, 0, 0, 0)
	return port
})

func kernReturn(name string, r uintptr) error {
	if kr := int32(r); kr != 0 {
		return fmt.Errorf("sysstats: %s: kern_return_t %d", name, kr)
	}
	return nil
}

func readCPUTicks() (CPUTicks, error) {
	var load hostCPULoad
	count := uint32(unsafe.Sizeof(load) / 4)
	r, _, _ := syscall_syscall6(
		libc_host_statistics_trampoline_addr,
		hostPort(),
		hostCPULoadInfo,
		uintptr(unsafe.Pointer(&load)),
		uintptr(unsafe.Pointer(&count)),
		0, 0,
	)
	if err := kernReturn("host_statistics(HOST_CPU_LOAD_INFO)", r); err != nil {
		return CPUTicks{}, err
	}
	return load.toTicks(), nil
}

func readMemTotal() (uint64, error) {
	raw, err := syscall.Sysctl("hw.memsize")
	if err != nil {
		return 0, err
	}
	if len(raw) == 0 || len(raw) > 8 {
		return 0, fmt.Errorf("sysstats: unexpected hw.memsize length %d", len(raw))
	}
	var buf [8]byte
	copy(buf[:], raw)
	total := binary.LittleEndian.Uint64(buf[:])
	if total == 0 {
		return 0, fmt.Errorf("sysstats: hw.memsize is zero")
	}
	return total, nil
}

func readMemory() (used, total uint64, err error) {
	total, err = readMemTotal()
	if err != nil {
		return 0, 0, err
	}
	var vm vmStatistics64
	count := uint32(unsafe.Sizeof(vm) / 4)
	r, _, _ := syscall_syscall6(
		libc_host_statistics64_trampoline_addr,
		hostPort(),
		hostVMInfo64,
		uintptr(unsafe.Pointer(&vm)),
		uintptr(unsafe.Pointer(&count)),
		0, 0,
	)
	if err := kernReturn("host_statistics64(HOST_VM_INFO64)", r); err != nil {
		return 0, 0, err
	}
	var pageSize uintptr
	r, _, _ = syscall_syscall(
		libc_host_page_size_trampoline_addr,
		hostPort(),
		uintptr(unsafe.Pointer(&pageSize)),
		0,
	)
	if err := kernReturn("host_page_size", r); err != nil {
		return 0, 0, err
	}
	return vm.usedPages() * uint64(pageSize), total, nil
}

func volumeBytes(path string) (free, total uint64, err error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, 0, err
	}
	bsize := uint64(fs.Bsize)
	return fs.Bavail * bsize, fs.Blocks * bsize, nil
}

func readAppTreeUsage(ctx context.Context, selfPID, numCPU int) (ProcessTreeStats, bool) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return ProcessTreeStats{}, false
	}
	subCtx, cancel := context.WithTimeout(ctx, psCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(subCtx, "ps", "-A", "-o", "pid=,ppid=,%cpu=,rss=,comm=").Output()
	if err != nil {
		return ProcessTreeStats{}, false
	}
	return ParsePSProcesses(string(out), selfPID, numCPU)
}
