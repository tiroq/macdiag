package parser

import (
"bufio"
"bytes"
"strconv"
"strings"
)

// IOStatResult holds parsed iostat output.
type IOStatResult struct {
ReadMBPerSec  float64
WriteMBPerSec float64
}

// ParseIOStat parses macOS `iostat -d` output.
// Columns per disk: KB/t tps MB/s — we sum the MB/s columns.
func ParseIOStat(data []byte) (*IOStatResult, error) {
result := &IOStatResult{}
scanner := bufio.NewScanner(bytes.NewReader(data))
var dataLines []string
headerCount := 0
for scanner.Scan() {
line := strings.TrimSpace(scanner.Text())
if line == "" {
continue
}
if strings.Contains(line, "disk") || strings.Contains(line, "KB/t") {
headerCount++
continue
}
if headerCount > 0 {
dataLines = append(dataLines, line)
}
}
if len(dataLines) == 0 {
return result, nil
}
// Use the last data line (most recent sample from -c 2)
fields := strings.Fields(dataLines[len(dataLines)-1])
// Per disk: fields[0]=KB/t, fields[1]=tps, fields[2]=MB/s, fields[3]=KB/t ...
for i := 2; i < len(fields); i += 3 {
mbps, err := strconv.ParseFloat(fields[i], 64)
if err != nil {
continue
}
result.ReadMBPerSec += mbps
}
return result, scanner.Err()
}
