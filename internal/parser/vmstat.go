package parser

import (
"bufio"
"bytes"
"regexp"
"strconv"
"strings"
)

const vmPageSize = 4096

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

// ParseVMStat parses macOS vm_stat output.
func ParseVMStat(data []byte) (*VMStatResult, error) {
result := &VMStatResult{}
scanner := bufio.NewScanner(bytes.NewReader(data))
for scanner.Scan() {
m := vmstatRe.FindStringSubmatch(strings.TrimSpace(scanner.Text()))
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
result.FreeBytes = (result.PagesFree + result.PagesSpeculative) * vmPageSize
result.CompressedBytes = result.PagesCompressed * vmPageSize
used := result.PagesActive + result.PagesInactive + result.PagesWiredDown + result.PagesCompressed
result.UsedBytes = used * vmPageSize
result.TotalBytes = (result.PagesFree + result.PagesSpeculative + used) * vmPageSize
return result, scanner.Err()
}
