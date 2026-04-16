package parser

import (
	"bufio"
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

const vmPageSizeDefault = 4096

// VMStatResult holds parsed vm_stat output.
type VMStatResult struct {
	PagesFree        uint64
	PagesActive      uint64
	PagesInactive    uint64
	PagesSpeculative uint64
	PagesWiredDown   uint64
	PagesCompressed  uint64
	FreeBytes        uint64
	UsedBytes        uint64
	CompressedBytes  uint64
	TotalBytes       uint64
}

var vmstatRe = regexp.MustCompile(`^(.+?):\s+(\d+)\.?`)
var vmstatPageSizeRe = regexp.MustCompile(`page size of (\d+) bytes`)

// ParseVMStat parses macOS vm_stat output.
// It reads the page size from the header line when available and falls back to
// a default of 4096 bytes.
func ParseVMStat(data []byte) (*VMStatResult, error) {
	result := &VMStatResult{}
	pageSize := uint64(vmPageSizeDefault)

	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Parse page size from the header, e.g. "Mach Virtual Memory Statistics: (page size of 4096 bytes)"
		if ps := vmstatPageSizeRe.FindStringSubmatch(line); ps != nil {
			if v, err := strconv.ParseUint(ps[1], 10, 64); err == nil && v > 0 {
				pageSize = v
			}
		}
		m := vmstatRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := strings.TrimSpace(m[1])
		val, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(key, "Pages free"):
			result.PagesFree = val
		case strings.HasPrefix(key, "Pages active"):
			result.PagesActive = val
		case strings.HasPrefix(key, "Pages inactive"):
			result.PagesInactive = val
		case strings.HasPrefix(key, "Pages speculative"):
			result.PagesSpeculative = val
		case strings.HasPrefix(key, "Pages wired down"):
			result.PagesWiredDown = val
		case strings.HasPrefix(key, "Pages stored in compressor"):
			result.PagesCompressed = val
		}
	}
	result.FreeBytes = (result.PagesFree + result.PagesSpeculative) * pageSize
	result.CompressedBytes = result.PagesCompressed * pageSize
	used := result.PagesActive + result.PagesInactive + result.PagesWiredDown + result.PagesCompressed
	result.UsedBytes = used * pageSize
	result.TotalBytes = (result.PagesFree + result.PagesSpeculative + used) * pageSize
	return result, scanner.Err()
}
