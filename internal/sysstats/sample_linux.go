//go:build linux

package sysstats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func readCPUTicks() (CPUTicks, error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return CPUTicks{}, err
	}
	return parseProcStat(raw)
}

func parseProcStat(raw []byte) (CPUTicks, error) {
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	fields := strings.Fields(string(line))
	if len(fields) < 5 || fields[0] != "cpu" {
		return CPUTicks{}, errors.New("sysstats: no aggregate cpu line in /proc/stat")
	}
	var total, idle uint64
	for i, f := range fields[1:min(len(fields), 9)] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return CPUTicks{}, err
		}
		total += v
		if i == 3 || i == 4 {
			idle += v
		}
	}
	return CPUTicks{Busy: total - idle, Total: total}, nil
}

func readMemory() (used, total uint64, err error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	return parseMeminfo(raw)
}

func parseMeminfo(raw []byte) (used, total uint64, err error) {
	var available, free, buffers, cached uint64
	var haveTotal, haveAvail, haveFree bool
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		key, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, perr := strconv.ParseUint(fields[0], 10, 64)
		if perr != nil {
			continue
		}
		switch key {
		case "MemTotal":
			total, haveTotal = kb*1024, true
		case "MemAvailable":
			available, haveAvail = kb*1024, true
		case "MemFree":
			free, haveFree = kb*1024, true
		case "Buffers":
			buffers = kb * 1024
		case "Cached":
			cached = kb * 1024
		}
	}
	if !haveTotal || total == 0 {
		return 0, 0, errors.New("sysstats: MemTotal missing from /proc/meminfo")
	}
	if !haveAvail {
		if !haveFree {
			return 0, 0, errors.New("sysstats: MemAvailable missing from /proc/meminfo")
		}
		available = free + buffers + cached
	}
	return total - min(available, total), total, nil
}

func volumeBytes(path string) (free, total uint64, err error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, 0, err
	}
	bsize := uint64(fs.Bsize)
	return uint64(fs.Bavail) * bsize, uint64(fs.Blocks) * bsize, nil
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
