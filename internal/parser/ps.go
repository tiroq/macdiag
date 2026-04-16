package parser

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
)

// PSResult holds processes parsed from ps aux output.
type PSResult struct {
	Processes []model.ProcessStat
}

// ParsePS parses `ps aux` output.
// Expected columns: USER PID %CPU %MEM VSZ RSS TT STAT START TIME COMMAND...
func ParsePS(data []byte) (*PSResult, error) {
	result := &PSResult{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			first = false
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 11 {
			continue
		}
		user := fields[0]
		pid, _ := strconv.Atoi(fields[1])
		cpu, _ := strconv.ParseFloat(fields[2], 64)
		mem, _ := strconv.ParseFloat(fields[3], 64)
		vsz, _ := strconv.ParseUint(fields[4], 10, 64)
		rss, _ := strconv.ParseUint(fields[5], 10, 64)
		state := fields[7]
		command := strings.Join(fields[10:], " ")
		result.Processes = append(result.Processes, model.ProcessStat{
			PID:        pid,
			User:       user,
			CPUPercent: cpu,
			MemPercent: mem,
			VSZBytes:   vsz * 1024,
			RSSBytes:   rss * 1024,
			State:      state,
			Command:    command,
		})
	}
	return result, scanner.Err()
}
