package parser

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
)

// IOStatResult holds parsed iostat output.
// macOS iostat -d provides a single MB/s column per disk (total throughput);
// separate read/write metrics are not available from this source.
type IOStatResult struct {
	TotalMBPerSec float64
}

// ParseIOStat parses macOS `iostat -d` output.
// Columns per disk: KB/t tps MB/s — we sum the MB/s (total throughput) columns.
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
	// Use the last data line (most recent sample from -c 2).
	fields := strings.Fields(dataLines[len(dataLines)-1])
	// Per disk group: fields[0]=KB/t, fields[1]=tps, fields[2]=MB/s, ...
	for i := 2; i < len(fields); i += 3 {
		mbps, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			continue
		}
		result.TotalMBPerSec += mbps
	}
	return result, scanner.Err()
}
