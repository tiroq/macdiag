package parser

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"

	"github.com/tiroq/macdiag/internal/model"
)

// TopResult holds processes parsed from macOS top -l output.
type TopResult struct {
	Processes []model.ProcessStat
}

// ParseTop parses macOS `top -l 1 -stats pid,command,cpu,mem,state,ppid,user` output.
func ParseTop(data []byte) (*TopResult, error) {
	result := &TopResult{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	inProcesses := false
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "PID") {
			inProcesses = true
			continue
		}
		if !inProcesses || trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		command := fields[1]
		cpuStr := strings.TrimSuffix(fields[2], "%")
		cpu, _ := strconv.ParseFloat(cpuStr, 64)
		state, ppid, user := "", 0, ""
		if len(fields) >= 5 {
			state = fields[4]
		}
		if len(fields) >= 6 {
			ppid, _ = strconv.Atoi(fields[5])
		}
		if len(fields) >= 7 {
			user = fields[6]
		}
		result.Processes = append(result.Processes, model.ProcessStat{
			PID: pid, PPID: ppid, User: user, CPUPercent: cpu, Command: command, State: state,
		})
	}
	return result, scanner.Err()
}
